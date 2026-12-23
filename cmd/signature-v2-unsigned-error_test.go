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
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/minio/minio/internal/auth"
)

// A Signature V2 request refused for a query parameter V2 does not sign gets
// an error that says so, not the one of presigned V4; and GET ?policyStatus
// answers its errors with a body (fork note 222).
func TestSignatureV2UnsignedQueryError(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testSignatureV2UnsignedQueryError})
}

func testSignatureV2UnsignedQueryError(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	if _, err := obj.PutObject(t.Context(), bucket, "object", mustGetPutObjReader(t, bytes.NewReader([]byte("data")), 4, "", ""), ObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	want := errorCodes.ToAPIErr(ErrUnsignedQueryParamsV2)
	for _, c := range []struct {
		name, method, target string
		headers              map[string]string
	}{
		{"GetBucketPolicyStatus", http.MethodGet, getHEADBucketURL("", bucket) + "?policyStatus=", nil},
		{"GetObjectAttributes", http.MethodGet, getGetObjectURL("", bucket, "object") + "?attributes=", map[string]string{"X-Amz-Object-Attributes": "ETag"}},
		{"an unsigned x-amz-* query parameter", http.MethodGet, getGetObjectURL("", bucket, "object") + "?x-amz-meta-a=b", nil},
	} {
		req, err := newTestSignedRequestV2(c.method, c.target, 0, nil, cred.AccessKey, cred.SecretKey, c.headers)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var apiErr APIErrorResponse
		_ = xml.Unmarshal(rec.Body.Bytes(), &apiErr)
		if rec.Code != want.HTTPStatusCode || apiErr.Code != want.Code || apiErr.Message != want.Description {
			t.Errorf("%s: %s: HTTP %d %q %q, want %d %q %q", instance, c.name, rec.Code, apiErr.Code, apiErr.Message, want.HTTPStatusCode, want.Code, want.Description)
		}
	}

	// An anonymous GET ?policyStatus: refused, with a body.
	req, err := newTestRequest(http.MethodGet, getHEADBucketURL("", bucket)+"?policyStatus=", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var apiErr APIErrorResponse
	if err := xml.Unmarshal(rec.Body.Bytes(), &apiErr); err != nil || rec.Code != http.StatusForbidden || apiErr.Code != "AccessDenied" {
		t.Errorf("%s: anonymous GET ?policyStatus: HTTP %d %q (%v), want 403 with an AccessDenied body", instance, rec.Code, rec.Body.String(), err)
	}
}
