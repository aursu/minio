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
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio/internal/auth"
	"github.com/minio/pkg/v3/policy"
)

func TestFanOutMetadata(t *testing.T) {
	cases := []struct {
		key    string
		stored string // "" when refused
	}{
		{"X-Amz-Meta-Color", "X-Amz-Meta-Color"},
		{"x-minio-meta-color", "x-minio-meta-color"},
		{"Content-Type", "content-type"},
		{"CACHE-CONTROL", "cache-control"},
		{"Content-Language", "content-language"},
		{"content-encoding", "content-encoding"},
		{"Content-Disposition", "content-disposition"},
		{"Expires", "expires"},
		{"X-Minio-Internal-archive-info", ""},
		{"X-MINIO-INTERNAL-ACTUAL-SIZE", ""},
		{"X-Minio-Replication-Status", ""},
		{"x-amz-object-lock-mode", ""},
		{"X-Amz-Server-Side-Encryption", ""},
		{"x-amz-storage-class", ""},
		{"x-amz-tagging", ""},
		{"Set-Cookie", ""},
		{"Access-Control-Allow-Origin", ""},
		{"X-Content-Type-Options", ""},
		{"X-Accel-Redirect", ""},
		{"ETag", ""},
		{"color", ""},
	}
	for _, c := range cases {
		stored, refused, ok := fanOutMetadata(map[string]string{c.key: "v"})
		switch {
		case c.stored == "" && ok:
			t.Errorf("%q: accepted as %v, want refused", c.key, stored)
		case c.stored == "" && refused != c.key:
			t.Errorf("%q: refused key reported as %q", c.key, refused)
		case c.stored != "" && !ok:
			t.Errorf("%q: refused, want stored as %q", c.key, c.stored)
		case c.stored != "" && (len(stored) != 1 || stored[c.stored] != "v"):
			t.Errorf("%q: stored %v, want %q", c.key, stored, c.stored)
		}
	}
	if _, refused, _ := fanOutMetadata(map[string]string{"Zzz": "v", "Set-Cookie": "v", "X-Amz-Meta-A": "v"}); refused != "Set-Cookie" {
		t.Errorf("refused key %q, want the first refused key in sorted order", refused)
	}
	if stored, _, ok := fanOutMetadata(nil); !ok || len(stored) != 0 {
		t.Errorf("nil metadata: %v %v", stored, ok)
	}
}

// fanOutTestPost sends a PostPolicy fan-out request signed by cred whose
// x-minio-fanout-list is list; the form's own key is prefix/upload.txt.
func fanOutTestPost(t *testing.T, router http.Handler, bucket, prefix string, cred auth.Credentials, list string) *httptest.ResponseRecorder {
	t.Helper()
	now := UTCNow()
	region := globalSite.Region()
	policyDoc := buildGenericPolicy(now, cred.AccessKey, region, bucket, prefix, false)
	req, err := newPostRequestV4Generic("", bucket, prefix, []byte("hello"),
		cred.AccessKey, cred.SecretKey, region, now, policyDoc,
		map[string]string{"x-minio-fanout-list": list}, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func fanOutTestList(t *testing.T, entries ...minio.PutObjectFanOutEntry) string {
	t.Helper()
	var list strings.Builder
	enc := json.NewEncoder(&list)
	for _, e := range entries {
		if err := enc.Encode(e); err != nil {
			t.Fatal(err)
		}
	}
	return list.String()
}

// fanOutTestUser makes a user allowed s3:PutObject and s3:PutObjectFanOut
// on bucket/prefix* only.
func fanOutTestUser(t *testing.T, bucket, prefix string) auth.Credentials {
	t.Helper()
	cred, err := auth.GetNewCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = globalIAMSys.CreateUser(t.Context(), cred.AccessKey, madmin.AddOrUpdateUserReq{
		SecretKey: cred.SecretKey, Status: madmin.AccountEnabled,
	}); err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:PutObject","s3:PutObjectFanOut"],"Resource":["arn:aws:s3:::%s/%s*"]}]}`,
		bucket, prefix)
	p, err := policy.ParseConfig(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	name := "fan-out-test-" + strings.ToLower(cred.AccessKey)
	if _, err = globalIAMSys.SetPolicy(t.Context(), name, *p); err != nil {
		t.Fatal(err)
	}
	if _, err = globalIAMSys.PolicyDBSet(t.Context(), cred.AccessKey, name, regUser, false); err != nil {
		t.Fatal(err)
	}
	return cred
}

// TestPostPolicyFanOut sends PostPolicy fan-out requests that entries must
// not be able to make: metadata the server keeps as its own state or sends
// back as response headers, keys the signer may not write, a list larger
// than a form value may be. Each is refused as a whole, before any entry is
// written. User metadata and entity headers are stored as a plain POST
// stores them.
func TestPostPolicyFanOut(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testPostPolicyFanOut})
}

