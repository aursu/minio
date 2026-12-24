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
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/minio/minio/internal/auth"
)

// policyBodies returns a signed and a sent policy of the same length. The
// request body here returns its last bytes and io.EOF in separate reads, as
// an HTTP/2 request body does: a handler that reads exactly Content-Length
// bytes never reaches io.EOF, where the signed payload hash is compared.
func policyBodies(signed, sent string) ([]byte, []byte) {
	if n := len(sent) - len(signed); n > 0 {
		signed += strings.Repeat(" ", n)
	} else {
		sent += strings.Repeat(" ", -n)
	}
	return []byte(signed), []byte(sent)
}

// sendSwapped signs req's body and sends sent in its place.
func sendSwapped(router http.Handler, req *http.Request, sent []byte) *httptest.ResponseRecorder {
	req.Body = io.NopCloser(bytes.NewReader(sent))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// TestPutBucketPolicyBodyHash: a bucket policy whose body is not the one
// signed is refused and not stored; the signed body is stored (fork note
// 239).
func TestPutBucketPolicyBodyHash(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testPutBucketPolicyBodyHash})
}

func testPutBucketPolicyBodyHash(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	signedPolicy, sentPolicy := policyBodies(
		`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":["*"]},"Action":["s3:GetBucketLocation"],"Resource":["arn:aws:s3:::`+bucket+`"]}]}`,
		`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":["*"]},"Action":["s3:GetObject"],"Resource":["arn:aws:s3:::`+bucket+`/*"]}]}`)
	put := func(signed, sent []byte) *httptest.ResponseRecorder {
		t.Helper()
		req, err := newTestSignedRequestV4(http.MethodPut, getPutPolicyURL("", bucket), int64(len(signed)), bytes.NewReader(signed), cred.AccessKey, cred.SecretKey, nil)
		if err != nil {
			t.Fatal(err)
		}
		return sendSwapped(router, req, sent)
	}
	stored := func() string {
		t.Helper()
		p, err := globalPolicySys.Get(bucket)
		if err != nil {
			return ""
		}
		b, _ := json.Marshal(p)
		return string(b)
	}

	if rec := put(signedPolicy, sentPolicy); rec.Code/100 == 2 {
		t.Errorf("%s: a body other than the signed one: HTTP %d, stored %s", instance, rec.Code, stored())
	} else if s := stored(); s != "" {
		t.Errorf("%s: refused, but %s stored", instance, s)
	}
	if rec := put(signedPolicy, signedPolicy); rec.Code != http.StatusNoContent {
		t.Errorf("%s: the signed body: HTTP %d %s", instance, rec.Code, rec.Body.String())
	} else if s := stored(); !strings.Contains(s, "s3:GetBucketLocation") {
		t.Errorf("%s: the signed body: stored %q", instance, s)
	}
}

// TestAddCannedPolicyBodyHash: the same for add-canned-policy (fork note
// 239).
func TestAddCannedPolicyBodyHash(t *testing.T) {
	ctx := t.Context()
	bed, err := prepareAdminErasureTestBed(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer bed.TearDown()

	signedPolicy, sentPolicy := policyBodies(
		`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:GetBucketLocation"],"Resource":["arn:aws:s3:::*"]}]}`,
		`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["admin:*"]},{"Effect":"Allow","Action":["s3:*"],"Resource":["arn:aws:s3:::*"]}]}`)
	add := func(name string, signed, sent []byte) *httptest.ResponseRecorder {
		t.Helper()
		req, err := buildAdminRequest(url.Values{"name": {name}}, http.MethodPut, "/add-canned-policy", int64(len(signed)), bytes.NewReader(signed))
		if err != nil {
			t.Fatal(err)
		}
		return sendSwapped(bed.router, req, sent)
	}

	if rec := add("swapped", signedPolicy, sentPolicy); rec.Code/100 == 2 {
		t.Errorf("a body other than the signed one: HTTP %d", rec.Code)
	}
	if p, err := globalIAMSys.InfoPolicy("swapped"); err == nil {
		t.Errorf("refused, but stored: %s", p.Policy)
	}
	if rec := add("signed", signedPolicy, signedPolicy); rec.Code != http.StatusOK {
		t.Errorf("the signed body: HTTP %d %s", rec.Code, rec.Body.String())
	}
	if _, err := globalIAMSys.InfoPolicy("signed"); err != nil {
		t.Errorf("the signed body: %v", err)
	}
}
