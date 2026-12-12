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
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/minio/minio/internal/crypto"
	"github.com/minio/minio/internal/etag"
	"github.com/minio/minio/internal/hash"
	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/zipindex"
)

// zipWithEntries returns a zip archive holding one small file per name.
func zipWithEntries(t *testing.T, names ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte("content of " + name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// putSSES3 stores data as an SSE-S3 object, as PutObjectHandler does.
func putSSES3(ctx context.Context, t *testing.T, obj ObjectLayer, bucket, object string, data []byte) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPut, "/"+bucket+"/"+object, nil)
	r.Header.Set(xhttp.AmzServerSideEncryption, xhttp.AmzEncryptionAES)
	size := int64(len(data))
	hashReader, err := hash.NewReader(ctx, bytes.NewReader(data), size, "", "", size)
	if err != nil {
		t.Fatal(err)
	}
	metadata := map[string]string{}
	reader, objectKey, err := EncryptRequest(hashReader, r, bucket, object, metadata)
	if err != nil {
		t.Fatal(err)
	}
	encReader, err := hash.NewReader(ctx, etag.Wrap(reader, hashReader), (&ObjectInfo{Size: size}).EncryptedSize(), "", "", size)
	if err != nil {
		t.Fatal(err)
	}
	pReader, err := NewPutObjReader(hashReader).WithEncryption(encReader, &objectKey)
	if err != nil {
		t.Fatal(err)
	}
	crypto.RemoveSensitiveEntries(metadata)
	if _, err = obj.PutObject(ctx, bucket, object, pReader, ObjectOptions{UserDefined: metadata}); err != nil {
		t.Fatal(err)
	}
}

// storedIndex returns the stored archive type and index of an object.
func storedIndex(ctx context.Context, t *testing.T, obj ObjectLayer, bucket, object string) (string, string) {
	t.Helper()
	oi, err := obj.GetObjectInfo(ctx, bucket, object, ObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, encrypted := crypto.IsEncrypted(oi.UserDefined); !encrypted {
		t.Fatalf("%s is not encrypted", object)
	}
	return oi.UserDefined[archiveTypeMetadataKey], oi.UserDefined[archiveInfoMetadataKey]
}

// TestZipIndexOfEncryptedArchive: the zip index of an SSE-S3 archive is
// stored encrypted whichever path builds it, and a clear index stored by an
// older release is replaced, not trusted (note 145).
func TestZipIndexOfEncryptedArchive(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	obj, dirs, err := prepareErasure16(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Shutdown(context.Background())
	defer removeRoots(dirs)
	enableEncryption(t)
	defer resetCompressEncryption()

	const bucket = "zipenc"
	if err = obj.MakeBucket(ctx, bucket, MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	entries := []string{"payroll-2026.csv", "board-minutes.txt"}

	listed := func(object string) []string {
		t.Helper()
		res, err := listObjectsV2InArchive(ctx, obj, bucket, object+"/", "", "", 100, "", http.Header{})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, o := range res.Objects {
			names = append(names, strings.TrimPrefix(o.Name, object+"/"))
		}
		return names
	}
	checkStoredEncrypted := func(path, object string) {
		t.Helper()
		at, info := storedIndex(ctx, t, obj, bucket, object)
		if at != archiveTypeEnc {
			t.Errorf("%s: archive type %q, want %q", path, at, archiveTypeEnc)
		}
		for _, name := range entries {
			if strings.Contains(info, name) {
				t.Errorf("%s: the stored index carries the entry name %q in clear", path, name)
			}
		}
	}

	// Listing builds the index.
	putSSES3(ctx, t, obj, bucket, "list.zip", zipWithEntries(t, entries...))
	if got := listed("list.zip"); len(got) != len(entries) {
		t.Fatalf("listing: %v, want %v", got, entries)
	}
	checkStoredEncrypted("listing", "list.zip")
	if got := listed("list.zip"); len(got) != len(entries) {
		t.Fatalf("listing from the stored index: %v, want %v", got, entries)
	}

	// An upload with x-minio-extract builds it (PutObject and
	// CompleteMultipartUpload call this with plain options).
	putSSES3(ctx, t, obj, bucket, "extract.zip", zipWithEntries(t, entries...))
	oi, err := obj.GetObjectInfo(ctx, bucket, "extract.zip", ObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = updateObjectMetadataWithZipInfo(ctx, obj, bucket, "extract.zip",
		ObjectOptions{VersionID: oi.VersionID, MTime: oi.ModTime}); err != nil {
		t.Fatal(err)
	}
	checkStoredEncrypted("upload with extract", "extract.zip")

	// A clear index left by an older release is not trusted: the listing
	// rebuilds an encrypted one from the archive.
	putSSES3(ctx, t, obj, bucket, "stale.zip", zipWithEntries(t, entries...))
	staleFiles := zipindex.Files{{Name: "stale-entry.txt"}}
	stale, err := staleFiles.Serialize()
	if err != nil {
		t.Fatal(err)
	}
	oi, err = obj.GetObjectInfo(ctx, bucket, "stale.zip", ObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = obj.PutObjectMetadata(ctx, bucket, "stale.zip", ObjectOptions{
		MTime:     oi.ModTime,
		VersionID: oi.VersionID,
		EvalMetadataFn: func(oi *ObjectInfo, gerr error) (dsc ReplicateDecision, err error) {
			oi.UserDefined[archiveTypeMetadataKey] = archiveType
			oi.UserDefined[archiveInfoMetadataKey] = string(stale)
			return dsc, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if got := listed("stale.zip"); len(got) != len(entries) || strings.Join(got, ",") == "stale-entry.txt" {
		t.Fatalf("listing with a clear stored index: %v, want %v", got, entries)
	}
	checkStoredEncrypted("stale clear index", "stale.zip")
}
