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
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	minio "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/signer"
)

// TestS3PermissionChecks: GOVERNANCE retention, the replication request
// marker, lookups before the permission check, listing inside an archive,
// retention on extracted entries, bucket tagging (fork note 134).
func TestS3PermissionChecks(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	const b, lb = "s3perm", "s3permlock"
	if err := suite.client.MakeBucket(ctx, b, minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("make bucket: %v", err)
	}
	if err := suite.client.MakeBucket(ctx, lb, minio.MakeBucketOptions{ObjectLocking: true}); err != nil {
		c.Fatalf("make lock bucket: %v", err)
	}
	put := func(bucket, object string, data []byte, opts minio.PutObjectOptions) minio.UploadInfo {
		info, err := suite.client.PutObject(ctx, bucket, object, bytes.NewReader(data), int64(len(data)), opts)
		if err != nil {
			c.Fatalf("put %s: %v", object, err)
		}
		return info
	}
	user := func(name, policyJSON string) {
		if policyJSON != "" {
			if err := suite.adm.AddCannedPolicy(ctx, "s3perm-"+name, []byte(policyJSON)); err != nil {
				c.Fatalf("policy %s: %v", name, err)
			}
		}
		if err := suite.adm.SetUser(ctx, name, name+"-secret-key", madmin.AccountEnabled); err != nil {
			c.Fatalf("user %s: %v", name, err)
		}
		if policyJSON != "" {
			if _, err := suite.adm.AttachPolicy(ctx, madmin.PolicyAssociationReq{Policies: []string{"s3perm-" + name}, User: name}); err != nil {
				c.Fatalf("attach %s: %v", name, err)
			}
		}
	}
	// send signs as user (empty: anonymous); withMD5 adds Content-MD5.
	send := func(user, method, path, rawQuery string, headers map[string]string, body []byte, withMD5 bool) (int, string) {
		target := suite.endPoint + path
		if rawQuery != "" {
			target += "?" + rawQuery
		}
		req, err := http.NewRequest(method, target, bytes.NewReader(body))
		if err != nil {
			c.Fatalf("request %s: %v", target, err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if withMD5 {
			sum := md5.Sum(body)
			req.Header.Set("Content-Md5", base64.StdEncoding.EncodeToString(sum[:]))
		}
		if user != "" {
			secret := user + "-secret-key"
			if user == suite.accessKey {
				secret = suite.secretKey
			}
			sum := sha256.Sum256(body)
			req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(sum[:]))
			req = signer.SignV4(*req, user, secret, "", "us-east-1")
		}
		resp, err := suite.TestSuiteCommon.client.Do(req)
		if err != nil {
			c.Fatalf("do %s: %v", target, err)
		}
		defer resp.Body.Close()
		got, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(got)
	}
	want := func(id, what string, code, wantCode int, body string) {
		if code != wantCode {
			t.Errorf("%s %s: got %d, want %d: %s", id, what, code, wantCode, body)
		}
	}

	// ---- GOVERNANCE retention.
	until := func(d time.Duration) string { return time.Now().UTC().Add(d).Format(time.RFC3339) }
	retXML := func(mode, date string) []byte {
		if mode == "" {
			return []byte(`<Retention xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></Retention>`)
		}
		return []byte(`<Retention xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Mode>` + mode + `</Mode><RetainUntilDate>` + date + `</RetainUntilDate></Retention>`)
	}
	gov := minio.Governance
	for _, o := range []string{"gov/a.txt", "gov/b.txt", "gov/c.txt", "gov/d.txt"} {
		retainUntil := time.Now().UTC().Add(24 * time.Hour)
		put(lb, o, []byte("protected"), minio.PutObjectOptions{Mode: gov, RetainUntilDate: retainUntil})
	}
	user("rita", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:PutObjectRetention","s3:GetObject","s3:GetObjectRetention"],"Resource":"arn:aws:s3:::`+lb+`/*"}]}`)
	user("byp", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"s3:BypassGovernanceRetention","Resource":"arn:aws:s3:::`+lb+`/*"}]}`)
	user("both", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:PutObjectRetention","s3:BypassGovernanceRetention"],"Resource":"arn:aws:s3:::`+lb+`/*"}]}`)
	bypass := map[string]string{"X-Amz-Bypass-Governance-Retention": "true"}
	ret := func(id, what, who, object string, headers map[string]string, body []byte, wantCode int) {
		code, got := send(who, "PUT", "/"+lb+"/"+object, "retention=", headers, body, true)
		want(id, what, code, wantCode, got)
	}
	ret("E1", "rita shortens, no bypass header (control)", "rita", "gov/a.txt", nil, retXML("GOVERNANCE", until(time.Hour)), http.StatusBadRequest)
	ret("E3", "rita shortens with the bypass header", "rita", "gov/a.txt", bypass, retXML("GOVERNANCE", until(time.Hour)), http.StatusForbidden)
	ret("E4", "rita removes the retention with the bypass header", "rita", "gov/a.txt", bypass, retXML("", ""), http.StatusForbidden)
	ret("E4b", "rita extends (control)", "rita", "gov/a.txt", nil, retXML("GOVERNANCE", until(48*time.Hour)), http.StatusOK)
	ret("E6", "byp shortens with the bypass header", "byp", "gov/b.txt", bypass, retXML("GOVERNANCE", until(time.Hour)), http.StatusForbidden)
	ret("E9", "both shortens with the bypass header (control)", "both", "gov/c.txt", bypass, retXML("GOVERNANCE", until(time.Hour)), http.StatusOK)
	put(lb, "gov/none.txt", []byte("free"), minio.PutObjectOptions{})
	ret("E7", "byp sets GOVERNANCE on an object without retention", "byp", "gov/none.txt", bypass, retXML("GOVERNANCE", until(time.Hour)), http.StatusForbidden)
	if mode, date, err := suite.client.GetObjectRetention(ctx, lb, "gov/a.txt", ""); err != nil || mode == nil || *mode != gov || date == nil || date.Before(time.Now().Add(23*time.Hour)) {
		t.Errorf("E3-E4: retention of gov/a.txt is %v %v (%v), want GOVERNANCE for 24 h or more", mode, date, err)
	}

	// ---- The replication request marker.
	user("writer", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:PutObject","s3:GetObject","s3:DeleteObject"],"Resource":"arn:aws:s3:::`+b+`/w/*"}]}`)
	marker := map[string]string{"X-Minio-Source-Replication-Request": "true"}
	code, got := send("writer", "PUT", "/"+b+"/w/normal.txt", "", nil, []byte("x"), false)
	want("W0", "PUT as writer (control)", code, http.StatusOK, got)
	code, got = send("writer", "PUT", "/"+b+"/w/hidden.txt", "", marker, []byte("x"), false)
	want("W1", "PUT as writer with the replication marker", code, http.StatusForbidden, got)
	code, got = send("writer", "DELETE", "/"+b+"/w/normal.txt", "", marker, nil, false)
	want("W5", "DELETE as writer with the replication marker", code, http.StatusForbidden, got)
	code, got = send("writer", "POST", "/"+b+"/w/mp.bin", "uploads=", map[string]string{"X-Amz-Replication-Status": "REPLICA"}, nil, false)
	want("W3", "CreateMultipartUpload as writer with status REPLICA", code, http.StatusForbidden, got)
	code, got = send(suite.accessKey, "PUT", "/"+b+"/w/root.txt", "", marker, []byte("x"), false)
	want("W6", "PUT as root with the replication marker (control)", code, http.StatusOK, got)
	// The replica status is the server's: not from the query, a copy's
	// header or an archive entry.
	replica := func(object string) bool {
		oi, err := newObjectLayerFn().GetObjectInfo(ctx, b, object, ObjectOptions{})
		return err == nil && (oi.UserDefined["X-Amz-Replication-Status"] == "REPLICA" || oi.ReplicationStatus == "REPLICA")
	}
	code, _ = send("writer", "PUT", "/"+b+"/w/q.txt", "X-Amz-Replication-Status=REPLICA", nil, []byte("x"), false)
	if code/100 == 2 && replica("w/q.txt") {
		t.Errorf("W7 PUT ?X-Amz-Replication-Status=REPLICA as writer: stored as a replica")
	}
	code, got = send("writer", "PUT", "/"+b+"/w/copy.txt", "", map[string]string{"X-Amz-Copy-Source": "/" + b + "/w/normal.txt", "X-Amz-Replication-Status": "REPLICA"}, nil, false)
	want("W8", "CopyObject as writer with status REPLICA", code, http.StatusForbidden, got)
	var rbuf bytes.Buffer
	rtw := tar.NewWriter(&rbuf)
	rtw.WriteHeader(&tar.Header{
		Name: "r.txt", Mode: 0o644, Size: 4, ModTime: time.Now(), Typeflag: tar.TypeReg, Format: tar.FormatPAX,
		PAXRecords: map[string]string{"minio.metadata.X-Amz-Replication-Status": "REPLICA"},
	})
	rtw.Write([]byte("data"))
	rtw.Close()
	code, _ = send("writer", "PUT", "/"+b+"/w/r.tar", "", map[string]string{"X-Amz-Meta-Snowball-Auto-Extract": "true", "X-Amz-Meta-Minio-Snowball-Prefix": "w"}, rbuf.Bytes(), false)
	if code/100 == 2 && replica("w/r.txt") {
		t.Errorf("W10 extract with a PAX record X-Amz-Replication-Status=REPLICA: stored as a replica")
	}

	// ---- Lookups before the permission check tell nothing about keys.
	put(b, "priv/x.txt", []byte("private"), minio.PutObjectOptions{UserTags: map[string]string{"k": "v"}})
	user("nobody", "")
	user("lister", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"s3:ListBucket","Resource":"arn:aws:s3:::`+b+`"}]}`)
	for _, who := range []string{"", "nobody"} {
		for _, object := range []string{"priv/x.txt", "priv/absent.txt"} {
			code, got = send(who, "DELETE", "/"+b+"/"+object, "tagging=", nil, nil, false)
			want("C1", "DELETE ?tagging as "+who+" on "+object, code, http.StatusForbidden, got)
			code, got = send(who, "GET", "/"+b+"/"+object, "tagging=", nil, nil, false)
			want("C2", "GET ?tagging as "+who+" on "+object, code, http.StatusForbidden, got)
		}
	}
	code, got = send("lister", "GET", "/"+b+"/priv/absent.txt", "tagging=", nil, nil, false)
	want("C4", "GET ?tagging on a missing key as a user who may list (control)", code, http.StatusNotFound, got)
	if tags, err := suite.client.GetObjectTagging(ctx, b, "priv/x.txt", minio.GetObjectTaggingOptions{}); err != nil || tags.String() != "k=v" {
		t.Errorf("C1: tags of priv/x.txt are %v (%v), want k=v", tags, err)
	}
	code, got = send("nobody", "PUT", "/absent-bucket", "tagging=", nil, []byte(`<Tagging><TagSet></TagSet></Tagging>`), true)
	want("C5", "PutBucketTagging as nobody on a missing bucket", code, http.StatusForbidden, got)
	code, got = send("nobody", "PUT", "/no-such-bucket/x.txt", "retention=", nil, retXML("GOVERNANCE", until(time.Hour)), true)
	want("C6", "PutObjectRetention as nobody on a missing bucket", code, http.StatusForbidden, got)
	code, got = send("nobody", "PUT", "/"+lb+"/no-such-key.txt", "retention=", nil, retXML("GOVERNANCE", until(time.Hour)), true)
	want("C7", "PutObjectRetention as nobody on a missing key", code, http.StatusForbidden, got)

	// ---- Listing inside an archive.
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	zf, _ := zw.Create("board/salaries.csv")
	zf.Write([]byte("secret"))
	zw.Close()
	put(b, "zips/a.zip", zbuf.Bytes(), minio.PutObjectOptions{})
	user("zipreader", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"s3:ListBucket","Resource":"arn:aws:s3:::`+b+`"},{"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::`+b+`/zips/*"}]}`)
	extract := map[string]string{"X-Minio-Extract": "true"}
	code, got = send("lister", "GET", "/"+b, "list-type=2&prefix=zips%2Fa.zip%2F", extract, nil, false)
	if code != http.StatusForbidden || strings.Contains(got, "salaries") {
		t.Errorf("G3 list inside the archive with s3:ListBucket only: got %d: %s", code, got)
	}
	code, got = send("zipreader", "GET", "/"+b, "list-type=2&prefix=zips%2Fa.zip%2F", extract, nil, false)
	if code != http.StatusOK || !strings.Contains(got, "salaries") {
		t.Errorf("G3b list inside the archive with s3:GetObject on it (control): got %d: %s", code, got)
	}

	// ---- Retention of extracted entries is checked under their own keys.
	user("tara", `{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":"s3:PutObject","Resource":"arn:aws:s3:::`+lb+`/*"},
 {"Effect":"Allow","Action":"s3:PutObjectRetention","Resource":"arn:aws:s3:::`+lb+`/in/*"}]}`)
	var tbuf bytes.Buffer
	tw := tar.NewWriter(&tbuf)
	tw.WriteHeader(&tar.Header{Name: "locked.txt", Mode: 0o644, Size: 4, ModTime: time.Now(), Typeflag: tar.TypeReg})
	tw.Write([]byte("data"))
	tw.Close()
	code, _ = send("tara", "PUT", "/"+lb+"/in/x.tar", "", map[string]string{
		"X-Amz-Meta-Snowball-Auto-Extract": "true", "X-Amz-Meta-Minio-Snowball-Prefix": "out",
		"X-Amz-Object-Lock-Mode": "COMPLIANCE", "X-Amz-Object-Lock-Retain-Until-Date": until(48 * time.Hour),
	}, tbuf.Bytes(), true)
	if code/100 == 2 {
		if mode, _, err := suite.client.GetObjectRetention(ctx, lb, "out/locked.txt", ""); err == nil && mode != nil {
			t.Errorf("G4b extract with lock headers, retention right on the archive key only: out/locked.txt stored with %s", *mode)
		}
	}
}
