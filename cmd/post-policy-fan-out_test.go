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
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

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
		{"x-amz-meta-", ""},
		{"X-Amz-Meta-", ""},
		{"x-minio-meta-", ""},
		{"x-amz-meta-bad space", ""},
		{"X-Amz-Meta-Bad\nName", ""},
		{"Content-Type ", ""},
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
	if stored, _, ok := fanOutMetadata(nil); !ok || stored != nil {
		t.Errorf("nil metadata: %v %v, want nil and accepted", stored, ok)
	}
	if stored, _, ok := fanOutMetadata(map[string]string{}); !ok || stored != nil {
		t.Errorf("empty metadata: %v %v, want nil and accepted", stored, ok)
	}
	// Keys that differ only in case: a plain request cannot send both, and
	// GET would return either value. The second in sorted order is named.
	for _, twins := range []map[string]string{
		{"X-Amz-Meta-Role": "admin", "x-amz-meta-role": "guest"},
		{"Content-Type": "text/plain", "content-type": "text/html"},
		{"X-Minio-Meta-A": "1", "x-minio-meta-a": "2"},
	} {
		keys := slices.Sorted(maps.Keys(twins))
		if stored, refused, ok := fanOutMetadata(twins); ok || refused != keys[1] {
			t.Errorf("%v: stored %v, refused %q, want %q refused", twins, stored, refused, keys[1])
		}
	}
}

func TestParseFanOutList(t *testing.T) {
	list := func(n int) string {
		return strings.Repeat(`{"key":"k"}`+"\n", n)
	}
	entries, apiErr := parseFanOutList(list(maxFanOutEntries))
	if apiErr.Code != "" || len(entries) != maxFanOutEntries {
		t.Fatalf("%d entries: got %d, %v", maxFanOutEntries, len(entries), apiErr)
	}
	if entries[0].UserMetadata != nil {
		t.Errorf("entry without metadata: %v, want nil", entries[0].UserMetadata)
	}
	for _, c := range []struct {
		name, list, code, desc string
	}{
		{"one entry too many", list(maxFanOutEntries + 1), "MalformedPOSTRequest", fmt.Sprintf("more than %d fan-out entries", maxFanOutEntries)},
		{"not JSON", `{"key":`, "MalformedPOSTRequest", "unexpected EOF"},
		{"an array", `[{"key":"k"}]`, "MalformedPOSTRequest", "cannot unmarshal array"},
		{"internal metadata", `{"key":"k"}` + "\n" + `{"key":"k2","metadata":{"X-Minio-Internal-Compression":"x"}}`, "InvalidArgument", `"X-Minio-Internal-Compression"`},
		// json.Decoder.More reports no more values at '}' and ']': a
		// list made of one, or with one between entries, must not end
		// the list without an error.
		{"closing brace", `}`, "MalformedPOSTRequest", "invalid character '}'"},
		{"closing bracket", `]`, "MalformedPOSTRequest", "invalid character ']'"},
		{"brace between entries", `{"key":"k"}` + "\n}\n" + `{"key":"k2"}`, "MalformedPOSTRequest", "invalid character '}'"},
		{"bracket between entries", `{"key":"k"}` + "\n]\n" + `{"key":"k2"}`, "MalformedPOSTRequest", "invalid character ']'"},
		{"no entries", "", "MalformedPOSTRequest", "no fan-out entries"},
		// A key ending in "/" has only the null version (fork note 229).
		{"key ending in /", `{"key":"k"}` + "\n" + `{"key":"locked-dir/"}`, "XMinioInvalidObjectName", `fan-out key "locked-dir/"`},
		{"key /", `{"key":"/"}`, "XMinioInvalidObjectName", `fan-out key "/"`},
	} {
		entries, apiErr := parseFanOutList(c.list)
		if apiErr.Code != c.code || !strings.Contains(apiErr.Description, c.desc) || entries != nil {
			t.Errorf("%s: got %d entries, %s %q; want %s containing %q", c.name, len(entries), apiErr.Code, apiErr.Description, c.code, c.desc)
		}
	}
}

// fanOutPolicyDoc turns a policy built by buildGenericPolicy for prefix into
// one that allows a fan-out list to any key: a form carries a list only if
// its signed policy names it, and every entry's key must meet the policy's
// $key condition (fork note 134). The form's x-amz-meta-uuid and
// Content-Encoding may be anything: an entry's own metadata must meet the
// conditions on them too (fork note 184).
func fanOutPolicyDoc(policyDoc []byte, prefix string) []byte {
	policyDoc = bytes.Replace(policyDoc, []byte(fmt.Sprintf(`["eq", "$key", "%s/upload.txt"]`, prefix)), []byte(`["starts-with", "$key", ""]`), 1)
	policyDoc = fanOutAnyFormMetadata(policyDoc)
	return bytes.Replace(policyDoc, []byte(`"conditions":[`), []byte(`"conditions":[["starts-with", "$x-minio-fanout-list", ""], `), 1)
}

