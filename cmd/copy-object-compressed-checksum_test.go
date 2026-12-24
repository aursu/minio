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
	"strings"
	"testing"

	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/kms"
)

// TestCopyObjectCompressedChecksum: a copy into a compressed key stores the
// checksum of the plain bytes, the one an uncompressed copy stores, for a
// requested algorithm, for the CRC64NVME a source without a checksum gets,
// and with SSE-S3; its ETag is the uncompressed copy's (fork note 246).
func TestCopyObjectCompressedChecksum(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testCopyObjectCompressedChecksum})
}

func testCopyObjectCompressedChecksum(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	globalCompressConfigMu.Lock()
	savedCompress := globalCompressConfig
	globalCompressConfig.Enabled = true
	globalCompressConfig.Extensions = []string{".txt"}
	globalCompressConfig.MimeTypes = nil
	globalCompressConfig.AllowEncrypted = true
	globalCompressConfigMu.Unlock()
	savedKMS := GlobalKMS
	defer func() {
		globalCompressConfigMu.Lock()
		globalCompressConfig = savedCompress
		globalCompressConfigMu.Unlock()
		GlobalKMS = savedKMS
	}()
	KMS, err := kms.ParseSecretKey("my-minio-key:5lF+0pJM0OWwlQrvK2S/I7W9mO4a6rJJI7wzj7v09cw=")
	if err != nil {
		t.Fatal(err)
	}
	GlobalKMS = KMS

	var b strings.Builder
	for i := range 4000 {
		fmt.Fprintf(&b, "line %05d of a text that compresses well\n", i)
	}
	data := []byte(b.String())
	if _, err := obj.PutObject(GlobalContext, bucket, "src.bin", mustGetPutObjReader(t, bytes.NewReader(data), int64(len(data)), "", ""), ObjectOptions{}); err != nil {
		t.Fatalf("%s: put source: %v", instance, err)
	}

	do := func(method, object string, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		req, err := newTestSignedRequestV4(method, getPutObjectURL("", bucket, object), 0, nil, cred.AccessKey, cred.SecretKey, headers)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	// copyAndGet copies src.bin to object and returns the checksum header
	// its GET answers, and its ETag; the GET must return the source bytes.
	copyAndGet := func(object, checksumHeader string, headers map[string]string) (string, string) {
		t.Helper()
		h := map[string]string{"X-Amz-Copy-Source": "/" + bucket + "/src.bin"}
		for k, v := range headers {
			h[k] = v
		}
		if rec := do(http.MethodPut, object, h); rec.Code != http.StatusOK {
			t.Fatalf("%s: copy to %s: HTTP %d %s", instance, object, rec.Code, rec.Body.String())
		}
		rec := do(http.MethodGet, object, map[string]string{"X-Amz-Checksum-Mode": "ENABLED"})
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), data) {
			t.Fatalf("%s: get %s: HTTP %d, %d bytes, want the source's %d", instance, object, rec.Code, rec.Body.Len(), len(data))
		}
		return rec.Header().Get(checksumHeader), rec.Header().Get("ETag")
	}

	for _, c := range []struct {
		name, header string
		headers      map[string]string
	}{
		{"CRC32 requested", "X-Amz-Checksum-Crc32", map[string]string{"X-Amz-Checksum-Algorithm": "CRC32"}},
		{"CRC32C requested", "X-Amz-Checksum-Crc32c", map[string]string{"X-Amz-Checksum-Algorithm": "CRC32C"}},
		{"source without a checksum", "X-Amz-Checksum-Crc64nvme", nil},
		{"CRC32 requested, SSE-S3", "X-Amz-Checksum-Crc32", map[string]string{"X-Amz-Checksum-Algorithm": "CRC32", "X-Amz-Server-Side-Encryption": "AES256"}},
	} {
		plain, plainETag := copyAndGet("plain-copy.bin", c.header, c.headers)
		compressed, compressedETag := copyAndGet("compressed-copy.txt", c.header, c.headers)
		oi, err := obj.GetObjectInfo(GlobalContext, bucket, "compressed-copy.txt", ObjectOptions{})
		if err != nil || !oi.IsCompressed() {
			t.Fatalf("%s: %s: the .txt copy is not compressed (%v)", instance, c.name, err)
		}
		if plain == "" || compressed != plain {
			t.Errorf("%s: %s: compressed copy %s %q, uncompressed copy %q; want equal", instance, c.name, c.header, compressed, plain)
		}
		if _, encrypted := c.headers["X-Amz-Server-Side-Encryption"]; !encrypted && compressedETag != plainETag {
			t.Errorf("%s: %s: compressed copy ETag %s, uncompressed copy %s; want equal", instance, c.name, compressedETag, plainETag)
		}
	}
}
