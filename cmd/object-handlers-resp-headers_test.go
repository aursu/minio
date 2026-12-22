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
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/minio/minio/internal/auth"
)

// Only a signed GET or HEAD chooses its response headers; an anonymous one
// with response-* is refused, as on S3, and the names match exactly, as
// Signature V2 signs them (fork note 208).
func TestResponseHeaderOverrides(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testResponseHeaderOverrides})
}

func testResponseHeaderOverrides(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	put := func(name, ctype string, data []byte) {
		if _, err := obj.PutObject(ctx, bucket, name, mustGetPutObjReader(t, bytes.NewReader(data), int64(len(data)), "", ""),
			ObjectOptions{UserDefined: map[string]string{"content-type": ctype}}); err != nil {
			t.Fatal(err)
		}
	}
	put("note.txt", "text/plain", []byte("<b>user content</b>"))
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	fw, _ := zw.Create("inner.txt")
	fmt.Fprint(fw, "<b>inside</b>")
	zw.Close()
	put("a.zip", "application/zip", zbuf.Bytes())
	doc := fmt.Sprintf(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":["*"]},"Action":["s3:GetObject"],"Resource":["arn:aws:s3:::%s/*"]}]}`, bucket)
	if _, err := globalBucketMetadataSys.Update(ctx, bucket, bucketPolicyConfig, []byte(doc)); err != nil {
		t.Fatal(err)
	}

	const override = "response-content-type=text/html"
	anon := func(method, object, query string, hdr map[string]string) *http.Request {
		req, err := newTestRequest(method, getGetObjectURL("", bucket, object)+query, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		return req
	}
	presigned := func(v2 bool, query, appended string) *http.Request {
		req, err := newTestRequest(http.MethodGet, getGetObjectURL("", bucket, "note.txt")+query, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		if v2 {
			err = preSignV2(req, cred.AccessKey, cred.SecretKey, 600)
		} else {
			err = preSignV4(req, cred.AccessKey, cred.SecretKey, 600)
		}
		if err != nil {
			t.Fatal(err)
		}
		if appended != "" {
			req.URL.RawQuery += "&" + appended
		}
		return req
	}
	extract := map[string]string{"x-minio-extract": "true"}
	for _, tc := range []struct {
		name  string
		req   *http.Request
		code  int
		ctype string // "" when refused
	}{
		{"anonymous GET (control)", anon(http.MethodGet, "note.txt", "", nil), 200, "text/plain"},
		{"anonymous GET with response-content-type", anon(http.MethodGet, "note.txt", "?"+override, nil), 400, ""},
		{"anonymous HEAD with response-content-type", anon(http.MethodHead, "note.txt", "?"+override, nil), 400, ""},
		{"anonymous GET of a ZIP entry with response-content-type", anon(http.MethodGet, "a.zip/inner.txt", "?"+override, extract), 400, ""},
		{"anonymous HEAD of a ZIP entry with response-content-type", anon(http.MethodHead, "a.zip/inner.txt", "?"+override, extract), 400, ""},
		{"anonymous GET with another letter case (not the parameter)", anon(http.MethodGet, "note.txt", "?Response-Content-Type=text/html", nil), 200, "text/plain"},
		{"presigned V4 with the parameter signed", presigned(false, "?"+override, ""), 200, "text/html"},
		{"presigned V2 with the parameter signed", presigned(true, "?"+override, ""), 200, "text/html"},
		{"presigned V2 plus another letter case", presigned(true, "", "Response-Content-Type=text/html"), 200, "text/plain"},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, tc.req)
		got := rec.Header().Get("Content-Type")
		if rec.Code != tc.code || (tc.ctype != "" && !strings.HasPrefix(got, tc.ctype)) {
			t.Errorf("%s: %s: HTTP %d Content-Type %q, want %d %q", instance, tc.name, rec.Code, got, tc.code, tc.ctype)
		}
		if tc.code == 400 && tc.req.Method == http.MethodGet && !strings.Contains(rec.Body.String(), "<Code>InvalidRequest</Code>") {
			t.Errorf("%s: %s: body %s, want InvalidRequest", instance, tc.name, rec.Body.String())
		}
	}
}