func testPostPolicyFanOut(obj ObjectLayer, instanceType, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	refusedMetadata := []struct {
		name    string
		entries []minio.PutObjectFanOutEntry
	}{
		{"archive keys", []minio.PutObjectFanOutEntry{{
			Key: "refused/archive.zip",
			UserMetadata: map[string]string{
				"X-Minio-Internal-archive-type": "application/zip",
				"X-Minio-Internal-archive-info": "\x01junk",
			},
		}}},
		{"object lock", []minio.PutObjectFanOutEntry{{
			Key: "refused/locked",
			UserMetadata: map[string]string{
				"X-Amz-Object-Lock-Mode":              "COMPLIANCE",
				"X-Amz-Object-Lock-Retain-Until-Date": "2999-01-01T00:00:00Z",
			},
		}}},
		{"response headers", []minio.PutObjectFanOutEntry{{
			Key: "refused/headers",
			UserMetadata: map[string]string{
				"Set-Cookie":                  "session=attacker; Path=/",
				"Access-Control-Allow-Origin": "https://evil.example",
				"X-Content-Type-Options":      "",
			},
		}}},
		{"bare key", []minio.PutObjectFanOutEntry{{
			Key:          "refused/bare",
			UserMetadata: map[string]string{"color": "red"},
		}}},
		{"second entry refused", []minio.PutObjectFanOutEntry{
			{Key: "refused/first", UserMetadata: map[string]string{"X-Amz-Meta-Color": "red"}},
			{Key: "refused/second", UserMetadata: map[string]string{"x-minio-internal-compression": "klauspost/compress/s2"}},
		}},
	}
	for _, c := range refusedMetadata {
		rec := fanOutTestPost(t, router, bucket, "fanout", root, fanOutTestList(t, c.entries...))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "InvalidArgument") {
			t.Errorf("%s: %s: got %d %s, want 400 InvalidArgument", instanceType, c.name, rec.Code, rec.Body.String())
		}
		for _, e := range c.entries {
			if _, err := obj.GetObjectInfo(t.Context(), bucket, e.Key, ObjectOptions{}); err == nil {
				t.Errorf("%s: %s: object %q was written", instanceType, c.name, e.Key)
			}
		}
	}

	// A user allowed fan-out under "allowed/" only, with the form's own key
	// inside it: an entry outside refuses the request, and the entry inside
	// is not written either.
	limited := fanOutTestUser(t, bucket, "allowed/")
	outside := []minio.PutObjectFanOutEntry{{Key: "allowed/one"}, {Key: "admin/secret"}}
	rec := fanOutTestPost(t, router, bucket, "allowed/form", limited, fanOutTestList(t, outside...))
	if rec.Code != http.StatusForbidden {
		t.Errorf("%s: key outside the policy: got %d %s, want 403", instanceType, rec.Code, rec.Body.String())
	}
	for _, e := range outside {
		if _, err := obj.GetObjectInfo(t.Context(), bucket, e.Key, ObjectOptions{}); err == nil {
			t.Errorf("%s: key outside the policy: object %q was written", instanceType, e.Key)
		}
	}
	inside := []minio.PutObjectFanOutEntry{{Key: "allowed/one"}, {Key: "allowed/two"}}
	if rec = fanOutTestPost(t, router, bucket, "allowed/form", limited, fanOutTestList(t, inside...)); rec.Code != http.StatusOK {
		t.Errorf("%s: keys inside the policy: got %d %s, want 200", instanceType, rec.Code, rec.Body.String())
	}

	// A list larger than a form value may be is refused before the
	// signature is checked.
	big := `{"key":"big","metadata":{"X-Amz-Meta-Pad":"` + strings.Repeat("a", 21<<20) + `"}}`
	if rec = fanOutTestPost(t, router, bucket, "fanout", root, big); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "MalformedPOSTRequest") {
		t.Errorf("%s: list too large: got %d %.300s, want 400 MalformedPOSTRequest", instanceType, rec.Code, rec.Body.String())
	}

	accepted := minio.PutObjectFanOutEntry{
		Key: "accepted/one",
		UserMetadata: map[string]string{
			"X-Amz-Meta-Color":   "red",
			"X-Minio-Meta-Shape": "round",
			"Content-Type":       "text/plain",
			"Content-Language":   "en",
		},
	}
	if rec = fanOutTestPost(t, router, bucket, "fanout", root, fanOutTestList(t, accepted)); rec.Code != http.StatusOK {
		t.Fatalf("%s: accepted metadata: got %d %s, want 200", instanceType, rec.Code, rec.Body.String())
	}
	oi, err := obj.GetObjectInfo(t.Context(), bucket, accepted.Key, ObjectOptions{})
	if err != nil {
		t.Fatalf("%s: accepted metadata: object not written: %v", instanceType, err)
	}
	if oi.ContentType != "text/plain" {
		t.Errorf("%s: ContentType = %q, want text/plain", instanceType, oi.ContentType)
	}
	for k, v := range map[string]string{"X-Amz-Meta-Color": "red", "X-Minio-Meta-Shape": "round", "content-language": "en"} {
		if oi.UserDefined[k] != v {
			t.Errorf("%s: UserDefined[%q] = %q, want %q", instanceType, k, oi.UserDefined[k], v)
		}
	}
	get, err := newTestSignedRequestV4(http.MethodGet, getGetObjectURL("", bucket, accepted.Key), 0, nil, root.AccessKey, root.SecretKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, get)
	if got := getRec.Header().Get("Content-Type"); got != "text/plain" {
		t.Errorf("%s: GET Content-Type = %q, want text/plain", instanceType, got)
	}
	// setObjectHeaders writes user metadata under its lower-case name.
	if got := getRec.Header()["x-amz-meta-color"]; len(got) != 1 || got[0] != "red" {
		t.Errorf("%s: GET x-amz-meta-color = %q, want red", instanceType, got)
	}
}
