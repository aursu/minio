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
	"bytes"
	"context"
	"crypto/sha256"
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

// TestReplicationSourceHeaders: the replication source headers need a
// replication right, and an archive entry's time is never a future one
// (fork note 190).
func TestReplicationSourceHeaders(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	const b = "srchdr"
	if err := suite.client.MakeBucket(ctx, b, minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("make bucket: %v", err)
	}
	if err := suite.client.EnableVersioning(ctx, b); err != nil {
		c.Fatalf("enable versioning: %v", err)
	}
	user := func(name, actions string) {
		policyJSON := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":[` + actions + `],"Resource":"arn:aws:s3:::` + b + `/*"}]}`
		if err := suite.adm.AddCannedPolicy(ctx, "srchdr-"+name, []byte(policyJSON)); err != nil {
			c.Fatalf("policy %s: %v", name, err)
		}
		if err := suite.adm.SetUser(ctx, name, name+"-secret-key", madmin.AccountEnabled); err != nil {
			c.Fatalf("user %s: %v", name, err)
		}
		if _, err := suite.adm.AttachPolicy(ctx, madmin.PolicyAssociationReq{Policies: []string{"srchdr-" + name}, User: name}); err != nil {
			c.Fatalf("attach %s: %v", name, err)
		}
	}
	user("writer", `"s3:PutObject","s3:GetObject","s3:DeleteObject"`)
	user("replicator", `"s3:PutObject","s3:GetObject","s3:ReplicateObject","s3:ReplicateDelete"`)
	user("wide", `"s3:*"`)
	send := func(who, method, path, rawQuery string, headers map[string]string, body []byte) (int, string) {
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
		sum := sha256.Sum256(body)
		req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(sum[:]))
		req = signer.SignV4(*req, who, who+"-secret-key", "", "us-east-1")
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
	modTime := func(object string) time.Time {
		oi, err := suite.client.StatObject(ctx, b, object, minio.StatObjectOptions{})
		if err != nil {
			c.Fatalf("stat %s: %v", object, err)
		}
		return oi.LastModified
	}
	const future = "2099-01-01T00:00:00Z"
	past := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)

	// ---- Headers, as a writer without a replication right.
	headers := map[string]string{
		"x-minio-source-mtime":                           future,
		"x-minio-source-etag":                            "d41d8cd98f00b204e9800998ecf8427e",
		"x-minio-source-deletemarker":                    "true",
		"X-Minio-Source-Replication-Tagging-Timestamp":   future,
		"X-Minio-Source-Replication-Retention-Timestamp": future,
		"X-Minio-Source-Replication-LegalHold-Timestamp": future,
	}
	for h, v := range headers {
		code, got := send("writer", "PUT", "/"+b+"/doc", "", map[string]string{h: v}, []byte("writer"))
		want("H1", "PUT as writer with "+h, code, http.StatusForbidden, got)
	}
	code, got := send("writer", "PUT", "/"+b+"/doc", "", nil, []byte("writer"))
	want("H0", "PUT as writer (control)", code, http.StatusOK, got)
	mtime := map[string]string{"x-minio-source-mtime": future}
	code, got = send("writer", "PUT", "/"+b+"/copy", "", map[string]string{"X-Amz-Copy-Source": "/" + b + "/doc", "x-minio-source-mtime": future}, nil)
	want("H2", "CopyObject as writer with x-minio-source-mtime", code, http.StatusForbidden, got)
	code, got = send("writer", "POST", "/"+b+"/mp.bin", "uploadId=x", mtime, []byte("<CompleteMultipartUpload></CompleteMultipartUpload>"))
	want("H3", "CompleteMultipartUpload as writer with x-minio-source-mtime", code, http.StatusForbidden, got)
	code, got = send("writer", "DELETE", "/"+b+"/doc", "", mtime, nil)
	want("H4", "DELETE as writer with x-minio-source-mtime", code, http.StatusForbidden, got)
	code, got = send("writer", "GET", "/"+b+"/doc", "", map[string]string{"x-minio-source-deletemarker": "true"}, nil)
	want("H5", "GET as writer with x-minio-source-deletemarker", code, http.StatusForbidden, got)

	// A replicating peer still sets the time (control).
	code, got = send("replicator", "PUT", "/"+b+"/peer", "", map[string]string{
		"X-Minio-Source-Replication-Request": "true", "x-minio-source-mtime": past.Format(time.RFC3339Nano),
	}, []byte("peer"))
	want("H6", "PUT as replicator with x-minio-source-mtime (control)", code, http.StatusOK, got)
	if code == http.StatusOK && !modTime("peer").Equal(past) {
		t.Errorf("H6 replicator's x-minio-source-mtime: stored %v, want %v", modTime("peer"), past)
	}

	// ---- A future time, as a caller with a replication right: the right
	// named (replicator) or held through "s3:*" (wide). Root is not exempt.
	// wrapped is a past time whose UnixNano, which a version stores, wraps
	// around to 2099-01-01.
	const wrapped = "1514-06-14T00:25:26.290448384Z"
	marker := func(h map[string]string) map[string]string {
		h["X-Minio-Source-Replication-Request"] = "true"
		return h
	}
	soon := func(d time.Duration) string { return time.Now().UTC().Add(d).Format(time.RFC3339Nano) }
	for _, who := range []string{"replicator", "wide"} {
		for _, v := range []string{future, wrapped, "9999-12-31T23:59:59Z", "0001-01-01T00:00:00Z", "1970-01-01T00:00:00Z", soon(20 * time.Minute), "tomorrow"} {
			code, got = send(who, "PUT", "/"+b+"/pin-"+who, "", marker(map[string]string{"x-minio-source-mtime": v}), []byte("pin"))
			want("F1", "PUT as "+who+" with x-minio-source-mtime "+v, code, http.StatusBadRequest, got)
		}
		for _, h := range replicationSourceTimeHeaders {
			code, got = send(who, "PUT", "/"+b+"/copy-"+who, "", marker(map[string]string{"X-Amz-Copy-Source": "/" + b + "/doc", h: future}), nil)
			want("F2", "CopyObject as "+who+" with "+h, code, http.StatusBadRequest, got)
		}
		code, got = send(who, "POST", "/"+b+"/mp-"+who, "uploadId=x", marker(map[string]string{"x-minio-source-mtime": future}), []byte("<CompleteMultipartUpload></CompleteMultipartUpload>"))
		// Without parts the upload is refused with 400 anyway: the message
		// tells which check refused it.
		if code != http.StatusBadRequest || !strings.Contains(got, "replication source time") {
			t.Errorf("F3 CompleteMultipartUpload as %s with x-minio-source-mtime: got %d, want 400 for the source time: %s", who, code, got)
		}
		code, got = send(who, "DELETE", "/"+b+"/doc", "", marker(map[string]string{"x-minio-source-mtime": future}), nil)
		want("F4", "DELETE as "+who+" with x-minio-source-mtime", code, http.StatusBadRequest, got)
		// A peer's clock may be ahead by less than the skew a request's
		// date is allowed (control), and a past time is stored as given.
		code, got = send(who, "PUT", "/"+b+"/skew-"+who, "", marker(map[string]string{"x-minio-source-mtime": soon(10 * time.Minute)}), []byte("skew"))
		want("F5", "PUT as "+who+" with x-minio-source-mtime 10 minutes ahead (control)", code, http.StatusOK, got)
		code, got = send(who, "PUT", "/"+b+"/past-"+who, "", marker(map[string]string{"x-minio-source-mtime": past.Format(time.RFC3339Nano)}), []byte("past"))
		want("F6", "PUT as "+who+" with a past x-minio-source-mtime (control)", code, http.StatusOK, got)
		if code == http.StatusOK && !modTime("past-"+who).Equal(past) {
			t.Errorf("F6 %s's x-minio-source-mtime: stored %v, want %v", who, modTime("past-"+who), past)
		}
	}
	// The second value of a header counts too.
	req, err := http.NewRequest(http.MethodPut, suite.endPoint+"/"+b+"/twice", bytes.NewReader([]byte("twice")))
	if err != nil {
		c.Fatalf("request: %v", err)
	}
	req.Header.Add("x-minio-source-mtime", past.Format(time.RFC3339Nano))
	req.Header.Add("x-minio-source-mtime", future)
	sum := sha256.Sum256([]byte("twice"))
	req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(sum[:]))
	req = signer.SignV4(*req, "wide", "wide-secret-key", "", "us-east-1")
	resp, err := suite.TestSuiteCommon.client.Do(req)
	if err != nil {
		c.Fatalf("do: %v", err)
	}
	resp.Body.Close()
	want("F7", "PUT as wide with two x-minio-source-mtime values", resp.StatusCode, http.StatusBadRequest, "")
	// The effect the rule prevents: a later write must be the latest.
	if _, err := suite.client.PutObject(ctx, b, "pin-wide", bytes.NewReader([]byte("owner")), 5, minio.PutObjectOptions{}); err != nil {
		c.Fatalf("put pin-wide: %v", err)
	}
	if o, err := suite.client.GetObject(ctx, b, "pin-wide", minio.GetObjectOptions{}); err != nil {
		t.Errorf("F8 get pin-wide: %v", err)
	} else {
		data, err := io.ReadAll(o)
		o.Close()
		if err != nil || string(data) != "owner" {
			t.Errorf("F8 pin-wide after a later write returns %q (%v), want the later write", data, err)
		}
	}

	// ---- Archive entries: a future time is the server's time, a past
	// one is kept.
	var tbuf bytes.Buffer
	tw := tar.NewWriter(&tbuf)
	for name, mt := range map[string]time.Time{
		"pin.txt":  time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
		"wrap.txt": time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC),
		// Seconds that overflow time.Time: After reports a past time,
		// UnixNano wraps around to 2099-01-01.
		"ovf.txt": time.Unix(9223371985585452387, 0),
		"old.txt": past,
	} {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 4, ModTime: mt, Typeflag: tar.TypeReg, Format: tar.FormatPAX})
		tw.Write([]byte("tar!"))
	}
	tw.Close()
	code, got = send("writer", "PUT", "/"+b+"/a.tar", "", map[string]string{"X-Amz-Meta-Snowball-Auto-Extract": "true", "X-Amz-Meta-Minio-Snowball-Prefix": "x"}, tbuf.Bytes())
	want("A0", "extract as writer", code, http.StatusOK, got)
	limit := time.Now().Add(time.Minute)
	for _, name := range []string{"x/pin.txt", "x/wrap.txt", "x/ovf.txt"} {
		if mt := modTime(name); mt.After(limit) || mt.Unix() <= 0 {
			t.Errorf("A1 extracted %s with a future entry time: stored %v", name, mt)
		}
	}
	if mt := modTime("x/old.txt"); !mt.Equal(past) {
		t.Errorf("A2 extracted x/old.txt (control): stored %v, want %v", mt, past)
	}
	// The effect the cap prevents: a later write must be the latest.
	if _, err := suite.client.PutObject(ctx, b, "x/pin.txt", bytes.NewReader([]byte("owner")), 5, minio.PutObjectOptions{}); err != nil {
		c.Fatalf("put x/pin.txt: %v", err)
	}
	o, err := suite.client.GetObject(ctx, b, "x/pin.txt", minio.GetObjectOptions{})
	if err != nil {
		c.Fatalf("get x/pin.txt: %v", err)
	}
	data, _ := io.ReadAll(o)
	o.Close()
	if string(data) != "owner" {
		t.Errorf("A3 x/pin.txt after a later write returns %q, want the later write", data)
	}
}

// TestIsPastTime: the times a request may give a version, at the edges
// where time.Time and the stored UnixNano stop agreeing.
func TestIsPastTime(t *testing.T) {
	limit := time.Date(2026, 12, 18, 12, 0, 0, 500, time.UTC)
	for _, tc := range []struct {
		name string
		t    time.Time
		want bool
	}{
		{"the limit", limit, true},
		{"1 ns before the limit", limit.Add(-1), true},
		{"1 ns after the limit", limit.Add(1), false},
		{"1 s after the limit", limit.Add(time.Second), false},
		{"another zone, before", limit.Add(-time.Hour).In(time.FixedZone("x", 5*3600)), true},
		{"2020", time.Date(2020, 1, 2, 3, 4, 5, 6, time.UTC), true},
		{"1 s after the epoch", time.Unix(1, 0), true},
		{"the epoch", time.Unix(0, 0), false},
		{"before the epoch", time.Unix(-1, 0), false},
		{"zero time", time.Time{}, false},
		{"2099", time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC), false},
		{"2300, past the UnixNano range", time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC), false},
		{"9999", time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC), false},
		{"1514, UnixNano wraps to 2099", time.Date(1514, 6, 14, 0, 25, 26, 290448384, time.UTC), false},
		{"seconds overflow time.Time, UnixNano wraps to 2099", time.Unix(9223371985585452387, 0), false},
		{"first overflowing second", time.Unix(1<<63-62135596800, 0), false},
		{"MaxInt64 seconds", time.Unix(1<<63-1, 0), false},
		{"MinInt64 seconds", time.Unix(-1<<63, 0), false},
	} {
		if got := isPastTime(tc.t, limit); got != tc.want {
			t.Errorf("%s: isPastTime = %v, want %v", tc.name, got, tc.want)
		}
		// What is accepted is stored as it is.
		if tc.want && !time.Unix(0, tc.t.UnixNano()).Equal(tc.t) {
			t.Errorf("%s: accepted, but stored as %v", tc.name, time.Unix(0, tc.t.UnixNano()).UTC())
		}
	}
	// The comparisons the rule does not rely on: both call these times past.
	for _, wraps := range []time.Time{time.Date(1514, 6, 14, 0, 25, 26, 290448384, time.UTC), time.Unix(9223371985585452387, 0)} {
		if wraps.After(limit) {
			t.Errorf("%v: After(limit) is true; the test's premise is gone", wraps)
		}
		if stored := time.Unix(0, wraps.UnixNano()); stored.Year() != 2099 {
			t.Errorf("stored as %v, want a time in 2099; the test's premise is gone", stored.UTC())
		}
	}
}
