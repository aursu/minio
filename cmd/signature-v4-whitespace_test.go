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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/minio/minio/internal/auth"
)

// TestSignedHeaderWhitespaceReplay: a PUT signed with x-amz-meta-note "a b"
// and sent again with other white space in that value is refused, unless
// the change only adds ASCII spaces inside it, which the AWS rule folds
// (fork note 211).
func TestSignedHeaderWhitespaceReplay(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testSignedHeaderWhitespaceReplay})
}

func testSignedHeaderWhitespaceReplay(obj ObjectLayer, instanceType, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	for i, c := range []struct {
		sent string
		want string // the error code, or the value stored
	}{
		{"a b", "a b"},
		{"a  b", "a  b"},
		{"a b ", "SignatureDoesNotMatch"},
		{" a b", "SignatureDoesNotMatch"},
		{"a b", "SignatureDoesNotMatch"},
		{"a b", "SignatureDoesNotMatch"},
		{"a\tb", "SignatureDoesNotMatch"},
	} {
		object := fmt.Sprintf("note-%d", i)
		body := []byte("hello")
		req, err := newTestSignedRequestV4(http.MethodPut, getPutObjectURL("", bucket, object), int64(len(body)),
			bytes.NewReader(body), root.AccessKey, root.SecretKey, map[string]string{"X-Amz-Meta-Note": "a b"})
		if err != nil {
			t.Fatal(err)
		}
		req.Header["X-Amz-Meta-Note"] = []string{c.sent}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		got := ""
		if rec.Code == http.StatusOK {
			oi, err := obj.GetObjectInfo(t.Context(), bucket, object, ObjectOptions{})
			if err != nil {
				t.Fatal(err)
			}
			got = oi.UserDefined["X-Amz-Meta-Note"]
		} else {
			var resp APIErrorResponse
			if err := xml.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("HTTP %d %q", rec.Code, rec.Body.String())
			}
			got = resp.Code
			if _, err := obj.GetObjectInfo(t.Context(), bucket, object, ObjectOptions{}); err == nil {
				t.Errorf("%s: %q: refused but stored", instanceType, c.sent)
			}
		}
		if got != c.want {
			t.Errorf("%s: sent %q: got %q, want %q", instanceType, c.sent, got, c.want)
		}
	}
}
