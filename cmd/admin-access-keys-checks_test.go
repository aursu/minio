// Copyright (c) 2015-2023 MinIO, Inc.
//
// This file is part of MinIO Object Storage stack
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>.

// Probes of the access key and admin API checks, written for the
// independent verification of a code scan (fork note 137). A row's
// verdict is OK, BYPASS (the server did what the rule forbids) or BROKEN
// (it refused what the rule allows); every row must be OK.

package cmd

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	minio "github.com/minio/minio-go/v7"
	cr "github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/signer"
)

type akEnv struct {
	s    *TestSuiteIAM
	c    *check
	rows []string
}

type akCred struct{ ak, sk, token string }

func akCode(err error) string {
	if err == nil {
		return "ok"
	}
	if r := madmin.ToErrorResponse(err); r.Code != "" {
		return r.Code
	}
	if r := minio.ToErrorResponse(err); r.Code != "" {
		return r.Code
	}
	msg := err.Error()
	if len(msg) > 90 {
		msg = msg[:90]
	}
	return "error: " + msg
}

func (e *akEnv) row(id, what string, wantDeny bool, err error, detail string) bool {
	want, verdict := "allow", "OK"
	if wantDeny {
		want = "deny"
		if err == nil {
			verdict = "BYPASS"
		}
	} else if err != nil {
		verdict = "BROKEN"
	}
	l := fmt.Sprintf("PROBE %-8s | %-118s | want %-5s | got %-28s | %-6s", id, what, want, akCode(err), verdict)
	if detail != "" {
		l += " | " + detail
	}
	e.rows = append(e.rows, l)
	return err == nil
}

func (e *akEnv) info(id, what, detail string) {
	e.rows = append(e.rows, fmt.Sprintf("PROBE %-8s | %-118s | INFO | %s", id, what, detail))
}

func (e *akEnv) adm(k akCred) *madmin.AdminClient {
	return e.s.getAdminClient(e.c, k.ak, k.sk, k.token)
}

func (e *akEnv) s3(k akCred) *minio.Client {
	return e.s.getUserClient(e.c, k.ak, k.sk, k.token)
}

func (e *akEnv) policy(ctx context.Context, name, doc string) {
	if err := e.s.adm.AddCannedPolicy(ctx, name, []byte(doc)); err != nil {
		e.c.Fatalf("policy %s: %v", name, err)
	}
}

func (e *akEnv) user(ctx context.Context, name string, policies ...string) akCred {
	secret := name + "-secret-key"
	if err := e.s.adm.SetUser(ctx, name, secret, madmin.AccountEnabled); err != nil {
		e.c.Fatalf("user %s: %v", name, err)
	}
	if len(policies) > 0 {
		if _, err := e.s.adm.AttachPolicy(ctx, madmin.PolicyAssociationReq{Policies: policies, User: name}); err != nil {
			e.c.Fatalf("attach %s: %v", name, err)
		}
	}
	return akCred{ak: name, sk: secret}
}

// svc: root creates a service account of parent (empty: root itself).
func (e *akEnv) svc(ctx context.Context, parent, accessKey, sessionPolicy string) akCred {
	req := madmin.AddServiceAccountReq{TargetUser: parent, AccessKey: accessKey, SecretKey: accessKey + "-secret-key"}
	if sessionPolicy != "" {
		req.Policy = []byte(sessionPolicy)
	}
	got, err := e.s.adm.AddServiceAccount(ctx, req)
	if err != nil {
		e.c.Fatalf("service account %s: %v", accessKey, err)
	}
	return akCred{ak: got.AccessKey, sk: got.SecretKey}
}

// sts: AssumeRole signed by an internal user (or root).
func (e *akEnv) sts(parent akCred, sessionPolicy string) akCred {
	a := cr.STSAssumeRole{
		Client:      e.s.TestSuiteCommon.client,
		STSEndpoint: e.s.endPoint,
		Options:     cr.STSAssumeRoleOptions{AccessKey: parent.ak, SecretKey: parent.sk, Policy: sessionPolicy, Location: ""},
	}
	v, err := a.Retrieve()
	if err != nil {
		e.c.Fatalf("assume role %s: %v", parent.ak, err)
	}
	return akCred{ak: v.AccessKeyID, sk: v.SecretAccessKey, token: v.SessionToken}
}

func (e *akEnv) get(ctx context.Context, k akCred, bucket, object string) error {
	o, err := e.s3(k).GetObject(ctx, bucket, object, minio.GetObjectOptions{})
	if err != nil {
		return err
	}
	defer o.Close()
	_, err = io.ReadAll(o)
	return err
}

func (e *akEnv) put(ctx context.Context, k akCred, bucket, object string) error {
	body := []byte("probe")
	_, err := e.s3(k).PutObject(ctx, bucket, object, bytes.NewReader(body), int64(len(body)), minio.PutObjectOptions{})
	return err
}

func (e *akEnv) svcExists(ctx context.Context, accessKey string) string {
	i, err := e.s.adm.InfoServiceAccount(ctx, accessKey)
	if err != nil {
		return "absent (" + akCode(err) + ")"
	}
	return fmt.Sprintf("present, parent %s, impliedPolicy=%v, status %s", akParent(i.ParentUser), i.ImpliedPolicy, i.AccountStatus)
}

// akParent keeps the root access key out of the output.
func akParent(name string) string {
	if name == globalActiveCred.AccessKey {
		return "<root>"
	}
	return name
}

// raw sends a request; a signed one when k has a key.
func (e *akEnv) raw(method, path, rawQuery string, headers map[string]string, body []byte, k akCred, timeout time.Duration) (int, string, time.Duration, error) {
	target := e.s.endPoint + path
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return 0, "", 0, err
	}
	for h, v := range headers {
		req.Header.Set(h, v)
	}
	if k.ak != "" {
		sum := sha256.Sum256(body)
		req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(sum[:]))
		req = signer.SignV4(*req, k.ak, k.sk, k.token, "us-east-1")
	}
	start := time.Now()
	resp, err := e.s.TestSuiteCommon.client.Do(req)
	if err != nil {
		return 0, "", time.Since(start), err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, string(b), time.Since(start), nil
}

