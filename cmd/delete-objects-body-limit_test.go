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
	"strings"
	"testing"

	"github.com/minio/minio/internal/auth"
)

// TestDeleteObjectsBodyLimit: a DeleteObjects body is bounded by what
// maxDeleteList entries need. The largest honest body, 1000 keys of 1024
// bytes with every byte escaped as "&quot;", is accepted; a body one byte
// over the bound is refused before it is read, also for an anonymous
// caller (fork note 238).
func TestDeleteObjectsBodyLimit(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testDeleteObjectsBodyLimit})
}

func testDeleteObjectsBodyLimit(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	// The bound written out, so that a change of maxDeleteObjectsBody shows.
	const bound = 1000 * (6*1024 + 256)
	var b strings.Builder
	b.WriteString("<Delete>\n  <Quiet>false</Quiet>\n")
	for i := range maxDeleteList {
		// A 1024-byte key: four digits, then five path segments of 203
		// quotes (a segment is a file name on the drives: at most 255).
		b.WriteString("  <Object>\n    <Key>")
		fmt.Fprintf(&b, "%04d", i)
		b.WriteString(strings.Repeat("/"+strings.Repeat("&quot;", 203), 5))
		b.WriteString("</Key>\n    <VersionId>null</VersionId>\n  </Object>\n")
	}
	b.WriteString("</Delete>\n")
	largest := []byte(b.String())
	if len(largest) > maxDeleteObjectsBody {
		t.Fatalf("the largest honest body is %d bytes, over the bound %d", len(largest), maxDeleteObjectsBody)
	}
	if maxDeleteObjectsBody > bound {
		t.Errorf("the bound is %d bytes, want at most %d", maxDeleteObjectsBody, bound)
	}

	req, err := newTestSignedRequestV4(http.MethodPost, getDeleteMultipleObjectsURL("", bucket), int64(len(largest)), bytes.NewReader(largest), cred.AccessKey, cred.SecretKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var res DeleteObjectsResponse
	if err = xml.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%s: largest body: HTTP %d %s (%v)", instance, rec.Code, rec.Body.String(), err)
	}
	if len(res.DeletedObjects) != maxDeleteList || len(res.Errors) != 0 {
		first := ""
		if len(res.Errors) > 0 {
			first = res.Errors[0].Code + ": " + res.Errors[0].Message
		}
		t.Errorf("%s: largest body: %d deleted, %d errors (%s), want %d deleted", instance, len(res.DeletedObjects), len(res.Errors), first, maxDeleteList)
	}

	// One byte over: valid XML padded with white space, anonymous and
	// signed. Both are refused by their length.
	over := append([]byte("<Delete><Object><Key>k1</Key></Object></Delete>"), bytes.Repeat([]byte(" "), bound)...)
	over = over[:bound+1]
	for _, signed := range []bool{false, true} {
		accessKey, secretKey := "", ""
		if signed {
			accessKey, secretKey = cred.AccessKey, cred.SecretKey
		}
		req, err := newTestSignedRequestV4(http.MethodPost, getDeleteMultipleObjectsURL("", bucket), int64(len(over)), bytes.NewReader(over), accessKey, secretKey, nil)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var resp APIErrorResponse
		if err := xml.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Code != "EntityTooLarge" {
			t.Errorf("%s: signed %v: %d bytes: HTTP %d %s, want EntityTooLarge", instance, signed, len(over), rec.Code, rec.Body.String())
		}
	}
}
