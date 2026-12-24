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
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/minio/minio-go/v7/pkg/signer"
	"github.com/minio/minio/internal/auth"
)

// TestSignedHeaderWhitespaceMinioGo: a PUT that minio-go signs, with a tab
// or a non-ASCII white space in a user metadata value, is accepted and the
// value is stored as sent. minio-go folds every Unicode white space when it
// signs, as signV4TrimAll does; replication, mc, batch jobs and the console
// sign that way (fork note 237, withdrawing note 211).
func TestSignedHeaderWhitespaceMinioGo(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testSignedHeaderWhitespaceMinioGo})
}

func testSignedHeaderWhitespaceMinioGo(obj ObjectLayer, instanceType, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	for i, value := range []string{
		"a b",
		"a  b",
		"a\tb",
		"a\u00a0b",
		"a\u2003b",
		"\u3000a\u3000b\u3000",
	} {
		object := fmt.Sprintf("note-%d", i)
		body := []byte("hello")
		req, err := newTestRequest(http.MethodPut, getPutObjectURL("", bucket, object), int64(len(body)), bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Amz-Meta-Note", value)
		req = signer.SignV4(*req, root.AccessKey, root.SecretKey, "", globalSite.Region())
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %q: HTTP %d %s", instanceType, value, rec.Code, rec.Body.String())
			continue
		}
		oi, err := obj.GetObjectInfo(t.Context(), bucket, object, ObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := oi.UserDefined["X-Amz-Meta-Note"]; got != value {
			t.Errorf("%s: stored %q, want %q", instanceType, got, value)
		}
	}
}
