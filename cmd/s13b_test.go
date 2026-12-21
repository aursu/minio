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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio/internal/auth"
	xhttp "github.com/minio/minio/internal/http"
)

// TestPostPolicyObjectLockFields: a POST form naming an object-lock field
// is refused with 400 and writes nothing (fork note 201).
func TestPostPolicyObjectLockFields(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testPostPolicyObjectLockFields,
		makeBucketOptions: MakeBucketOptions{LockEnabled: true, VersioningEnabled: true},
	})
}

func testPostPolicyObjectLockFields(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	until := UTCNow().Add(24 * time.Hour).Format(time.RFC3339)
	written := func(prefix string) bool {
		_, err := obj.GetObjectInfo(t.Context(), bucket, prefix+"/upload.txt", ObjectOptions{})
		return err == nil
	}
	for i, field := range []map[string]string{
		{"x-amz-object-lock-mode": "COMPLIANCE", "x-amz-object-lock-retain-until-date": until},
		{"x-amz-object-lock-legal-hold": "ON"},
		{"X-Amz-Object-Lock-Mode": "GOVERNANCE"},
	} {
		var conds []string
		for k, v := range field {
			conds = append(conds, `{"`+strings.ToLower(k)+`": "`+v+`"}`)
		}
		prefix := "lockform" + string(rune('a'+i))
		rec := fanOutTestPostForm(t, router, bucket, prefix, cred, field, conds...)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "InvalidRequest") {
			t.Errorf("%s: form %v: HTTP %d %s, want 400 InvalidRequest", instance, field, rec.Code, rec.Body.String())
		}
		if written(prefix) {
			t.Errorf("%s: form %v: the object was written", instance, field)
		}
	}
	// Control: the same form without them.
	if rec := fanOutTestPostForm(t, router, bucket, "lockform-control", cred, nil); rec.Code != http.StatusNoContent || !written("lockform-control") {
		t.Errorf("%s: control form: HTTP %d %s", instance, rec.Code, rec.Body.String())
	}
}

// TestPostPolicySignatureVersionCondition: s3:signatureversion of a POST is
// the version its form was signed with (fork note 202).
func TestPostPolicySignatureVersionCondition(t *testing.T) {
	for _, c := range []struct {
		name string
		form http.Header
		want string
	}{
		{"V2 form", http.Header{xhttp.AmzSignatureV2: {"sig"}, xhttp.AmzAccessKeyID: {"ak"}}, signV2Algorithm},
		{"V4 form", http.Header{xhttp.AmzAlgorithm: {signV4Algorithm}, xhttp.AmzSignature: {"sig"}}, signV4Algorithm},
	} {
		r := httptest.NewRequest(http.MethodPost, "/bucket", nil)
		r.Header.Set("Content-Type", "multipart/form-data; boundary=x")
		r = r.WithContext(context.WithValue(r.Context(), postFormFieldsKey{}, c.form))
		if getRequestAuthType(r) != authTypePostPolicy {
			t.Fatalf("%s: not a POST policy request", c.name)
		}
		got := getConditionValues(r, "", auth.Credentials{})["signatureversion"]
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%s: s3:signatureversion %v, want %s", c.name, got, c.want)
		}
	}
}

// setSignatureV2 sets the api signature_v2 setting and returns a function
// that restores it.
func setSignatureV2(on bool) func() {
	globalAPIConfig.mu.Lock()
	prev := globalAPIConfig.signatureV2
	globalAPIConfig.signatureV2 = on
	globalAPIConfig.mu.Unlock()
	return func() {
		globalAPIConfig.mu.Lock()
		globalAPIConfig.signatureV2 = prev
		globalAPIConfig.mu.Unlock()
	}
}

// TestSignatureV2Switch: with api signature_v2 off, requests signed with
// Signature V2 in the header, presigned or in a POST form are refused with
// 400 InvalidRequest; Signature V4 is not affected (fork note 203).
func TestSignatureV2Switch(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testSignatureV2Switch})
}

func testSignatureV2Switch(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	put := func(name string, sign func(*http.Request) (*http.Request, error)) *httptest.ResponseRecorder {
		t.Helper()
		body := strings.NewReader("v2")
		req, err := newTestRequest(http.MethodPut, getPutObjectURL("", bucket, name), int64(body.Len()), body)
		if err != nil {
			t.Fatal(err)
		}
		if req, err = sign(req); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	headerV2 := func(r *http.Request) (*http.Request, error) {
		r.Header.Del("x-amz-content-sha256")
		return r, signRequestV2(r, cred.AccessKey, cred.SecretKey)
	}
	presignedV2 := func(r *http.Request) (*http.Request, error) {
		r.Header.Del("x-amz-content-sha256")
		return r, preSignV2(r, cred.AccessKey, cred.SecretKey, 600)
	}
	headerV4 := func(r *http.Request) (*http.Request, error) {
		return r, signRequestV4(r, cred.AccessKey, cred.SecretKey)
	}
	postV2 := func(name string) *httptest.ResponseRecorder {
		req, err := newPostRequestV2("", bucket, name, cred.SecretKey, map[string]string{"AWSAccessKeyId": cred.AccessKey})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	refused := func(rec *httptest.ResponseRecorder) bool {
		return rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), "Please use AWS4-HMAC-SHA256")
	}

	// On (the default): V2 is accepted.
	if rec := put("on-header", headerV2); rec.Code != http.StatusOK {
		t.Errorf("%s: on, header V2: HTTP %d %s", instance, rec.Code, rec.Body.String())
	}
	if rec := put("on-presigned", presignedV2); rec.Code != http.StatusOK {
		t.Errorf("%s: on, presigned V2: HTTP %d %s", instance, rec.Code, rec.Body.String())
	}
	if rec := postV2("on-post"); rec.Code != http.StatusNoContent {
		t.Errorf("%s: on, POST V2: HTTP %d %s", instance, rec.Code, rec.Body.String())
	}

	defer setSignatureV2(false)()
	for _, c := range []struct {
		name string
		rec  *httptest.ResponseRecorder
	}{
		{"header V2", put("off-header", headerV2)},
		{"presigned V2", put("off-presigned", presignedV2)},
		{"POST V2", postV2("off-post")},
	} {
		if !refused(c.rec) {
			t.Errorf("%s: off, %s: HTTP %d %s, want 400 \"Please use AWS4-HMAC-SHA256\"", instance, c.name, c.rec.Code, c.rec.Body.String())
		}
	}
	for _, name := range []string{"off-header", "off-presigned", "off-post/upload.txt"} {
		if _, err := obj.GetObjectInfo(t.Context(), bucket, name, ObjectOptions{}); err == nil {
			t.Errorf("%s: off: %s was written", instance, name)
		}
	}
	if rec := put("off-v4", headerV4); rec.Code != http.StatusOK {
		t.Errorf("%s: off, header V4: HTTP %d %s", instance, rec.Code, rec.Body.String())
	}
}
