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
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/crypto"
	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/minio/internal/kms"
)

// A lock or tag change reaches the target as a copy of the version onto
// itself, marked as a replica. That copy changes the metadata only: the
// data, its encryption, its parts and its ETag stay (fork note 197).
func TestReplicaSelfCopyMetadataOnly(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testReplicaSelfCopyMetadataOnly,
		makeBucketOptions: MakeBucketOptions{LockEnabled: true, VersioningEnabled: true},
	})
}

func testReplicaSelfCopyMetadataOnly(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	KMS, err := kms.ParseSecretKey("replica-copy-test-key:" + base64.StdEncoding.EncodeToString(secret))
	if err != nil {
		t.Fatal(err)
	}
	GlobalKMS = KMS
	defer func() { GlobalKMS = nil }()
	// SSE-C needs TLS.
	defer func(tls bool) { globalIsTLS = tls }(globalIsTLS)
	globalIsTLS = true

	customerKey := bytes.Repeat([]byte("c"), 32)
	keySum := md5.Sum(customerKey)
	ssec := map[string]string{
		xhttp.AmzServerSideEncryptionCustomerAlgorithm: "AES256",
		xhttp.AmzServerSideEncryptionCustomerKey:       base64.StdEncoding.EncodeToString(customerKey),
		xhttp.AmzServerSideEncryptionCustomerKeyMD5:    base64.StdEncoding.EncodeToString(keySum[:]),
	}
	sseKMS := map[string]string{
		xhttp.AmzServerSideEncryption:      "aws:kms",
		xhttp.AmzServerSideEncryptionKmsID: "replica-copy-test-key",
	}
	firstLock := map[string]string{
		"x-amz-object-lock-mode":              "COMPLIANCE",
		"x-amz-object-lock-retain-until-date": UTCNow().Add(24 * time.Hour).Format(time.RFC3339),
	}
	later := UTCNow().Add(48 * time.Hour).UTC().Truncate(time.Second)

	signed := func(method, target string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		req, err := newTestSignedRequestV4(method, target, int64(len(body)), bytes.NewReader(body), cred.AccessKey, cred.SecretKey, headers)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	merge := func(maps ...map[string]string) map[string]string {
		h := map[string]string{}
		for _, m := range maps {
			for k, v := range m {
				h[k] = v
			}
		}
		return h
	}
	versionURL := func(key, vid string) string {
		return getPutObjectURL("", bucket, key) + "?versionId=" + url.QueryEscape(vid)
	}
	part := bytes.Repeat([]byte("p"), 5<<20)

	// Each seed returns the version id and the data it wrote.
	multipart := func(key string, headers map[string]string) (string, []byte) {
		t.Helper()
		rec := signed(http.MethodPost, getNewMultipartURL("", bucket, key), nil, merge(headers, firstLock))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: CreateMultipartUpload %s: HTTP %d %s", instance, key, rec.Code, rec.Body.String())
		}
		var init InitiateMultipartUploadResponse
		if err := xmlDecoder(rec.Body, &init, int64(rec.Body.Len())); err != nil {
			t.Fatal(err)
		}
		var parts []CompletePart
		for n := 1; n <= 2; n++ {
			sum := md5.Sum(part)
			h := merge(map[string]string{"Content-Md5": base64.StdEncoding.EncodeToString(sum[:])})
			if _, ok := headers[xhttp.AmzServerSideEncryptionCustomerKey]; ok {
				h = merge(h, ssec)
			}
			rec := signed(http.MethodPut, getPutObjectPartURL("", bucket, key, init.UploadID, fmt.Sprint(n)), part, h)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: UploadPart %s %d: HTTP %d %s", instance, key, n, rec.Code, rec.Body.String())
			}
			// The handler sets the header under "ETag", not the canonical "Etag".
			parts = append(parts, CompletePart{PartNumber: n, ETag: strings.Trim(strings.Join(rec.Header()[xhttp.ETag], ""), `"`)})
		}
		oi, err := obj.CompleteMultipartUpload(ctx, bucket, key, init.UploadID, parts, ObjectOptions{Versioned: true})
		if err != nil {
			t.Fatalf("%s: CompleteMultipartUpload %s: %v", instance, key, err)
		}
		return oi.VersionID, append(append([]byte{}, part...), part...)
	}
	single := func(key string, headers map[string]string) (string, []byte) {
		t.Helper()
		body := []byte("single part " + key)
		sum := md5.Sum(body)
		rec := signed(http.MethodPut, getPutObjectURL("", bucket, key), body, merge(headers, firstLock, map[string]string{"Content-Md5": base64.StdEncoding.EncodeToString(sum[:])}))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: PUT %s: HTTP %d %s", instance, key, rec.Code, rec.Body.String())
		}
		return strings.Join(rec.Header()[xhttp.AmzVersionID], ""), body
	}
	// replicaCopy sends what replication sends for a lock and tag change.
	replicaCopy := func(key, vid string, oi ObjectInfo, extra map[string]string) *httptest.ResponseRecorder {
		h := merge(map[string]string{
			xhttp.AmzCopySource:                       "/" + bucket + "/" + key + "?versionId=" + url.QueryEscape(vid),
			xhttp.AmzMetadataDirective:                "REPLACE",
			xhttp.AmzTagDirective:                     "REPLACE",
			xhttp.AmzObjectTagging:                    "k=v",
			xhttp.ContentType:                         oi.ContentType,
			xhttp.AmzStorageClass:                     "STANDARD",
			xhttp.AmzBucketReplicationStatus:          "REPLICA",
			xhttp.MinIOSourceReplicationRequest:       "true",
			xhttp.MinIOSourceETag:                     oi.ETag,
			xhttp.MinIOSourceMTime:                    oi.ModTime.UTC().Format(time.RFC3339Nano),
			"x-amz-object-lock-mode":                  "COMPLIANCE",
			"x-amz-object-lock-retain-until-date":     later.Format(time.RFC3339),
			xhttp.MinIOSourceObjectRetentionTimestamp: UTCNow().Format(time.RFC3339Nano),
			xhttp.MinIOSourceTaggingTimestamp:         UTCNow().Format(time.RFC3339Nano),
		}, extra)
		return signed(http.MethodPut, versionURL(key, vid), nil, h)
	}
	read := func(key, vid string, headers map[string]string) []byte {
		t.Helper()
		rec := signed(http.MethodGet, getGetObjectURL("", bucket, key)+"?versionId="+url.QueryEscape(vid), nil, headers)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: GET %s: HTTP %d %s", instance, key, rec.Code, rec.Body.String())
			return nil
		}
		b, _ := io.ReadAll(rec.Body)
		return b
	}
	// stored is what the copy must keep: the ETag, size and parts on disk,
	// and every internal entry of the encryption.
	stored := func(oi ObjectInfo) string {
		var enc []string
		for k, v := range oi.UserDefined {
			if strings.HasPrefix(strings.ToLower(k), strings.ToLower(ReservedMetadataPrefix+"Server-Side-Encryption")) {
				enc = append(enc, k+"="+v)
			}
		}
		slices.Sort(enc)
		return fmt.Sprintf("etag=%s size=%d parts=%d enc=%v", oi.ETag, oi.Size, len(oi.Parts), enc)
	}

	retainUntil := func(oi ObjectInfo) time.Time {
		until, _ := time.Parse(time.RFC3339, oi.UserDefined["x-amz-object-lock-retain-until-date"])
		return until
	}

	for _, tc := range []struct {
		name, key string
		seed      func(string, map[string]string) (string, []byte)
		headers   map[string]string
		read      map[string]string
		encrypted func(map[string]string) bool
	}{
		{"multipart, no encryption", "plain.bin", multipart, nil, nil, func(map[string]string) bool { return true }},
		{"multipart, SSE-KMS", "kms.bin", multipart, sseKMS, nil, crypto.S3KMS.IsEncrypted},
		{"single part, SSE-KMS", "kms.txt", single, sseKMS, nil, crypto.S3KMS.IsEncrypted},
		{"single part, SSE-C", "ssec.txt", single, ssec, ssec, crypto.SSEC.IsEncrypted},
	} {
		vid, data := tc.seed(tc.key, tc.headers)
		if vid == "" {
			t.Fatalf("%s: %s: no version id", instance, tc.name)
		}
		before, err := obj.GetObjectInfo(ctx, bucket, tc.key, ObjectOptions{VersionID: vid})
		if err != nil {
			t.Fatal(err)
		}
		rec := replicaCopy(tc.key, vid, before, nil)
		after, err := obj.GetObjectInfo(ctx, bucket, tc.key, ObjectOptions{VersionID: vid})
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case rec.Code != http.StatusOK:
			t.Errorf("%s: %s: replica copy onto itself: HTTP %d %s, want 200", instance, tc.name, rec.Code, rec.Body.String())
		case stored(after) != stored(before) || !tc.encrypted(after.UserDefined):
			t.Errorf("%s: %s: the copy rewrote the data:\n before %s\n after  %s", instance, tc.name, stored(before), stored(after))
		case !retainUntil(after).Equal(later) || after.UserTags != "k=v":
			t.Errorf("%s: %s: retention %q, tags %q, want %q and k=v", instance, tc.name, after.UserDefined["x-amz-object-lock-retain-until-date"], after.UserTags, later.Format(time.RFC3339))
		}
		if got := read(tc.key, vid, tc.read); !bytes.Equal(got, data) {
			t.Errorf("%s: %s: data after the copy: %d bytes, want the %d written", instance, tc.name, len(got), len(data))
		}
	}

	// An SSE-C key in a replica copy of a version onto itself is refused:
	// replication sends none, and the data would be stored under the
	// caller's key.
	vid, data := single("refused.txt", nil)
	before, err := obj.GetObjectInfo(ctx, bucket, "refused.txt", ObjectOptions{VersionID: vid})
	if err != nil {
		t.Fatal(err)
	}
	rec := replicaCopy("refused.txt", vid, before, ssec)
	after, err := obj.GetObjectInfo(ctx, bucket, "refused.txt", ObjectOptions{VersionID: vid})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusBadRequest || stored(after) != stored(before) || crypto.SSEC.IsEncrypted(after.UserDefined) {
		t.Errorf("%s: replica copy onto itself with an SSE-C key: HTTP %d %s, %s, want 400 and the version unchanged", instance, rec.Code, rec.Body.String(), stored(after))
	}
	if got := read("refused.txt", vid, nil); !bytes.Equal(got, data) {
		t.Errorf("%s: data after the refused copy: %q, want %q", instance, got, data)
	}
}
