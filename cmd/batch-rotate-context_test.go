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
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/minio/minio/internal/crypto"
	"github.com/minio/minio/internal/etag"
	"github.com/minio/minio/internal/hash"
	xhttp "github.com/minio/minio/internal/http"
)

// A key rotation job with a KMS context parses it once, in Start, and its
// workers only read it: KeyRotate leaves the job's context map as it is,
// and a job of several workers seals every object with the context. Under
// -race the job also shows that no worker writes what another reads (fork
// note 240).
func TestBatchKeyRotateSharedContext(t *testing.T) {
	t.Setenv("_MINIO_BATCH_KEYROTATION_WORKERS", "8")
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
	globalBatchJobsMetrics = batchJobMetrics{metrics: make(map[string]*batchJobInfo)}

	const bucket, objects = "rotate", 64
	if err = obj.MakeBucket(ctx, bucket, MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	for i := range objects {
		putSSEKMS(ctx, t, obj, bucket, fmt.Sprintf("o/%04d", i), []byte("rotate me"))
	}
	encryption := func() BatchJobKeyRotateEncryption {
		return BatchJobKeyRotateEncryption{
			Type: ssekms, Key: "my-minio-key",
			Context: base64.StdEncoding.EncodeToString([]byte(`{"team":"finance","env":"prod"}`)),
		}
	}

	// One object through KeyRotate: the context map Validate made stays.
	single := &BatchJobKeyRotateV1{Bucket: bucket, Encryption: encryption()}
	if err = single.Encryption.Validate(); err != nil {
		t.Fatal(err)
	}
	kept := reflect.ValueOf(single.Encryption.kmsContext).UnsafePointer()
	oi, err := obj.GetObjectInfo(ctx, bucket, "o/0000", ObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = single.KeyRotate(ctx, obj, oi); err != nil {
		t.Fatal(err)
	}
	if reflect.ValueOf(single.Encryption.kmsContext).UnsafePointer() != kept {
		t.Error("KeyRotate replaced the job's KMS context map, which the other workers read")
	}

	// The whole job, eight workers.
	job := &BatchJobKeyRotateV1{APIVersion: "v1", Bucket: bucket, Prefix: "o/", Encryption: encryption()}
	if err = job.Start(ctx, obj, BatchJobRequest{ID: "rotate-shared-context", Started: time.Now(), KeyRotate: job}); err != nil {
		t.Fatalf("start: %v", err)
	}
	for i := range objects {
		oi, err := obj.GetObjectInfo(ctx, bucket, fmt.Sprintf("o/%04d", i), ObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		_, _, _, kmsCtx, err := crypto.S3KMS.ParseMetadata(oi.UserDefined)
		if err != nil {
			t.Fatalf("%s: %v", oi.Name, err)
		}
		if kmsCtx["team"] != "finance" || kmsCtx["env"] != "prod" {
			t.Errorf("%s: sealed with context %v, want team=finance, env=prod", oi.Name, kmsCtx)
		}
	}
}

// putSSEKMS stores data as an SSE-KMS object under my-minio-key, with no
// KMS context, as PutObjectHandler does.
func putSSEKMS(ctx context.Context, t *testing.T, obj ObjectLayer, bucket, object string, data []byte) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPut, "/"+bucket+"/"+object, nil)
	r.Header.Set(xhttp.AmzServerSideEncryption, xhttp.AmzEncryptionKMS)
	r.Header.Set(xhttp.AmzServerSideEncryptionKmsID, "my-minio-key")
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
