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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
)

func TestFanOutReservedMetadataKey(t *testing.T) {
	cases := []struct {
		key      string
		reserved bool
	}{
		{"X-Minio-Internal-archive-info", true},
		{"x-minio-internal-compression", true},
		{"X-MINIO-INTERNAL-ACTUAL-SIZE", true},
		{"X-Minio-Replication-Status", true},
		{"x-amz-object-lock-mode", true},
		{"X-Amz-Object-Lock-Retain-Until-Date", true},
		{"X-Amz-Server-Side-Encryption", true},
		{"x-amz-tagging", true},
		{"X-Amz-Meta-Color", false},
		{"x-minio-meta-color", false},
		{"Content-Type", false},
		{"color", false},
	}
	for _, c := range cases {
		key, got := fanOutReservedMetadataKey(map[string]string{c.key: "v"})
		if got != c.reserved {
			t.Errorf("%q: reserved = %v, want %v", c.key, got, c.reserved)
		}
		if got && key != c.key {
			t.Errorf("%q: returned key %q", c.key, key)
		}
	}
	if _, got := fanOutReservedMetadataKey(nil); got {
		t.Error("nil metadata reported as reserved")
	}
}

// TestPostPolicyFanOutReservedMetadata sends PostPolicy fan-out requests
// whose entries carry metadata the server keeps as its own state. Such a
// request is refused as a whole, before any entry is written; user metadata
// and keys without a system prefix are stored as before.
func TestPostPolicyFanOutReservedMetadata(t *testing.T) {
	ExecObjectLayerTest(t, testPostPolicyFanOutReservedMetadata)
}

func testPostPolicyFanOutReservedMetadata(obj ObjectLayer, instanceType string, t TestErrHandler) {
	if err := newTestConfig(globalMinioDefaultRegion, obj); err != nil {
		t.Fatalf("Initializing config.json failed")
	}
	apiRouter := initTestAPIEndPoints(obj, []string{"PostPolicy"})
	credentials := globalActiveCred
	ctx := context.Background()

	bucketName := getRandomBucketName()
	if err := obj.MakeBucket(ctx, bucketName, MakeBucketOptions{}); err != nil {
		t.Fatalf("%s: MakeBucket: %v", instanceType, err)
	}

	post := func(name string, entries []minio.PutObjectFanOutEntry) *httptest.ResponseRecorder {
		var list strings.Builder
		enc := json.NewEncoder(&list)
		for _, e := range entries {
			if err := enc.Encode(e); err != nil {
				t.Fatalf("%s: %s: encode: %v", instanceType, name, err)
			}
		}
		now := UTCNow()
		region := "us-east-1"
		policy := buildGenericPolicy(now, credentials.AccessKey, region, bucketName, "fanout", false)
		req, err := newPostRequestV4Generic("", bucketName, "fanout", []byte("hello"),
			credentials.AccessKey, credentials.SecretKey, region, now, policy,
			map[string]string{"x-minio-fanout-list": list.String()}, false, false, false)
		if err != nil {
			t.Fatalf("%s: %s: request: %v", instanceType, name, err)
		}
		rec := httptest.NewRecorder()
		apiRouter.ServeHTTP(rec, req)
		return rec
	}

	refused := []struct {
		name    string
		entries []minio.PutObjectFanOutEntry
	}{
		{"archive keys", []minio.PutObjectFanOutEntry{{
			Key: "refused/archive.zip",
			UserMetadata: map[string]string{
				"X-Minio-Internal-archive-type": "application/zip",
				"X-Minio-Internal-archive-info": "\x01junk",
			},
		}}},
		{"object lock", []minio.PutObjectFanOutEntry{{
			Key: "refused/locked",
			UserMetadata: map[string]string{
				"X-Amz-Object-Lock-Mode":              "COMPLIANCE",
				"X-Amz-Object-Lock-Retain-Until-Date": "2999-01-01T00:00:00Z",
			},
		}}},
		{"second entry reserved", []minio.PutObjectFanOutEntry{
			{Key: "refused/first", UserMetadata: map[string]string{"X-Amz-Meta-Color": "red"}},
			{Key: "refused/second", UserMetadata: map[string]string{"x-minio-internal-compression": "klauspost/compress/s2"}},
		}},
	}
	for _, c := range refused {
		rec := post(c.name, c.entries)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "InvalidArgument") {
			t.Errorf("%s: %s: got %d %s, want 400 InvalidArgument", instanceType, c.name, rec.Code, rec.Body.String())
		}
		for _, e := range c.entries {
			if _, err := obj.GetObjectInfo(ctx, bucketName, e.Key, ObjectOptions{}); err == nil {
				t.Errorf("%s: %s: object %q was written", instanceType, c.name, e.Key)
			}
		}
	}

	accepted := []minio.PutObjectFanOutEntry{{
		Key: "accepted/one",
		UserMetadata: map[string]string{
			"X-Amz-Meta-Color":   "red",
			"X-Minio-Meta-Shape": "round",
			"Content-Language":   "en",
		},
	}}
	rec := post("user metadata", accepted)
	if rec.Code != http.StatusOK && rec.Code != http.StatusNoContent && rec.Code != http.StatusCreated {
		t.Fatalf("%s: user metadata: got %d %s, want success", instanceType, rec.Code, rec.Body.String())
	}
	oi, err := obj.GetObjectInfo(ctx, bucketName, "accepted/one", ObjectOptions{})
	if err != nil {
		t.Fatalf("%s: user metadata: object not written: %v", instanceType, err)
	}
	for k, v := range accepted[0].UserMetadata {
		if oi.UserDefined[k] != v {
			t.Errorf("%s: user metadata: %q = %q, want %q", instanceType, k, oi.UserDefined[k], v)
		}
	}
}