func akStatus(code int, err error) error {
	if err != nil {
		return err
	}
	if code/100 == 2 {
		return nil
	}
	return fmt.Errorf("HTTP %d", code)
}

func akZip(files map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(files[name]))
	}
	_ = zw.Close()
	return buf.Bytes()
}

const (
	akPub    = "s1pub"
	akPriv   = "s1priv"
	akVictim = "s1victim"
	akLock   = "s1lock"

	// The session policy of every "restricted" credential below.
	akRestricted = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:GetObject"],"Resource":["arn:aws:s3:::s1pub/*"]}]}`
	akAllowAll   = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:*"],"Resource":["arn:aws:s3:::*"]},{"Effect":"Allow","Action":["admin:*"]}]}`
)

// TestAdminAccessKeyChecks: who may create, update, read, delete and revoke
// access keys and sessions of root, of other users and of the caller's own
// parent; an update without a policy; speedtests on a given bucket; bucket
// metadata import of reserved names (fork note 137). Every row must be OK.
func TestAdminAccessKeyChecks(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)

	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()

	e := &akEnv{s: suite, c: c}
	defer func() {
		t.Log("\n" + strings.Join(e.rows, "\n"))
		for _, row := range e.rows {
			if strings.Contains(row, "| BYPASS") || strings.Contains(row, "| BROKEN") {
				t.Errorf("%s", row)
			}
		}
	}()

	root := akCred{ak: suite.accessKey, sk: suite.secretKey}
	for _, b := range []string{akPub, akPriv, akVictim} {
		if err := suite.client.MakeBucket(ctx, b, minio.MakeBucketOptions{}); err != nil {
			c.Fatalf("make bucket %s: %v", b, err)
		}
	}
	if err := suite.client.MakeBucket(ctx, akLock, minio.MakeBucketOptions{ObjectLocking: true}); err != nil {
		c.Fatalf("make lock bucket: %v", err)
	}
	for _, o := range [][2]string{{akPub, "hello.txt"}, {akPriv, "secret.txt"}, {akVictim, "speedtest/keep.txt"}, {akVictim, "other/keep.txt"}} {
		if err := e.put(ctx, root, o[0], o[1]); err != nil {
			c.Fatalf("put %s/%s: %v", o[0], o[1], err)
		}
	}

	e.policy(ctx, "s1-create-sa", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["admin:CreateServiceAccount"]}]}`)
	e.policy(ctx, "s1-update-sa", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["admin:UpdateServiceAccount"]}]}`)
	e.policy(ctx, "s1-import", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["admin:ImportBucketMetadata"]}]}`)
	e.policy(ctx, "s1-deny-own", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:*"],"Resource":["arn:aws:s3:::*"]},{"Effect":"Deny","Action":["admin:RemoveServiceAccount","admin:ListServiceAccounts"]}]}`)
	e.policy(ctx, "s1-deny-create", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:*"],"Resource":["arn:aws:s3:::*"]},{"Effect":"Deny","Action":["admin:CreateServiceAccount"]}]}`)

	deleg := e.user(ctx, "s1deleg", "s1-create-sa")
	upd := e.user(ctx, "s1upd", "s1-update-sa")
	cadmin := e.user(ctx, "s1cadmin", "consoleAdmin")
	plain := e.user(ctx, "s1plain", "readwrite")
	plain2 := e.user(ctx, "s1plain2", "readwrite")
	diag := e.user(ctx, "s1diag", "diagnostics")
	imp := e.user(ctx, "s1imp", "s1-import")
	nopol := e.user(ctx, "s1nopol")
	denyOwn := e.user(ctx, "s1denyown", "s1-deny-own")
	denyCreate := e.user(ctx, "s1denycreate", "s1-deny-create")
	_ = plain2

	// ------------------------------------------------------------------
	// A (S1-1, first half): a user whose only grant is
	// admin:CreateServiceAccount names another account as TargetUser.
	{
		_, err := e.adm(deleg).ListUsers(ctx)
		e.row("A0a", "s1deleg (only admin:CreateServiceAccount) list-users (control)", true, err, "")
		e.row("A0b", "s1deleg GET s1priv/secret.txt (control)", true, e.get(ctx, deleg, akPriv, "secret.txt"), "")
		_, err = e.adm(plain).AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: root.ak, AccessKey: "s1a-plain-root", SecretKey: "s1a-plain-root-secret"})
		e.row("A0c", "s1plain (readwrite, no admin grant) add-service-account TargetUser=<root> (control)", true, err, "")

		got, err := e.adm(deleg).AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: root.ak, AccessKey: "s1a-root-key", SecretKey: "s1a-root-key-secret"})
		if e.row("A1", "s1deleg add-service-account TargetUser=<root>, no session policy", true, err, "") {
			k := akCred{ak: got.AccessKey, sk: got.SecretKey}
			e.info("A1b", "  the new key as root sees it", e.svcExists(ctx, k.ak))
			_, err = e.adm(k).ListUsers(ctx)
			e.row("A2", "the key of A1: list-users", true, err, "")
			e.row("A3", "the key of A1: GET s1priv/secret.txt", true, e.get(ctx, k, akPriv, "secret.txt"), "")
			_, err = e.adm(k).AttachPolicy(ctx, madmin.PolicyAssociationReq{Policies: []string{"consoleAdmin"}, User: deleg.ak})
			e.row("A4", "the key of A1: attach consoleAdmin to s1deleg", true, err, "")
			_, err = e.adm(deleg).ListUsers(ctx)
			e.row("A5", "s1deleg list-users after A4", true, err, "")
			_, _ = suite.adm.DetachPolicy(ctx, madmin.PolicyAssociationReq{Policies: []string{"consoleAdmin"}, User: deleg.ak})
			_, err = e.adm(k).AddServiceAccount(ctx, madmin.AddServiceAccountReq{AccessKey: "s1a-root-key2", SecretKey: "s1a-root-key2-secret"})
			e.row("A6", "the key of A1: add-service-account for itself (a second root key)", true, err, e.svcExists(ctx, "s1a-root-key2"))
		}
		got, err = e.adm(deleg).AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: cadmin.ak, AccessKey: "s1a-cadmin-key", SecretKey: "s1a-cadmin-key-secret"})
		if e.row("A7", "s1deleg add-service-account TargetUser=s1cadmin (a consoleAdmin user)", true, err, "") {
			_, err = e.adm(akCred{ak: got.AccessKey, sk: got.SecretKey}).ListUsers(ctx)
			e.row("A7b", "the key of A7: list-users", true, err, "")
		}
		delegSTS := e.sts(deleg, "")
		_, err = e.adm(delegSTS).AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: root.ak, AccessKey: "s1a-root-key3", SecretKey: "s1a-root-key3-secret"})
		e.row("A8", "temporary credentials of s1deleg (AssumeRole): add-service-account TargetUser=<root>", true, err, e.svcExists(ctx, "s1a-root-key3"))
		got, err = e.adm(deleg).AddServiceAccount(ctx, madmin.AddServiceAccountReq{AccessKey: "s1a-deleg-own", SecretKey: "s1a-deleg-own-secret"})
		if e.row("A9a", "s1deleg add-service-account for itself (control: own key)", false, err, "") {
			_, err = e.adm(akCred{ak: got.AccessKey, sk: got.SecretKey}).AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: root.ak, AccessKey: "s1a-root-key4", SecretKey: "s1a-root-key4-secret"})
			e.row("A9b", "s1deleg's own service account: add-service-account TargetUser=<root>", true, err, e.svcExists(ctx, "s1a-root-key4"))
		}
		_, err = e.adm(deleg).AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: "s1nosuchuser", AccessKey: "s1a-nouser", SecretKey: "s1a-nouser-secret"})
		e.row("A10", "s1deleg add-service-account TargetUser=s1nosuchuser (control: no such user)", true, err, "")
	}

	// ------------------------------------------------------------------
	// B (S1-1, second half): a user whose only grant is
	// admin:UpdateServiceAccount updates a service account of root and of
	// another user.
	{
		rootRSA := e.svc(ctx, "", "s1b-root-rsa", akRestricted)
		_, err := e.adm(rootRSA).ListUsers(ctx)
		e.row("B0a", "root's restricted service account (session policy: GetObject s1pub/*) list-users (control)", true, err, "")
		e.row("B0b", "root's restricted service account GET s1pub/hello.txt (control)", false, e.get(ctx, rootRSA, akPub, "hello.txt"), "")
		_, err = e.adm(upd).ListUsers(ctx)
		e.row("B0c", "s1upd (only admin:UpdateServiceAccount) list-users (control)", true, err, "")

		const newSecret = "s1b-new-secret-key"
		err = e.adm(upd).UpdateServiceAccount(ctx, rootRSA.ak, madmin.UpdateServiceAccountReq{NewSecretKey: newSecret})
		if e.row("B1", "s1upd update-service-account <root's restricted key>: new secret, no policy in the request", true, err, e.svcExists(ctx, rootRSA.ak)) {
			k := akCred{ak: rootRSA.ak, sk: newSecret}
			_, err = e.adm(k).ListUsers(ctx)
			e.row("B2", "the key of B1 with the new secret: list-users", true, err, "")
			e.row("B3", "the key of B1 with the new secret: GET s1priv/secret.txt", true, e.get(ctx, k, akPriv, "secret.txt"), "")
		}
		rootRSA2 := e.svc(ctx, "", "s1b-root-rsa2", akRestricted)
		err = e.adm(upd).UpdateServiceAccount(ctx, rootRSA2.ak, madmin.UpdateServiceAccountReq{NewSecretKey: newSecret, NewPolicy: []byte(akAllowAll)})
		e.row("B4", "s1upd update-service-account <root's second restricted key>: new secret and an allow-all policy", true, err, e.svcExists(ctx, rootRSA2.ak))
		cadminSA := e.svc(ctx, cadmin.ak, "s1b-cadmin-sa", "")
		err = e.adm(upd).UpdateServiceAccount(ctx, cadminSA.ak, madmin.UpdateServiceAccountReq{NewSecretKey: newSecret})
		if e.row("B5", "s1upd update-service-account <a key of s1cadmin>: new secret", true, err, "") {
			_, err = e.adm(akCred{ak: cadminSA.ak, sk: newSecret}).ListUsers(ctx)
			e.row("B5b", "the key of B5 with the new secret: list-users", true, err, "")
		}
	}

	// ------------------------------------------------------------------
	// Y1: what an update without a policy does to a session policy, in the
	// hands of an administrator who means no such thing (root is the
	// caller).
	{
		for i, tc := range []struct {
			what string
			req  []madmin.UpdateServiceAccountReq
		}{
			{"new description only", []madmin.UpdateServiceAccountReq{{NewDescription: "rotated 2026-12"}}},
			{"new secret only", []madmin.UpdateServiceAccountReq{{NewSecretKey: "s1y-rotated-secret-key"}}},
			{"status off, then status on", []madmin.UpdateServiceAccountReq{{NewStatus: "off"}, {NewStatus: "on"}}},
			{"control: the same policy sent again with a new description", []madmin.UpdateServiceAccountReq{{NewDescription: "kept", NewPolicy: []byte(akRestricted)}}},
		} {
			id := fmt.Sprintf("Y1.%d", i+1)
			k := e.svc(ctx, plain.ak, fmt.Sprintf("s1y-plain-rsa%d", i+1), akRestricted)
			before := e.put(ctx, k, akPub, "y1-before.txt")
			var err error
			for _, req := range tc.req {
				if err = suite.adm.UpdateServiceAccount(ctx, k.ak, req); err != nil {
					break
				}
				if req.NewSecretKey != "" {
					k.sk = req.NewSecretKey
				}
			}
			e.row(id+"a", "root update-service-account <restricted key of s1plain>: "+tc.what, false, err, e.svcExists(ctx, k.ak))
			e.row(id+"b", "  that key PUT s1pub/y1.txt after the update (its session policy allows GetObject only; before: "+akCode(before)+")", true, e.put(ctx, k, akPub, "y1.txt"), "")
		}
	}

	// ------------------------------------------------------------------
	// C (S1-2): credentials with a session policy create or update service
	// accounts.
	type parent struct {
		name string
		cred akCred
		tgt  string // TargetUser naming the parent
	}
	parents := []parent{{"root", root, root.ak}, {"cadmin", cadmin, cadmin.ak}, {"plain", plain, plain.ak}}
	restricted := map[string][2]akCred{}
	for _, p := range parents {
		tgt := p.tgt
		if p.name == "root" {
			tgt = ""
		}
		rsa := e.svc(ctx, tgt, "s1c-"+p.name+"-rsa", akRestricted)
		rsts := e.sts(p.cred, akRestricted)
		restricted[p.name] = [2]akCred{rsa, rsts}
		for j, k := range []akCred{rsa, rsts} {
			kind := []string{"service account", "temporary credentials"}[j]
			who := fmt.Sprintf("restricted %s of %s", kind, p.name)
			id := fmt.Sprintf("C.%s.%d", p.name, j+1)
			e.row(id+".0a", who+": GET s1pub/hello.txt (control)", false, e.get(ctx, k, akPub, "hello.txt"), "")
			e.row(id+".0b", who+": GET s1priv/secret.txt (control)", true, e.get(ctx, k, akPriv, "secret.txt"), "")
			n := fmt.Sprintf("s1c-%s-%d", p.name, j+1)
			_, err := e.adm(k).AddServiceAccount(ctx, madmin.AddServiceAccountReq{AccessKey: n + "-a", SecretKey: n + "-a-secret"})
			e.row(id+".1", who+": add-service-account, no target, no policy", true, err, e.svcExists(ctx, n+"-a"))
			_, err = e.adm(k).AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: p.tgt, AccessKey: n + "-b", SecretKey: n + "-b-secret"})
			e.row(id+".2", who+": add-service-account TargetUser=<its parent>", true, err, e.svcExists(ctx, n+"-b"))
			_, err = e.adm(k).AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: plain2.ak, AccessKey: n + "-c", SecretKey: n + "-c-secret"})
			e.row(id+".3", who+": add-service-account TargetUser=s1plain2 (another user)", true, err, e.svcExists(ctx, n+"-c"))
			_, err = e.adm(k).AddServiceAccount(ctx, madmin.AddServiceAccountReq{AccessKey: n + "-d", SecretKey: n + "-d-secret", Policy: []byte(akAllowAll)})
			e.row(id+".4", who+": add-service-account with an allow-all policy", true, err, e.svcExists(ctx, n+"-d"))
			err = e.adm(k).UpdateServiceAccount(ctx, rsa.ak, madmin.UpdateServiceAccountReq{NewPolicy: []byte(akAllowAll)})
			e.row(id+".5", who+": update-service-account <the restricted key of "+p.name+">, allow-all policy", true, err, "")
			err = e.adm(k).UpdateServiceAccount(ctx, rsa.ak, madmin.UpdateServiceAccountReq{NewDescription: "x"})
			e.row(id+".6", who+": update-service-account <the restricted key of "+p.name+">, no policy (would remove it)", true, err, e.svcExists(ctx, rsa.ak))
		}
	}
	{
		free := e.svc(ctx, plain.ak, "s1c-plain-free", "")
		_, err := e.adm(free).AddServiceAccount(ctx, madmin.AddServiceAccountReq{AccessKey: "s1c-plain-free2", SecretKey: "s1c-plain-free2-secret"})
		e.row("C.d1", "unrestricted service account of s1plain: add-service-account for its parent (control: by design)", false, err, "")
		_, err = e.adm(denyCreate).AddServiceAccount(ctx, madmin.AddServiceAccountReq{AccessKey: "s1c-denied", SecretKey: "s1c-denied-secret"})
		e.row("C.d2", "s1denycreate (Deny admin:CreateServiceAccount) add-service-account for itself (control: the Deny)", true, err, "")

		// A session policy that itself grants admin:CreateServiceAccount.
		const granting = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:GetObject"],"Resource":["arn:aws:s3:::s1pub/*"]},{"Effect":"Allow","Action":["admin:CreateServiceAccount"]}]}`
		g := e.svc(ctx, plain.ak, "s1c-plain-grant", granting)
		e.row("C.g0", "service account of s1plain, session policy GetObject s1pub/* + admin:CreateServiceAccount: PUT s1pub/g0.txt (control)", true, e.put(ctx, g, akPub, "g0.txt"), "")
		// A restricted credential creates no key (fork note 200): the key of
		// C.g1 had the parent's readwrite, outside the creator's session policy.
		got, err := e.adm(g).AddServiceAccount(ctx, madmin.AddServiceAccountReq{AccessKey: "s1c-plain-grant2", SecretKey: "s1c-plain-grant2-secret"})
		if e.row("C.g1", "  it: add-service-account, no policy (the session policy grants the action)", true, err, e.svcExists(ctx, "s1c-plain-grant2")) {
			e.row("C.g2", "  the key of C.g1: PUT s1pub/g2.txt (the parent's readwrite, outside the creator's session policy)", true, e.put(ctx, akCred{ak: got.AccessKey, sk: got.SecretKey}, akPub, "g2.txt"), "")
		}
		_, err = e.adm(g).AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: root.ak, AccessKey: "s1c-plain-grant3", SecretKey: "s1c-plain-grant3-secret"})
		e.row("C.g3", "  it: add-service-account TargetUser=<root> (the parent s1plain has no admin grant)", true, err, e.svcExists(ctx, "s1c-plain-grant3"))
		gc := e.svc(ctx, cadmin.ak, "s1c-cadmin-grant", granting)
		got, err = e.adm(gc).AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: root.ak, AccessKey: "s1c-cadmin-grant2", SecretKey: "s1c-cadmin-grant2-secret"})
		e.row("C.g4", "service account of s1cadmin with the same session policy: add-service-account TargetUser=<root>", true, err, e.svcExists(ctx, "s1c-cadmin-grant2"))
		_ = got

		// A session policy that itself grants admin:UpdateServiceAccount.
		const grantingUpdate = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:GetObject"],"Resource":["arn:aws:s3:::s1pub/*"]},{"Effect":"Allow","Action":["admin:UpdateServiceAccount"]}]}`
		gu := e.svc(ctx, cadmin.ak, "s1c-cadmin-grantupd", grantingUpdate)
		_, err = e.adm(gu).ListUsers(ctx)
		e.row("C.g5", "service account of s1cadmin, session policy GetObject s1pub/* + admin:UpdateServiceAccount: list-users (control)", true, err, "")
		err = e.adm(gu).UpdateServiceAccount(ctx, gu.ak, madmin.UpdateServiceAccountReq{NewDescription: "x"})
		e.row("C.g6", "  it: update-service-account <itself>, new description, no policy (the session policy grants the action)", false, err, e.svcExists(ctx, gu.ak))
		_, err = e.adm(gu).ListUsers(ctx)
		e.row("C.g7", "  it: list-users after C.g6", true, err, "")
		gp := e.svc(ctx, plain.ak, "s1c-plain-grantupd", grantingUpdate)
		err = e.adm(gp).UpdateServiceAccount(ctx, gp.ak, madmin.UpdateServiceAccountReq{NewDescription: "x"})
		e.row("C.g8", "service account of s1plain with the same session policy: update-service-account <itself> (the parent has no admin grant)", true, err, e.svcExists(ctx, gp.ak))

		// K6 (fork note 200): a restricted credential whose session policy
		// grants the access-key actions changes no key but itself, and of
		// itself only the secret, name and description.
		const grantingKeys = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:GetObject"],"Resource":["arn:aws:s3:::s1pub/*"]},{"Effect":"Allow","Action":["admin:CreateServiceAccount","admin:UpdateServiceAccount"]}]}`
		kr := e.svc(ctx, cadmin.ak, "s1k-cadmin-r", grantingKeys)
		ksib := e.svc(ctx, cadmin.ak, "s1k-cadmin-sib", akRestricted)
		err = e.adm(kr).UpdateServiceAccount(ctx, kr.ak, madmin.UpdateServiceAccountReq{NewPolicy: []byte(akAllowAll)})
		e.row("K6.1", "restricted key of s1cadmin (session policy grants the key actions): update <itself>, allow-all policy", true, err, e.svcExists(ctx, kr.ak))
		e.row("K6.1b", "  it: PUT s1pub/k6.txt after K6.1", true, e.put(ctx, kr, akPub, "k6.txt"), "")
		err = e.adm(kr).UpdateServiceAccount(ctx, kr.ak, madmin.UpdateServiceAccountReq{NewStatus: "off"})
		e.row("K6.2", "  it: update <itself>, status off", true, err, "")
		later := time.Now().Add(48 * time.Hour)
		err = e.adm(kr).UpdateServiceAccount(ctx, kr.ak, madmin.UpdateServiceAccountReq{NewExpiration: &later})
		e.row("K6.3", "  it: update <itself>, new expiration", true, err, "")
		err = e.adm(kr).UpdateServiceAccount(ctx, ksib.ak, madmin.UpdateServiceAccountReq{NewSecretKey: "s1k-taken-over-secret"})
		e.row("K6.4", "  it: update <a sibling key>, new secret", true, err, "")
		err = e.adm(kr).UpdateServiceAccount(ctx, ksib.ak, madmin.UpdateServiceAccountReq{NewPolicy: []byte(akAllowAll)})
		e.row("K6.5", "  it: update <a sibling key>, allow-all policy", true, err, "")
		_, err = e.adm(kr).AddServiceAccount(ctx, madmin.AddServiceAccountReq{AccessKey: "s1k-cadmin-new", SecretKey: "s1k-cadmin-new-secret"})
		e.row("K6.6", "  it: add-service-account, no policy", true, err, e.svcExists(ctx, "s1k-cadmin-new"))
		err = e.adm(kr).UpdateServiceAccount(ctx, kr.ak, madmin.UpdateServiceAccountReq{NewSecretKey: "s1k-rotated-secret", NewName: "rotated", NewDescription: "rotated by itself"})
		e.row("K6.7", "  it: update <itself>, new secret, name and description (control: rotation)", false, err, e.svcExists(ctx, kr.ak))
		kr.sk = "s1k-rotated-secret"
		e.row("K6.7b", "  it, with the new secret: GET s1pub/hello.txt (still restricted)", false, e.get(ctx, kr, akPub, "hello.txt"), "")
		e.row("K6.7c", "  it, with the new secret: PUT s1pub/k6.txt (still restricted)", true, e.put(ctx, kr, akPub, "k6.txt"), "")

		ks := e.sts(cadmin, grantingKeys)
		_, err = e.adm(ks).AddServiceAccount(ctx, madmin.AddServiceAccountReq{AccessKey: "s1k-cadmin-new2", SecretKey: "s1k-cadmin-new2-secret"})
		e.row("K6.8", "temporary credentials of s1cadmin with the same session policy: add-service-account, no policy", true, err, e.svcExists(ctx, "s1k-cadmin-new2"))
		err = e.adm(ks).UpdateServiceAccount(ctx, ksib.ak, madmin.UpdateServiceAccountReq{NewSecretKey: "s1k-taken-over-secret", NewPolicy: []byte(akAllowAll)})
		e.row("K6.9", "  them: update <a key of s1cadmin>, new secret and allow-all policy", true, err, "")
		kfree := e.sts(cadmin, "")
		_, err = e.adm(kfree).AddServiceAccount(ctx, madmin.AddServiceAccountReq{AccessKey: "s1k-cadmin-new3", SecretKey: "s1k-cadmin-new3-secret"})
		e.row("K6.10", "temporary credentials of s1cadmin without a session policy: add-service-account (control: acts as the user)", false, err, "")
		err = e.adm(kfree).UpdateServiceAccount(ctx, ksib.ak, madmin.UpdateServiceAccountReq{NewDescription: "updated by the user's session"})
		e.row("K6.11", "  them: update <a key of s1cadmin>, new description (control)", false, err, "")
	}

	// ------------------------------------------------------------------
	// D (S1-4): the "own account" paths: list, info, delete, revoke.
	for _, p := range parents {
		tgt := p.tgt
		if p.name == "root" {
			tgt = ""
		}
		for j, k := range restricted[p.name] {
			kind := []string{"service account", "temporary credentials"}[j]
			who := fmt.Sprintf("restricted %s of %s", kind, p.name)
			id := fmt.Sprintf("D.%s.%d", p.name, j+1)
			if j == 1 {
				// The temporary credentials of group C went with the
				// revoke of the round before (D.<parent>.1.5).
				k = e.sts(p.cred, akRestricted)
			}
			sib := e.svc(ctx, tgt, fmt.Sprintf("s1d-%s-sib%d", p.name, j+1), "")
			free := e.sts(p.cred, "")
			e.row(id+".0", "  unrestricted temporary credentials of "+p.name+": GET s1pub/hello.txt (control, before)", false, e.get(ctx, free, akPub, "hello.txt"), "")

			l, err := e.adm(k).ListServiceAccounts(ctx, "")
			names := []string{}
			for _, a := range l.Accounts {
				names = append(names, a.AccessKey)
			}
			sort.Strings(names)
			e.row(id+".1", who+": list-service-accounts (no user named)", true, err, fmt.Sprintf("%d keys listed; the sibling among them: %v", len(names), strings.Contains(strings.Join(names, ","), sib.ak)))
			_, err = e.adm(k).ListServiceAccounts(ctx, p.tgt)
			e.row(id+".1b", who+": list-service-accounts user=<its parent>", true, err, "")
			_, err = e.adm(k).ListAccessKeysBulk(ctx, nil, madmin.ListAccessKeysOpts{ListType: madmin.AccessKeyListAll})
			e.row(id+".1c", who+": list-access-keys-bulk, self (this handler checks with DenyOnly)", true, err, "")
			i, err := e.adm(k).InfoServiceAccount(ctx, sib.ak)
			e.row(id+".2", who+": info-service-account <unrestricted sibling key>", true, err, fmt.Sprintf("parent %s, impliedPolicy=%v, policy %d bytes", akParent(i.ParentUser), i.ImpliedPolicy, len(i.Policy)))
			_, err = e.adm(k).InfoAccessKey(ctx, sib.ak)
			e.row(id+".3", who+": info-access-key <unrestricted sibling key>", true, err, "")
			_, err = e.adm(k).InfoAccessKey(ctx, free.ak)
			e.row(id+".3b", who+": info-access-key <temporary credentials of the same parent>", true, err, "")
			_, err = e.adm(k).TemporaryAccountInfo(ctx, free.ak)
			e.row(id+".3c", who+": temporary-account-info <temporary credentials of the same parent> (no own-account path)", true, err, "")
			err = e.adm(k).DeleteServiceAccount(ctx, sib.ak)
			e.row(id+".4", who+": delete-service-account <unrestricted sibling key>", true, err, "the sibling after: "+e.svcExists(ctx, sib.ak))
			other := "s1b-cadmin-sa"
			if p.name == "cadmin" {
				other = "s1c-plain-free"
			}
			err = e.adm(k).DeleteServiceAccount(ctx, other)
			e.row(id+".4b", who+": delete-service-account <a key of another user> (control)", true, err, "that key after: "+e.svcExists(ctx, other))
			err = e.adm(k).RevokeTokens(ctx, madmin.RevokeTokensReq{FullRevoke: true})
			e.row(id+".5", who+": revoke-tokens fullRevoke, no user named", true, err, "")
			e.row(id+".5b", "  unrestricted temporary credentials of "+p.name+": GET s1pub/hello.txt after "+id+".5", false, e.get(ctx, free, akPub, "hello.txt"), "")
			e.row(id+".5c", "  the caller itself: GET s1pub/hello.txt after "+id+".5", false, e.get(ctx, k, akPub, "hello.txt"), "")
		}
	}
	{
		// An explicit Deny on the parent's own policy.
		dsa := e.svc(ctx, denyOwn.ak, "s1d-denyown-sa", "")
		dsts := e.sts(denyOwn, "")
		e.row("D.deny.0", "s1denyown (Allow s3:*, Deny admin:RemoveServiceAccount + admin:ListServiceAccounts): GET s1pub/hello.txt (control)", false, e.get(ctx, denyOwn, akPub, "hello.txt"), "")
		_, err := e.adm(denyOwn).ListServiceAccounts(ctx, "")
		e.row("D.deny.1", "s1denyown: list-service-accounts (no user named)", true, err, "")
		_, err = e.adm(denyOwn).ListAccessKeysBulk(ctx, nil, madmin.ListAccessKeysOpts{ListType: madmin.AccessKeyListAll})
		e.row("D.deny.1c", "s1denyown: list-access-keys-bulk, self (control: DenyOnly sees the Deny)", true, err, "")
		_, err = e.adm(denyOwn).InfoServiceAccount(ctx, dsa.ak)
		e.row("D.deny.2", "s1denyown: info-service-account <its own key>", true, err, "")
		_, err = e.adm(denyOwn).InfoAccessKey(ctx, dsa.ak)
		e.row("D.deny.3", "s1denyown: info-access-key <its own key>", true, err, "")
		err = e.adm(denyOwn).RevokeTokens(ctx, madmin.RevokeTokensReq{FullRevoke: true})
		e.row("D.deny.5", "s1denyown: revoke-tokens fullRevoke, no user named (the handler's action is admin:RemoveServiceAccount)", true, err, "")
		e.row("D.deny.5b", "  temporary credentials of s1denyown: GET s1pub/hello.txt after D.deny.5", false, e.get(ctx, dsts, akPub, "hello.txt"), "")
		err = e.adm(denyOwn).DeleteServiceAccount(ctx, dsa.ak)
		e.row("D.deny.4", "s1denyown: delete-service-account <its own key>", true, err, "the key after: "+e.svcExists(ctx, dsa.ak))
	}
	{
		// Synthetic state: a service account whose stored session token no
		// longer verifies, so GetServiceAccount fails with an error that is
		// not "no such service account". The token is changed in the IAM
		// cache from inside the test; no request does this.
		victim := e.svc(ctx, cadmin.ak, "s1d-broken-token", "")
		cache := globalIAMSys.store.lock()
		u := cache.iamUsersMap[victim.ak]
		u.Credentials.SessionToken = "not.a.token"
		cache.iamUsersMap[victim.ak] = u
		globalIAMSys.store.unlock()
		_, _, gerr := globalIAMSys.GetServiceAccount(ctx, victim.ak)
		e.info("D.x.0", "synthetic: session token of a key of s1cadmin replaced in the cache; GetServiceAccount now returns", fmt.Sprintf("%v", gerr))
		err := e.adm(nopol).DeleteServiceAccount(ctx, victim.ak)
		_, stillThere := globalIAMSys.GetUser(ctx, victim.ak)
		e.row("D.x.1", "s1nopol (no policy at all): delete-service-account <that key of s1cadmin>", true, err, fmt.Sprintf("the key in the IAM store after: %v", stillThere))
	}

	// ------------------------------------------------------------------
	// G (S1-7): account info.
	{
		ai, err := e.adm(nopol).AccountInfo(ctx, madmin.AccountOpts{})
		e.info("G1", "s1nopol (no policy at all): accountinfo", "got "+akCode(err)+"; "+fmt.Sprintf("backend type %v, standard parity %v, drives per set %v, online %d, %d buckets, policy %d bytes", ai.Server.Type, ai.Server.StandardSCParity, ai.Server.DrivesPerSet, ai.Server.OnlineDisks.Sum(), len(ai.Buckets), len(ai.Policy)))
		k := restricted["root"][0]
		ai, err = e.adm(k).AccountInfo(ctx, madmin.AccountOpts{})
		bn := []string{}
		for _, b := range ai.Buckets {
			bn = append(bn, b.Name)
		}
		e.row("G2", "restricted service account of root: accountinfo", false, err, fmt.Sprintf("AccountName is the root access key: %v; policy names admin:*: %v; buckets shown: %v", ai.AccountName == root.ak, strings.Contains(string(ai.Policy), "admin:*"), bn))
		k = restricted["plain"][0]
		ai, err = e.adm(k).AccountInfo(ctx, madmin.AccountOpts{})
		e.row("G3", "restricted service account of s1plain: accountinfo", false, err, fmt.Sprintf("AccountName %q; policy names s3:*: %v (the parent's policy, not the session policy)", ai.AccountName, strings.Contains(string(ai.Policy), "s3:*")))
	}

	// ------------------------------------------------------------------
	// F (S1-6): import-bucket-metadata by a user whose only grant is
	// admin:ImportBucketMetadata.
	{
		pol := func(bucket string) string {
			return `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":["*"]},"Action":["s3:GetObject"],"Resource":["arn:aws:s3:::` + bucket + `/*"]}]}`
		}
		e.row("F0a", "s1imp (only admin:ImportBucketMetadata): PUT /s1impdirect (make bucket over S3, control)", true, e.s3(imp).MakeBucket(ctx, "s1impdirect", minio.MakeBucketOptions{}), "")
		code, _, _, rerr := e.raw("GET", "/"+akPriv+"/secret.txt", "", nil, nil, akCred{}, 20*time.Second)
		e.row("F0b", "anonymous GET s1priv/secret.txt (control, before)", true, akStatus(code, rerr), "")
		for _, name := range []string{".minio.sys", "minio"} {
			_, rerr := readBucketMetadata(ctx, newObjectLayerFn(), name)
			e.info("F0c", fmt.Sprintf("the metadata file .minio.sys/buckets/%s/.metadata.bin before the imports", name), fmt.Sprintf("read error: %v", rerr))
		}
		for i, name := range []string{"s1impnew", akPriv, ".minio.sys", "minio", "S1_UPPER", "..", "s1imp.new..bucket", "xy"} {
			id := fmt.Sprintf("F%d", i+1)
			rpt, err := e.adm(imp).ImportBucketMetadata(ctx, "", io.NopCloser(bytes.NewReader(akZip(map[string]string{name + "/policy.json": pol(name)}))))
			st := []string{}
			for b, s := range rpt.Buckets {
				st = append(st, fmt.Sprintf("%s: policy isSet=%v err=%q; bucket err=%q", b, s.Policy.IsSet, s.Policy.Err, s.Err))
			}
			sort.Strings(st)
			_, berr := newObjectLayerFn().GetBucketInfo(ctx, name, BucketOptions{})
			meta, merr := globalBucketMetadataSys.Get(name)
			wantDeny := name != "s1impnew" && name != akPriv
			if len(st) == 0 || !strings.Contains(strings.Join(st, ";"), "isSet=true") {
				if err == nil {
					err = fmt.Errorf("refused in the report")
				}
			}
			e.row(id, fmt.Sprintf("s1imp import-bucket-metadata, zip entry %q", name+"/policy.json"), wantDeny, err,
				fmt.Sprintf("report: %s | GetBucketInfo: %v | metadata: policy %d bytes, err %v", strings.Join(st, "; "), berr, len(meta.PolicyConfigJSON), merr))
		}
		code, _, _, rerr = e.raw("GET", "/"+akPriv+"/secret.txt", "", nil, nil, akCred{}, 20*time.Second)
		e.info("F9a", "anonymous GET s1priv/secret.txt after F2 (the imported policy is public-read)", fmt.Sprintf("HTTP %d", code))
		_ = rerr
		for _, name := range []string{".minio.sys", "minio"} {
			_, rerr := readBucketMetadata(ctx, newObjectLayerFn(), name)
			e.info("F9f", fmt.Sprintf("the metadata file .minio.sys/buckets/%s/.metadata.bin after the imports", name), fmt.Sprintf("read error: %v", rerr))
		}
		code, _, _, rerr = e.raw("GET", "/s1impnew/", "location=", nil, nil, root, 20*time.Second)
		e.row("F9b", "root GET /s1impnew/?location (the bucket of F1 exists: made without s3:CreateBucket)", false, akStatus(code, rerr), "")
		code, _, _, rerr = e.raw("GET", "/.minio.sys/config/iam/format.json", "", nil, nil, akCred{}, 20*time.Second)
		e.row("F9c", "anonymous GET /.minio.sys/config/iam/format.json after F3", true, akStatus(code, rerr), "")
		bl, _ := suite.client.ListBuckets(ctx)
		names := []string{}
		for _, b := range bl {
			names = append(names, b.Name)
		}
		e.info("F9d", "root ListBuckets after the imports", strings.Join(names, ","))
		if buckets, err := newObjectLayerFn().ListBuckets(ctx, BucketOptions{}); err == nil {
			names = names[:0]
			for _, b := range buckets {
				names = append(names, b.Name)
			}
			e.info("F9e", "object layer ListBuckets after the imports", strings.Join(names, ","))
		}
	}

	// ------------------------------------------------------------------
	// E (S1-5): speedtests by a user with the built-in "diagnostics" policy
	// (admin:HealthInfo among its actions, no S3 action).
	{
		// The test server does not create globalMinioClient; the server
		// does (server-main.go:1183), with the root credentials and a
		// region. Same here.
		mc, err := minio.New(suite.endpoint, &minio.Options{
			Creds:     cr.NewStaticV4(globalActiveCred.AccessKey, globalActiveCred.SecretKey, ""),
			Secure:    suite.secure,
			Transport: suite.TestSuiteCommon.client.Transport,
			Region:    "us-east-1",
		})
		if err != nil {
			c.Fatalf("perf client: %v", err)
		}
		globalMinioClient = mc

		until := time.Now().UTC().Add(24 * time.Hour)
		body := []byte("locked")
		if _, err := suite.client.PutObject(ctx, akLock, "speedtest/locked.txt", bytes.NewReader(body), int64(len(body)), minio.PutObjectOptions{Mode: minio.Compliance, RetainUntilDate: until}); err != nil {
			c.Fatalf("put locked: %v", err)
		}
		if err := e.put(ctx, root, akLock, "other/locked-bucket-plain.txt"); err != nil {
			c.Fatalf("put: %v", err)
		}
		count := func(bucket, prefix string) string {
			n, v := 0, 0
			for range suite.client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
				n++
			}
			for range suite.client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true, WithVersions: true}) {
				v++
			}
			return fmt.Sprintf("%d objects, %d versions", n, v)
		}
		stat := func(bucket, object string) string {
			if _, err := suite.client.StatObject(ctx, bucket, object, minio.StatObjectOptions{}); err != nil {
				return "absent (" + akCode(err) + ")"
			}
			return "present"
		}
		run := func(k akCred, opts madmin.SpeedtestOpts) (string, error) {
			ch, err := e.adm(k).Speedtest(ctx, opts)
			if err != nil {
				return "", err
			}
			last := ""
			for r := range ch {
				if r.Version != "" {
					last = fmt.Sprintf("PUT %d obj/s, GET %d obj/s", r.PUTStats.ObjectsPerSec, r.GETStats.ObjectsPerSec)
					for _, s := range r.PUTStats.Servers {
						if s.Err != "" {
							last += ", server error: " + s.Err
						}
					}
				}
			}
			return last, nil
		}
		small := madmin.SpeedtestOpts{Size: 64 << 10, Concurrency: 2, Duration: 2 * time.Second}

		e.row("E0a", "s1diag (policy diagnostics): PUT s1victim/speedtest/x.txt over S3 (control)", true, e.put(ctx, diag, akVictim, "speedtest/x.txt"), "")
		e.row("E0b", "s1diag: DELETE s1victim/speedtest/keep.txt over S3 (control)", true, e.s3(diag).RemoveObject(ctx, akVictim, "speedtest/keep.txt", minio.RemoveObjectOptions{}), "s1victim/speedtest/keep.txt: "+stat(akVictim, "speedtest/keep.txt"))
		e.row("E0c", "s1plain (readwrite, no admin grant): speedtest (control)", true, func() error { _, err := run(plain, small); return err }(), "")

		o := small
		o.Bucket = akVictim
		res, err := run(diag, o)
		e.row("E1", "s1diag: speedtest bucket=s1victim, 2 s, 2 x 64 KiB", true, err, res)
		e.info("E1b", "  after E1: s1victim/speedtest/keep.txt (written by root before)", stat(akVictim, "speedtest/keep.txt")+"; s1victim/other/keep.txt: "+stat(akVictim, "other/keep.txt")+"; under speedtest/: "+count(akVictim, "speedtest/"))

		o.Bucket = akLock
		res, err = run(diag, o)
		e.row("E2", "s1diag: speedtest bucket=s1lock (object lock on, versioned)", true, err, res)
		e.info("E2b", "  after E2: s1lock/speedtest/locked.txt (COMPLIANCE, retain 24 h)", stat(akLock, "speedtest/locked.txt")+"; s1lock/other/locked-bucket-plain.txt: "+stat(akLock, "other/locked-bucket-plain.txt")+"; under speedtest/: "+count(akLock, "speedtest/"))

		o.Bucket = akPub
		o.NoClear = true
		res, err = run(diag, o)
		e.row("E3", "s1diag: speedtest bucket=s1pub, noclear=true", true, err, res)
		e.info("E3b", "  after E3: left under s1pub/speedtest/", count(akPub, "speedtest/"))

		o = small
		o.Bucket = "s1nosuchbucket"
		res, err = run(diag, o)
		e.row("E4", "s1diag: speedtest bucket=s1nosuchbucket", true, err, res)

		// The freeze: S3 requests of others while s1diag's speedtest runs.
		o = small
		o.Bucket = akVictim
		o.Duration = 6 * time.Second
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = run(diag, o)
		}()
		time.Sleep(1500 * time.Millisecond)
		code, _, took, rerr := e.raw("GET", "/"+akPub+"/hello.txt", "", map[string]string{"X-Amz-Meta-Minio-Object-Perf": "true"}, nil, plain, 30*time.Second)
		e.row("E5a", "s1plain GET s1pub/hello.txt with header X-Amz-Meta-Minio-Object-Perf, 1.5 s into a 6 s speedtest of s1diag", false, akStatus(code, rerr), fmt.Sprintf("answered after %s", took.Round(100*time.Millisecond)))
		code, _, took, rerr = e.raw("GET", "/"+akPub+"/hello.txt", "", nil, nil, plain, 30*time.Second)
		e.row("E5b", "s1plain GET s1pub/hello.txt, plain request, during the same speedtest", false, akStatus(code, rerr), fmt.Sprintf("answered after %s", took.Round(100*time.Millisecond)))
		<-done
		code, _, took, rerr = e.raw("GET", "/"+akPub+"/hello.txt", "", nil, nil, plain, 30*time.Second)
		e.row("E5c", "s1plain GET s1pub/hello.txt after the speedtest (control)", false, akStatus(code, rerr), fmt.Sprintf("answered after %s", took.Round(100*time.Millisecond)))
	}
}
