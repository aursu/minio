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
	"context"
	"encoding/base64"
	"fmt"
	"testing"
	"time"

	"github.com/minio/minio/internal/crypto"
	xhttp "github.com/minio/minio/internal/http"
)

// A key rotation job's filters select what they name: kmskey the objects
// sealed under that key, createdAfter and createdBefore by the object's
// time, kmskey also when a tag filter matches (fork note 230).
func TestBatchKeyRotateFilters(t *testing.T) {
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

	const bucket = "rotate"
	if err = obj.MakeBucket(ctx, bucket, MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	past, future := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	team := []BatchJobKV{{Key: "team", Value: "a"}}
	cases := []struct {
		name string
		// filter gets the key the object is sealed under.
		filter     func(objectKey string) BatchKeyRotateFilter
		wantRotate bool
	}{
		{"kmskey names a key no object uses", func(string) BatchKeyRotateFilter { return BatchKeyRotateFilter{KMSKeyID: "key-no-object-uses"} }, false},
		{"kmskey names the object's key", func(k string) BatchKeyRotateFilter { return BatchKeyRotateFilter{KMSKeyID: k} }, true},
		{"kmskey names the object's key as an ARN", func(k string) BatchKeyRotateFilter { return BatchKeyRotateFilter{KMSKeyID: crypto.ARNPrefix + k} }, true},
		{"createdAfter one hour ahead", func(string) BatchKeyRotateFilter { return BatchKeyRotateFilter{CreatedAfter: future} }, false},
		{"createdAfter one hour ago", func(string) BatchKeyRotateFilter { return BatchKeyRotateFilter{CreatedAfter: past} }, true},
		{"createdBefore one hour ahead", func(string) BatchKeyRotateFilter { return BatchKeyRotateFilter{CreatedBefore: future} }, true},
		{"createdBefore one hour ago", func(string) BatchKeyRotateFilter { return BatchKeyRotateFilter{CreatedBefore: past} }, false},
		{"tag matches, kmskey names another key", func(string) BatchKeyRotateFilter {
			return BatchKeyRotateFilter{Tags: team, KMSKeyID: "key-no-object-uses"}
		}, false},
		{"tag matches, kmskey names the object's key", func(k string) BatchKeyRotateFilter { return BatchKeyRotateFilter{Tags: team, KMSKeyID: k} }, true},
		{"no filter (control)", func(string) BatchKeyRotateFilter { return BatchKeyRotateFilter{} }, true},
	}
	for i, c := range cases {
		key := fmt.Sprintf("case%d/obj", i)
		putSSES3Meta(ctx, t, obj, bucket, key, []byte("rotate me"), map[string]string{xhttp.AmzObjectTagging: "team=a"}, ObjectOptions{})
		before, err := obj.GetObjectInfo(ctx, bucket, key, ObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		objectKey := before.UserDefined[crypto.MetaKeyID]
		if objectKey == "" {
			t.Fatalf("%s: the object names no KMS key", c.name)
		}
		job := &BatchJobKeyRotateV1{
			APIVersion: "v1", Bucket: bucket, Prefix: fmt.Sprintf("case%d/", i),
			Encryption: BatchJobKeyRotateEncryption{Type: sses3},
		}
		job.Flags.Filter = c.filter(objectKey)
		if err := job.Start(ctx, obj, BatchJobRequest{ID: fmt.Sprintf("rotate-filter-%d", i), Started: time.Now(), KeyRotate: job}); err != nil {
			t.Fatalf("%s: start: %v", c.name, err)
		}
		after, err := obj.GetObjectInfo(ctx, bucket, key, ObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if rotated := after.UserDefined[crypto.MetaSealedKeyS3] != before.UserDefined[crypto.MetaSealedKeyS3]; rotated != c.wantRotate {
			t.Errorf("%s: rotated %v, want %v", c.name, rotated, c.wantRotate)
		}
	}
}

// Validate keeps the KMS context it parses, so the rotation seals the new
// key with it (fork note 230).
func TestBatchKeyRotateValidateKeepsContext(t *testing.T) {
	enableEncryption(t)
	defer resetCompressEncryption()
	e := BatchJobKeyRotateEncryption{Type: ssekms, Key: "my-minio-key", Context: base64.StdEncoding.EncodeToString([]byte(`{"team":"finance"}`))}
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := e.kmsContext["team"]; got != "finance" {
		t.Fatalf("kmsContext after Validate: %v, want team=finance", e.kmsContext)
	}
}
