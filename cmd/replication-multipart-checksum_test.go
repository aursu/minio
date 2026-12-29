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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/hash"
	xhttp "github.com/minio/minio/internal/http"
)

// TestReplicateMultipartChecksums replicates multipart objects to a MinIO
// target (another bucket of the same test server) the way the replication
// worker does, with putReplicationOpts and replicateObjectWithMultipart:
// a CRC32 or CRC32C full-object checksum (what the FTP and SFTP servers
// write) arrives with its value and type (fork note 247); a composite one
// as before; a checksum written before part checksums were kept arrives
// without one (fork note 248).
func TestReplicateMultipartChecksums(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testReplicateMultipartChecksums})
}

func testReplicateMultipartChecksums(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	srv := httptest.NewServer(router)
	defer srv.Close()
	core, err := minio.NewCore(strings.TrimPrefix(srv.URL, "http://"), &minio.Options{
		Creds:           credentials.NewStaticV4(cred.AccessKey, cred.SecretKey, ""),
		TrailingHeaders: true, // minio-go sends checksums as trailers, as the FTP server does
	})
	if err != nil {
		t.Fatal(err)
	}
	const target = "replica-target"
	if err = core.MakeBucket(ctx, target, minio.MakeBucketOptions{}); err != nil {
		t.Fatalf("%s: make the target bucket: %v", instance, err)
	}
	if err = core.EnableVersioning(ctx, target); err != nil {
		t.Fatalf("%s: versioning on the target: %v", instance, err)
	}

	data := bytes.Repeat([]byte("0123456789abcdef"), 12<<20/16) // three parts of 5 MiB at most
	upload := func(name string, checksum minio.ChecksumType) ObjectInfo {
		t.Helper()
		if _, err := core.Client.PutObject(ctx, bucket, name, bytes.NewReader(data), -1, minio.PutObjectOptions{
			Checksum: checksum, PartSize: 5 << 20,
		}); err != nil {
			t.Fatalf("%s: upload %s: %v", instance, name, err)
		}
		oi, err := obj.GetObjectInfo(ctx, bucket, name, ObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if !oi.isMultipart() {
			t.Fatalf("%s: %s is not multipart", instance, name)
		}
		return oi
	}
	replicate := func(oi ObjectInfo) error {
		t.Helper()
		putOpts, isMP, err := putReplicationOpts(ctx, "", oi)
		if err != nil {
			t.Fatal(err)
		}
		if !isMP {
			t.Fatalf("%s: %s: replicated as a single PUT, want multipart", instance, oi.Name)
		}
		gr, err := obj.GetObjectNInfo(ctx, bucket, oi.Name, nil, http.Header{}, ObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer gr.Close()
		return replicateObjectWithMultipart(ctx, core, target, oi.Name, gr, oi, putOpts)
	}
	targetChecksums := func(name string) map[string]string {
		t.Helper()
		oi, err := obj.GetObjectInfo(ctx, target, name, ObjectOptions{})
		if err != nil {
			t.Fatalf("%s: %s on the target: %v", instance, name, err)
		}
		cs, _ := oi.decryptChecksums(0, nil)
		return cs
	}

	for _, c := range []struct {
		name     string
		checksum minio.ChecksumType
		key      string
	}{
		{"full-object-crc32", minio.ChecksumFullObjectCRC32, "CRC32"},
		{"full-object-crc32c", minio.ChecksumFullObjectCRC32C, "CRC32C"},
		{"composite-crc32", minio.ChecksumCRC32, "CRC32"},
	} {
		oi := upload(c.name, c.checksum)
		if err := replicate(oi); err != nil {
			t.Errorf("%s: %s: replication failed: %v", instance, c.name, err)
			continue
		}
		want, _ := oi.decryptChecksums(0, nil)
		got := targetChecksums(c.name)
		if got[c.key] == "" || got[c.key] != want[c.key] || got[xhttp.AmzChecksumType] != want[xhttp.AmzChecksumType] {
			t.Errorf("%s: %s: target checksum %v, source %v; want equal", instance, c.name, got, want)
		}
	}

	// An object as a release before RELEASE.2023-04-28 stored it: a
	// composite value under a type without the multipart flag, and no
	// part checksums.
	oi := upload("legacy-crc32", minio.ChecksumCRC32)
	cs, _ := oi.decryptChecksums(0, nil)
	raw, err := base64.StdEncoding.DecodeString(strings.Split(cs["CRC32"], "-")[0])
	if err != nil {
		t.Fatal(err)
	}
	oi.Checksum = (&hash.Checksum{Type: hash.ChecksumCRC32, Raw: raw}).AppendTo(nil, nil)
	for i := range oi.Parts {
		oi.Parts[i].Checksums = nil
	}
	if err := replicate(oi); err != nil {
		t.Fatalf("%s: legacy-crc32: replication failed: %v", instance, err)
	}
	if got := targetChecksums("legacy-crc32"); len(got) != 0 {
		t.Errorf("%s: legacy-crc32: target checksum %v, want none", instance, got)
	}

	// An object as RELEASE.2023-04-20 stored it: the multipart flag and the
	// part count, and no part checksums (fork note 269).
	oi = upload("legacy-0420-crc32", minio.ChecksumCRC32)
	oi.Checksum = (&hash.Checksum{
		Type: hash.ChecksumCRC32 | hash.ChecksumMultipart, Raw: raw, WantParts: len(oi.Parts),
	}).AppendTo(nil, nil)
	for i := range oi.Parts {
		oi.Parts[i].Checksums = nil
	}
	if cs, mp := oi.decryptChecksums(0, nil); !mp || cs["CRC32"] == "" {
		t.Fatalf("%s: legacy-0420-crc32: checksum %v (multipart %t), want a multipart CRC32", instance, cs, mp)
	}
	if err := replicate(oi); err != nil {
		t.Fatalf("%s: legacy-0420-crc32: replication failed: %v", instance, err)
	}
	if got := targetChecksums("legacy-0420-crc32"); len(got) != 0 {
		t.Errorf("%s: legacy-0420-crc32: target checksum %v, want none", instance, got)
	}
}

// TestReplicateCopyChecksums replicates copies of multipart objects. A copy
// is one part and keeps the source's checksum: a full-object one goes as a
// single PUT with its value (fork note 269). A copy of a composite one
// goes as a single PUT already (control).
func TestReplicateCopyChecksums(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testReplicateCopyChecksums})
}

