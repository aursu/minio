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
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/minio/minio/internal/auth"
)

// TestCopyObjectSelfCompressionState: a copy of an object onto itself
// writes no data, so it keeps the compression state of the stored bytes,
// whatever the request's Content-Type and key say. Before, the copy stored
// the compression keys of the request's decision over the old bytes, and
// the object read back as the S2 stream, or failed (fork note 268).
func TestCopyObjectSelfCompressionState(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testCopyObjectSelfCompressionState})
}

func testCopyObjectSelfCompressionState(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	globalCompressConfigMu.Lock()
	savedCompress := globalCompressConfig
	globalCompressConfig.Enabled = true
	globalCompressConfig.Extensions = nil
	globalCompressConfig.MimeTypes = []string{"text/*"}
	globalCompressConfigMu.Unlock()
	defer func() {
		globalCompressConfigMu.Lock()
		globalCompressConfig = savedCompress
		globalCompressConfigMu.Unlock()
	}()

	var b strings.Builder
	for i := range 4000 {
		fmt.Fprintf(&b, "line %05d of a text that compresses well\n", i)
	}
	data := []byte(b.String())
	var sum [4]byte
	binary.BigEndian.PutUint32(sum[:], crc32.ChecksumIEEE(data))
	crc := base64.StdEncoding.EncodeToString(sum[:])

	do := func(method, object string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		var rd io.ReadSeeker
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := newTestSignedRequestV4(method, getPutObjectURL("", bucket, object), int64(len(body)), rd, cred.AccessKey, cred.SecretKey, headers)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	for _, c := range []struct {
		name        string
		contentType string            // of the stored source
		copyHeaders map[string]string // of the copy onto itself
	}{
		{"compressed, new Content-Type outside the rule", "text/plain", map[string]string{
			"X-Amz-Metadata-Directive": "REPLACE", "Content-Type": "application/x-custom",
		}},
		{"compressed, new user metadata without Content-Type", "text/plain", map[string]string{
			"X-Amz-Metadata-Directive": "REPLACE", "X-Amz-Meta-K": "v",
		}},
		{"compressed, tags only", "text/plain", map[string]string{
			"X-Amz-Tagging-Directive": "REPLACE", "X-Amz-Tagging": "a=b",
		}},
		{"plain, new Content-Type inside the rule", "application/x-custom", map[string]string{
			"X-Amz-Metadata-Directive": "REPLACE", "Content-Type": "text/plain",
		}},
	} {
		object := strings.NewReplacer(" ", "-", ",", "").Replace(c.name) + ".dat"
		// The source has a checksum, so the copy computes none and writes no data.
		if rec := do(http.MethodPut, object, data, map[string]string{"Content-Type": c.contentType, "X-Amz-Checksum-Crc32": crc}); rec.Code != http.StatusOK {
			t.Fatalf("%s: %s: put: HTTP %d %s", instance, c.name, rec.Code, rec.Body.String())
		}
		before, err := obj.GetObjectInfo(GlobalContext, bucket, object, ObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if want := c.contentType == "text/plain"; before.IsCompressed() != want {
			t.Fatalf("%s: %s: source compressed %v, want %v", instance, c.name, before.IsCompressed(), want)
		}
		h := map[string]string{"X-Amz-Copy-Source": "/" + bucket + "/" + object}
		for k, v := range c.copyHeaders {
			h[k] = v
		}
		if rec := do(http.MethodPut, object, nil, h); rec.Code != http.StatusOK {
			t.Fatalf("%s: %s: copy: HTTP %d %s", instance, c.name, rec.Code, rec.Body.String())
		}
		after, err := obj.GetObjectInfo(GlobalContext, bucket, object, ObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if after.IsCompressed() != before.IsCompressed() {
			t.Errorf("%s: %s: compressed %v before the copy, %v after; the bytes were not rewritten", instance, c.name, before.IsCompressed(), after.IsCompressed())
		}
		for _, k := range []string{ReservedMetadataPrefix + "compression", ReservedMetadataPrefix + "actual-size"} {
			if after.UserDefined[k] != before.UserDefined[k] {
				t.Errorf("%s: %s: %s %q before the copy, %q after", instance, c.name, k, before.UserDefined[k], after.UserDefined[k])
			}
		}
		rec := do(http.MethodGet, object, nil, map[string]string{"X-Amz-Checksum-Mode": "ENABLED"})
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), data) {
			t.Errorf("%s: %s: get after the copy: HTTP %d, %d bytes, want the %d bytes put", instance, c.name, rec.Code, rec.Body.Len(), len(data))
		}
		if got := rec.Header().Get("X-Amz-Checksum-Crc32"); got != crc {
			t.Errorf("%s: %s: checksum after the copy %q, want %q", instance, c.name, got, crc)
		}
	}
}
