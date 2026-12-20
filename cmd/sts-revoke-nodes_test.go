// Copyright (c) 2015-2026 MinIO, Inc.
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

package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
)

// TestSTSRevocationReachesEveryNode (fork note 195): a session removed from
// disk by another node leaves this node's cache at the next IAM refresh;
// revoke-tokens checks the caller's permission before it tells a lookup
// error, and an admin revokes by a DN the directory does not answer for; an
// access key expiry out of range is a 400.
func TestSTSRevocationReachesEveryNode(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	e := &ipEnv{s: suite, c: c, t: t}
	e.user(ctx, "s1user", "s1user-secret-123", "readwrite", "")

	t.Run("refresh drops a session gone from disk", func(t *testing.T) {
		session := func() ipCreds {
			code, body, cr, ok := e.assumeRole("s1user", "s1user-secret-123", nil)
			if !ok {
				t.Fatalf("assume role: %d %s", code, body)
			}
			return cr
		}
		gone, kept := session(), session()
		cached := func(key string) bool {
			_, ok, err := globalIAMSys.CheckKey(ctx, key)
			if err != nil {
				t.Fatalf("check key %s: %v", key, err)
			}
			return ok
		}
		if !cached(gone.ak) || !cached(kept.ak) {
			t.Fatal("new sessions are not valid")
		}
		// As another node's revoke-tokens leaves it: off disk, in this cache.
		if err := globalIAMSys.store.deleteUserIdentity(ctx, gone.ak, stsUser); err != nil {
			t.Fatal(err)
		}
		if err := globalIAMSys.Load(ctx, false); err != nil {
			t.Fatal(err)
		}
		if cached(gone.ak) {
			t.Error("a session removed from disk is still valid after the refresh")
		}
		if !cached(kept.ak) {
			t.Error("the refresh dropped a session that is on disk")
		}
	})

	t.Run("revoke-tokens with the directory not answering", func(t *testing.T) {
		globalIAMSys.SetUsersSysType(LDAPUsersSysType)
		addr := globalIAMSys.LDAPConfig.LDAP.ServerAddr
		globalIAMSys.LDAPConfig.LDAP.ServerAddr = "127.0.0.1:65536"
		defer func() {
			globalIAMSys.SetUsersSysType(MinIOUsersSysType)
			globalIAMSys.LDAPConfig.LDAP.ServerAddr = addr
		}()
		const dn = "uid=gone,ou=people,dc=example,dc=org"
		revoke := func(ak, sk, user string) (int, string) {
			q := url.Values{"user": {user}, "fullRevoke": {"true"}}
			code, body, _ := e.do(ipReq{
				method: http.MethodPost, path: "/minio/admin/v3/revoke-tokens/" + madmin.LDAPProvider,
				rawQuery: q.Encode(), accessKey: ak, secretKey: sk,
			})
			return code, ipCode(body)
		}
		for _, tc := range []struct {
			who, ak, sk, user string
			want              int
		}{
			{"a user, a DN", "s1user", "s1user-secret-123", dn, http.StatusForbidden},
			{"a user, a login name", "s1user", "s1user-secret-123", "nobody", http.StatusForbidden},
			{"root, a DN", suite.accessKey, suite.secretKey, dn, http.StatusNoContent},
			{"root, a login name", suite.accessKey, suite.secretKey, "nobody", http.StatusNotFound},
		} {
			if code, apiCode := revoke(tc.ak, tc.sk, tc.user); code != tc.want {
				t.Errorf("%s: %d %s, want %d", tc.who, code, apiCode, tc.want)
			}
		}

		// A policy mapping a peer site replicates for an LDAP user, with
		// this site's directory not answering: an error, not a panic.
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("site replication of a mapping: panic %v", r)
				}
			}()
			err := globalSiteReplicationSys.PeerPolicyMappingHandler(ctx, &madmin.SRPolicyMapping{
				UserOrGroup: dn, UserType: int(stsUser), Policy: "readwrite",
			}, time.Time{})
			if err == nil {
				t.Error("site replication of a mapping: no error with the directory not answering")
			}
		}()
	})

	t.Run("access key expiry out of range", func(t *testing.T) {
		// Sent as a raw request: madmin refuses such an expiry itself.
		add := func(d time.Duration) (int, string) {
			exp := time.Now().Add(d)
			data, err := json.Marshal(madmin.AddServiceAccountReq{Expiration: &exp})
			if err != nil {
				t.Fatal(err)
			}
			body, err := madmin.EncryptData(suite.secretKey, data)
			if err != nil {
				t.Fatal(err)
			}
			code, resp, _ := e.do(ipReq{
				method: http.MethodPut, path: "/minio/admin/v3/add-service-account",
				body: body, accessKey: suite.accessKey, secretKey: suite.secretKey,
			})
			return code, ipCode(resp)
		}
		for _, d := range []time.Duration{-time.Hour, 5 * time.Minute, 375 * 24 * time.Hour} {
			if code, apiCode := add(d); code != http.StatusBadRequest {
				t.Errorf("expiry %s from now: %d %s, want 400", d, code, apiCode)
			}
		}
		if code, apiCode := add(time.Hour); code != http.StatusOK {
			t.Errorf("expiry 1h from now: %d %s, want 200", code, apiCode)
		}

		// An existing access key changed to an expiry out of range.
		key := "s1expirykey"
		if _, err := suite.adm.AddServiceAccount(ctx, madmin.AddServiceAccountReq{AccessKey: key, SecretKey: "s1expirykey-secret"}); err != nil {
			t.Fatal(err)
		}
		update := func(d time.Duration) (int, string) {
			exp := time.Now().Add(d)
			data, err := json.Marshal(madmin.UpdateServiceAccountReq{NewExpiration: &exp})
			if err != nil {
				t.Fatal(err)
			}
			body, err := madmin.EncryptData(suite.secretKey, data)
			if err != nil {
				t.Fatal(err)
			}
			code, resp, _ := e.do(ipReq{
				method: http.MethodPost, path: "/minio/admin/v3/update-service-account",
				rawQuery: "accessKey=" + key, body: body, accessKey: suite.accessKey, secretKey: suite.secretKey,
			})
			return code, ipCode(resp)
		}
		for _, d := range []time.Duration{-time.Hour, 375 * 24 * time.Hour} {
			if code, apiCode := update(d); code != http.StatusBadRequest {
				t.Errorf("update to %s from now: %d %s, want 400", d, code, apiCode)
			}
		}
		if code, apiCode := update(time.Hour); code != http.StatusNoContent {
			t.Errorf("update to 1h from now: %d %s, want 204", code, apiCode)
		}
	})
}