func testReplicateCopyChecksums(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	srv := httptest.NewServer(router)
	defer srv.Close()
	core, err := minio.NewCore(strings.TrimPrefix(srv.URL, "http://"), &minio.Options{
		Creds:           credentials.NewStaticV4(cred.AccessKey, cred.SecretKey, ""),
		TrailingHeaders: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	const target = "replica-target"
	if err = core.MakeBucket(ctx, target, minio.MakeBucketOptions{}); err != nil {
		t.Fatalf("%s: make the target bucket: %v", instance, err)
	}
	if err = core.EnableVersioning(ctx, target); err != nil {
		t.Fatalf("%s: versioning on the target: %v", instance, err)
	}

	data := bytes.Repeat([]byte("0123456789abcdef"), 12<<20/16) // three parts of 5 MiB at most
	for _, c := range []struct {
		name     string
		checksum minio.ChecksumType
		key      string
	}{
		{"full-object-crc32", minio.ChecksumFullObjectCRC32, "CRC32"},
		{"full-object-crc32c", minio.ChecksumFullObjectCRC32C, "CRC32C"},
		{"full-object-crc64nvme", minio.ChecksumCRC64NVME, "CRC64NVME"},
		{"composite-crc32", minio.ChecksumCRC32, "CRC32"},
	} {
		if _, err := core.Client.PutObject(ctx, bucket, c.name, bytes.NewReader(data), -1, minio.PutObjectOptions{
			Checksum: c.checksum, PartSize: 5 << 20,
		}); err != nil {
			t.Fatalf("%s: upload %s: %v", instance, c.name, err)
		}
		dst := "copy-" + c.name
		if _, err := core.Client.CopyObject(ctx,
			minio.CopyDestOptions{Bucket: bucket, Object: dst},
			minio.CopySrcOptions{Bucket: bucket, Object: c.name}); err != nil {
			t.Fatalf("%s: copy %s: %v", instance, c.name, err)
		}
		oi, err := obj.GetObjectInfo(ctx, bucket, dst, ObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		want, _ := oi.decryptChecksums(0, nil)
		if oi.isMultipart() || want[c.key] == "" {
			t.Fatalf("%s: %s: multipart %t, checksum %v; want one part with the source's checksum", instance, dst, oi.isMultipart(), want)
		}

		putOpts, isMP, err := putReplicationOpts(ctx, "", oi)
		if err != nil {
			t.Fatal(err)
		}
		if isMP {
			t.Errorf("%s: %s: replicated as multipart, want a single PUT", instance, dst)
			continue
		}
		gr, err := obj.GetObjectNInfo(ctx, bucket, dst, nil, http.Header{}, ObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		_, err = core.PutObject(ctx, target, dst, gr, oi.Size, "", "", putOpts)
		gr.Close()
		if err != nil {
			t.Errorf("%s: %s: replication failed: %v", instance, dst, err)
			continue
		}
		toi, err := obj.GetObjectInfo(ctx, target, dst, ObjectOptions{})
		if err != nil {
			t.Fatalf("%s: %s on the target: %v", instance, dst, err)
		}
		got, _ := toi.decryptChecksums(0, nil)
		if got[c.key] != want[c.key] || got[xhttp.AmzChecksumType] != want[xhttp.AmzChecksumType] {
			t.Errorf("%s: %s: target checksum %v, source %v; want equal", instance, dst, got, want)
		}
	}
}