// fanOutAnyFormMetadata relaxes buildGenericPolicy's conditions on the
// metadata newPostRequestV4Generic always sends, so that entries without
// that metadata meet them.
func fanOutAnyFormMetadata(policyDoc []byte) []byte {
	policyDoc = bytes.Replace(policyDoc, []byte(`["eq", "$x-amz-meta-uuid", "1234"]`), []byte(`["starts-with", "$x-amz-meta-uuid", ""]`), 1)
	return bytes.Replace(policyDoc, []byte(`["eq", "$content-encoding", "gzip"]`), []byte(`["starts-with", "$content-encoding", ""]`), 1)
}

// fanOutTestPost sends a PostPolicy fan-out request signed by cred whose
// x-minio-fanout-list is list; the form's own key is prefix/upload.txt.
func fanOutTestPost(t *testing.T, router http.Handler, bucket, prefix string, cred auth.Credentials, list string) *httptest.ResponseRecorder {
	t.Helper()
	now := UTCNow()
	region := globalSite.Region()
	policyDoc := fanOutPolicyDoc(buildGenericPolicy(now, cred.AccessKey, region, bucket, prefix, false), prefix)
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

// fanOutTestUser makes a user allowed actions (a JSON list, such as
// `"s3:PutObject","s3:PutObjectFanOut"`) on bucket/prefix* only.
func fanOutTestUser(t *testing.T, bucket, prefix, actions string) auth.Credentials {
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
	config := fmt.Sprintf(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":[%s],"Resource":["arn:aws:s3:::%s/%s*"]}]}`,
		actions, bucket, prefix)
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
		{"case twins", []minio.PutObjectFanOutEntry{{
			Key:          "refused/twins",
			UserMetadata: map[string]string{"X-Amz-Meta-Role": "admin", "x-amz-meta-role": "guest"},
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
	limited := fanOutTestUser(t, bucket, "allowed/", `"s3:PutObject","s3:PutObjectFanOut"`)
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

	// A user allowed fan-out but not s3:PutObject: a list with no entry is
	// refused, not taken for a plain upload of the form's own key; a blank
	// list is a plain upload and needs s3:PutObject; an entry is a PUT of
	// its key and needs s3:PutObject too (fork note 184).
	fanOutOnly := fanOutTestUser(t, bucket, "fanoutonly/", `"s3:PutObjectFanOut"`)
	for _, c := range []struct {
		name, form, list, want string
		code                   int
	}{
		{"list without entries", "fanoutonly/brace", "}", "MalformedPOSTRequest", http.StatusBadRequest},
		{"blank list", "fanoutonly/blank", "\n", "AccessDenied", http.StatusForbidden},
	} {
		rec = fanOutTestPost(t, router, bucket, c.form, fanOutOnly, c.list)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s: fan-out only, %s: got %d %s, want %d %s", instanceType, c.name, rec.Code, rec.Body.String(), c.code, c.want)
		}
		formKey := c.form + "/upload.txt"
		if _, err := obj.GetObjectInfo(t.Context(), bucket, formKey, ObjectOptions{}); err == nil {
			t.Errorf("%s: fan-out only, %s: the form's key %q was written", instanceType, c.name, formKey)
		}
	}
	if rec = fanOutTestPost(t, router, bucket, "fanoutonly/form", fanOutOnly, fanOutTestList(t, minio.PutObjectFanOutEntry{Key: "fanoutonly/one"})); rec.Code != http.StatusForbidden {
		t.Errorf("%s: fan-out only, one entry: got %d %s, want 403", instanceType, rec.Code, rec.Body.String())
	}
	if _, err := obj.GetObjectInfo(t.Context(), bucket, "fanoutonly/one", ObjectOptions{}); err == nil {
		t.Errorf("%s: fan-out only, one entry: the entry was written", instanceType)
	}

	// The entries are decoded only after the signature and the signer's
	// fan-out permission for the form's key are checked: a list that cannot
	// be decoded gets the answer to the signature or the permission, not
	// to the list.
	wrongSecret := root
	wrongSecret.SecretKey = "not-the-secret-key"
	if rec = fanOutTestPost(t, router, bucket, "fanout", wrongSecret, `{"key":`); rec.Code != http.StatusForbidden ||
		!strings.Contains(rec.Body.String(), "SignatureDoesNotMatch") {
		t.Errorf("%s: bad signature, bad list: got %d %s, want 403 SignatureDoesNotMatch", instanceType, rec.Code, rec.Body.String())
	}
	if rec = fanOutTestPost(t, router, bucket, "outside/form", limited, `{"key":`); rec.Code != http.StatusForbidden ||
		!strings.Contains(rec.Body.String(), "AccessDenied") {
		t.Errorf("%s: form key outside the policy, bad list: got %d %s, want 403 AccessDenied", instanceType, rec.Code, rec.Body.String())
	}
	many := strings.Repeat(`{"key":"many/k"}`+"\n", maxFanOutEntries+1)
	if rec = fanOutTestPost(t, router, bucket, "fanout", root, many); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "fan-out entries") {
		t.Errorf("%s: too many entries: got %d %.300s, want 400 MalformedPOSTRequest", instanceType, rec.Code, rec.Body.String())
	}
	if _, err := obj.GetObjectInfo(t.Context(), bucket, "many/k", ObjectOptions{}); err == nil {
		t.Errorf("%s: too many entries: an entry was written", instanceType)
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
	// The policy names each key the entry stores (fork note 216).
	if rec = fanOutTestPostForm(t, router, bucket, "fanout", root, map[string]string{"x-minio-fanout-list": fanOutTestList(t, accepted)},
		`["starts-with", "$x-amz-meta-color", ""]`, `["starts-with", "$x-minio-meta-shape", ""]`,
		`["starts-with", "$content-type", ""]`, `["starts-with", "$content-language", ""]`); rec.Code != http.StatusOK {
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

// TestPostPolicyFanOutSignedList: a POST form carries a fan-out list only
// if its signed policy names it, each entry's key must meet the policy's
// $key conditions, and every condition of the policy is checked, also on
// fields outside x-amz-* (fork note 134).
func TestPostPolicyFanOutSignedList(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testPostPolicyFanOutSignedList})
}

func testPostPolicyFanOutSignedList(obj ObjectLayer, instanceType, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	const prefix = "up/u1"
	// The policy is built with the time the form is signed with: its
	// $x-amz-date condition must hold the form's date.
	policy := func(now time.Time, extra ...string) []byte {
		doc := fanOutAnyFormMetadata(buildGenericPolicy(now, root.AccessKey, globalSite.Region(), bucket, prefix, false))
		for i := 0; i+1 < len(extra); i += 2 {
			doc = bytes.Replace(doc, []byte(extra[i]), []byte(extra[i+1]), 1)
		}
		return doc
	}
	post := func(extra []string, form map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		now := UTCNow()
		region := globalSite.Region()
		req, err := newPostRequestV4Generic("", bucket, prefix, []byte("hello"),
			root.AccessKey, root.SecretKey, region, now, policy(now, extra...), form, false, false, false)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	keyEq := fmt.Sprintf(`["eq", "$key", "%s/upload.txt"]`, prefix)
	keyPrefix := `["starts-with", "$key", "up/u1/"]`
	withList := `"conditions":[["starts-with", "$x-minio-fanout-list", ""], `
	written := func(key string) bool {
		_, err := obj.GetObjectInfo(t.Context(), bucket, key, ObjectOptions{})
		return err == nil
	}
	for _, c := range []struct {
		name    string
		extra   []string
		entries []string
		want    int
	}{
		{"list not named in the policy", nil, []string{"up/u2/victim.jpg"}, http.StatusForbidden},
		{"list named, entry outside the pinned key", []string{`"conditions":[`, withList}, []string{"up/u2/victim.jpg"}, http.StatusForbidden},
		{"list named, key prefix, entry outside it", []string{`"conditions":[`, withList, keyEq, keyPrefix}, []string{"other/planted.html"}, http.StatusForbidden},
		{"list named, key prefix, entries inside it", []string{`"conditions":[`, withList, keyEq, keyPrefix}, []string{"up/u1/a.txt", "up/u1/b.txt"}, http.StatusOK},
	} {
		entries := make([]minio.PutObjectFanOutEntry, 0, len(c.entries))
		for _, k := range c.entries {
			entries = append(entries, minio.PutObjectFanOutEntry{Key: k})
		}
		rec := post(c.extra, map[string]string{"x-minio-fanout-list": fanOutTestList(t, entries...)})
		if rec.Code != c.want {
			t.Errorf("%s: %s: got %d, want %d: %s", instanceType, c.name, rec.Code, c.want, rec.Body.String())
		}
		for _, k := range c.entries {
			if written(k) != (c.want == http.StatusOK) {
				t.Errorf("%s: %s: %s written: %v", instanceType, c.name, k, written(k))
			}
		}
	}

	// Conditions on fields the old checker skipped.
	for _, c := range []struct {
		name, cond, field, value string
	}{
		{"x-minio-meta-*", `["eq", "$x-minio-meta-level", "low"]`, "x-minio-meta-level", "high"},
		{"content-language", `["eq", "$content-language", "en"]`, "content-language", "fr"},
	} {
		rec := post([]string{`"conditions":[`, `"conditions":[` + c.cond + ", "}, map[string]string{c.field: c.value})
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: %s %s=%s against %s: got %d, want 403", instanceType, c.name, c.field, c.value, c.cond, rec.Code)
		}
	}
}
