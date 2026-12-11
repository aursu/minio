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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio/internal/auth"
)

// TestPostPolicyBucketQuota sends PostPolicy uploads, plain and fan-out, to
// a bucket with a hard quota of 1 MiB (fork note 117): over the quota they
// are refused as a PUT is, and nothing is written; within it they succeed.
func TestPostPolicyBucketQuota(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testPostPolicyBucketQuota})
}

func testPostPolicyBucketQuota(obj ObjectLayer, instanceType, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	if _, err := globalBucketMetadataSys.Update(t.Context(), bucket, bucketQuotaConfigFile,
		[]byte(`{"size":1048576,"quotatype":"hard"}`)); err != nil {
		t.Fatal(err)
	}
	defer globalBucketMetadataSys.Delete(t.Context(), bucket, bucketQuotaConfigFile)

	// post sends a PostPolicy upload of data under prefix/upload.txt, with
	// the fan-out list if it is not empty.
	post := func(prefix string, data []byte, list string) *httptest.ResponseRecorder {
		t.Helper()
		now := UTCNow()
		region := globalSite.Region()
		var form map[string]string
		policyDoc := buildGenericPolicy(now, root.AccessKey, region, bucket, prefix, false)
		if list != "" {
			form = map[string]string{"x-minio-fanout-list": list}
			policyDoc = fanOutPolicyDoc(policyDoc, prefix)
		}
		req, err := newPostRequestV4Generic("", bucket, prefix, data,
			root.AccessKey, root.SecretKey, region, now, policyDoc, form, false, false, false)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	written := func(key string) bool {
		_, err := obj.GetObjectInfo(t.Context(), bucket, key, ObjectOptions{})
		return err == nil
	}

	// A plain upload of 2 MiB: over the quota.
	if rec := post("over", bytes.Repeat([]byte("a"), 2<<20), ""); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "XMinioAdminBucketQuotaExceeded") {
		t.Errorf("%s: plain POST over the quota: got %d %.300s, want 400 XMinioAdminBucketQuotaExceeded", instanceType, rec.Code, rec.Body.String())
	}
	if written("over/upload.txt") {
		t.Errorf("%s: plain POST over the quota: the object was written", instanceType)
	}

	// Four fan-out entries of 512 KiB: each within the quota, 2 MiB in all.
	entries := []minio.PutObjectFanOutEntry{{Key: "fanout/1"}, {Key: "fanout/2"}, {Key: "fanout/3"}, {Key: "fanout/4"}}
	if rec := post("fanout", bytes.Repeat([]byte("b"), 512<<10), fanOutTestList(t, entries...)); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "XMinioAdminBucketQuotaExceeded") {
		t.Errorf("%s: fan-out over the quota: got %d %.300s, want 400 XMinioAdminBucketQuotaExceeded", instanceType, rec.Code, rec.Body.String())
	}
	for _, e := range entries {
		if written(e.Key) {
			t.Errorf("%s: fan-out over the quota: %s was written", instanceType, e.Key)
		}
	}

	// Within the quota both succeed.
	if rec := post("small", bytes.Repeat([]byte("c"), 1<<10), ""); rec.Code != http.StatusNoContent {
		t.Errorf("%s: plain POST within the quota: got %d %.300s, want 204", instanceType, rec.Code, rec.Body.String())
	}
	small := []minio.PutObjectFanOutEntry{{Key: "fanout-small/1"}, {Key: "fanout-small/2"}}
	if rec := post("fanout-small", bytes.Repeat([]byte("d"), 1<<10), fanOutTestList(t, small...)); rec.Code != http.StatusOK {
		t.Errorf("%s: fan-out within the quota: got %d %.300s, want 200", instanceType, rec.Code, rec.Body.String())
	}
	for _, e := range small {
		if !written(e.Key) {
			t.Errorf("%s: fan-out within the quota: %s was not written", instanceType, e.Key)
		}
	}
}
