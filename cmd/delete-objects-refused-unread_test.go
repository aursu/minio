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
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/minio/minio/internal/auth"
)

// countingBody counts the bytes a handler reads from a request body.
type countingBody struct {
	r    io.Reader
	read atomic.Int64
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.read.Add(int64(n))
	return n, err
}

func (b *countingBody) Close() error { return nil }

// TestDeleteObjectsRefusedUnread: a DeleteObjects request whose caller can
// delete nothing in the bucket is answered before its body is read: a
// failed signature, an unknown access key, an anonymous caller without a
// bucket policy or with one that allows no anonymous s3:DeleteObject. A
// user or an anonymous caller allowed on some keys only still gets the
// per-object answers (fork note 243).
func TestDeleteObjectsRefusedUnread(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testDeleteObjectsRefusedUnread})
}

func testDeleteObjectsRefusedUnread(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	for _, name := range []string{"public/object", "private/object"} {
		if _, err := obj.PutObject(GlobalContext, bucket, name, mustGetPutObjReader(t, bytes.NewReader([]byte("hello")), 5, "", ""), ObjectOptions{}); err != nil {
			t.Fatalf("%s: put %s: %v", instance, name, err)
		}
	}
	body := []byte("<Delete><Object><Key>public/object</Key></Object><Object><Key>private/object</Key></Object></Delete>")

	// send makes the request and returns its answer and the body bytes the
	// server read.
	send := func(accessKey, secretKey string) (*httptest.ResponseRecorder, int64) {
		t.Helper()
		req, err := newTestSignedRequestV4(http.MethodPost, getDeleteMultipleObjectsURL("", bucket), int64(len(body)), bytes.NewReader(body), accessKey, secretKey, nil)
		if err != nil {
			t.Fatal(err)
		}
		counted := &countingBody{r: bytes.NewReader(body)}
		req.Body = counted
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec, counted.read.Load()
	}
	refused := func(what string, accessKey, secretKey, code string) {
		t.Helper()
		rec, read := send(accessKey, secretKey)
		var resp APIErrorResponse
		if err := xml.Unmarshal(rec.Body.Bytes(), &resp); err != nil || rec.Code != http.StatusForbidden || resp.Code != code {
			t.Errorf("%s: %s: HTTP %d %s, want 403 %s", instance, what, rec.Code, rec.Body.String(), code)
		}
		if read != 0 {
			t.Errorf("%s: %s: %d body bytes read before the answer, want 0", instance, what, read)
		}
	}
	setPolicy := func(statement string) {
		t.Helper()
		p := fmt.Appendf(nil, `{"Version": "2012-10-17", "Statement": [%s]}`, statement)
		req, err := newTestSignedRequestV4(http.MethodPut, getPutPolicyURL("", bucket), int64(len(p)), bytes.NewReader(p), cred.AccessKey, cred.SecretKey, nil)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("%s: put bucket policy: HTTP %d %s", instance, rec.Code, rec.Body.String())
		}
	}

	refused("wrong secret", cred.AccessKey, "wrong-secret-key-123", "SignatureDoesNotMatch")
	refused("unknown access key", "unknownaccesskey", "unknown-secret-key", "InvalidAccessKeyId")
	refused("anonymous, no bucket policy", "", "", "AccessDenied")

	// A policy for anonymous callers that allows reading only.
	setPolicy(fmt.Sprintf(`{"Effect": "Allow", "Principal": "*", "Action": "s3:GetObject", "Resource": "arn:aws:s3:::%s/*"}`, bucket))
	refused("anonymous, a policy without s3:DeleteObject", "", "", "AccessDenied")

	// perObject: public/object deleted, private/object refused in a 200,
	// after the whole body was read.
	perObject := func(what, accessKey, secretKey string) {
		t.Helper()
		if _, err := obj.PutObject(GlobalContext, bucket, "public/object", mustGetPutObjReader(t, bytes.NewReader([]byte("hello")), 5, "", ""), ObjectOptions{}); err != nil {
			t.Fatalf("%s: put public/object: %v", instance, err)
		}
		rec, read := send(accessKey, secretKey)
		var res DeleteObjectsResponse
		if err := xml.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %s: HTTP %d %s (%v)", instance, what, rec.Code, rec.Body.String(), err)
		}
		if len(res.DeletedObjects) != 1 || res.DeletedObjects[0].ObjectName != "public/object" ||
			len(res.Errors) != 1 || res.Errors[0].Key != "private/object" || res.Errors[0].Code != "AccessDenied" {
			t.Errorf("%s: %s: deleted %+v, errors %+v; want public/object deleted, private/object AccessDenied", instance, what, res.DeletedObjects, res.Errors)
		}
		if read != int64(len(body)) {
			t.Errorf("%s: %s: %d body bytes read, want %d", instance, what, read, len(body))
		}
	}

	// A user allowed to delete under public/ only.
	user := fanOutTestUser(t, bucket, "public/", `"s3:DeleteObject"`)
	perObject("a user allowed under public/", user.AccessKey, user.SecretKey)

	// Anonymous deletes allowed under public/ only.
	setPolicy(fmt.Sprintf(`{"Effect": "Allow", "Principal": "*", "Action": "s3:DeleteObject", "Resource": "arn:aws:s3:::%s/public/*"}`, bucket))
	perObject("anonymous, allowed under public/", "", "")

	// The owner deletes the rest.
	rec, _ := send(cred.AccessKey, cred.SecretKey)
	var res DeleteObjectsResponse
	if err := xml.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != http.StatusOK || len(res.DeletedObjects) != 2 || len(res.Errors) != 0 {
		t.Errorf("%s: signed: HTTP %d %s, want both entries deleted", instance, rec.Code, rec.Body.String())
	}
}
