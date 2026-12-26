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
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/minio/minio/internal/auth"
)

// TestBucketMetadataMissingBucketNotCached: anonymous requests naming
// buckets that do not exist leave no entry in the bucket metadata cache and
// are answered as before; a bucket that exists still enters the cache on
// its first request (fork note 264).
func TestBucketMetadataMissingBucketNotCached(t *testing.T) {
	defer DetectTestLeak(t)()
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t,
		objAPITest: func(obj ObjectLayer, backend, bucket string, api http.Handler, cred auth.Credentials, t *testing.T) {
			oldSys, oldEndpoints := globalBucketMetadataSys, globalEndpoints
			t.Cleanup(func() { globalBucketMetadataSys, globalEndpoints = oldSys, oldEndpoints })
			globalEndpoints = EndpointServerPools{{SetCount: 1}}
			sys := NewBucketMetadataSys()
			globalBucketMetadataSys = sys
			if err := sys.Init(t.Context(), nil, obj); err != nil {
				t.Fatal(err)
			}

			anonymousGet := func(path string) int {
				t.Helper()
				req, err := http.NewRequest(http.MethodGet, path, nil)
				if err != nil {
					t.Fatal(err)
				}
				rec := httptest.NewRecorder()
				api.ServeHTTP(rec, req)
				return rec.Code
			}
			cached := func(name string) bool {
				sys.RLock()
				defer sys.RUnlock()
				_, ok := sys.metadataMap[name]
				return ok
			}

			// As before: 403, the bucket has no policy that allows the
			// anonymous GET.
			codes := make(map[int]int)
			var inCache []string
			const names = 64
			for i := range names {
				name := fmt.Sprintf("p-missing-%03d", i)
				codes[anonymousGet("/"+name+"/object")]++
				if cached(name) {
					inCache = append(inCache, name)
				}
			}
			if codes[http.StatusForbidden] != names {
				t.Fatalf("%s: answers %v, want %d of 403", backend, codes, names)
			}
			if len(inCache) > 0 {
				t.Fatalf("%s: %d of %d buckets that do not exist are in the metadata cache", backend, len(inCache), names)
			}

			anonymousGet("/" + bucket + "/object")
			if !cached(bucket) {
				t.Fatalf("%s: bucket %s exists but did not enter the metadata cache", backend, bucket)
			}

			// A bucket that exists without a metadata file (as one made
			// before 2020 and never migrated) is cached too.
			const bare = "p-bare"
			if err := obj.MakeBucket(t.Context(), bare, MakeBucketOptions{}); err != nil {
				t.Fatal(err)
			}
			if err := deleteConfig(t.Context(), obj, pathJoin(bucketMetaPrefix, bare, bucketMetadataFile)); err != nil {
				t.Fatal(err)
			}
			sys.Lock()
			delete(sys.metadataMap, bare)
			sys.Unlock()
			anonymousGet("/" + bare + "/object")
			if !cached(bare) {
				t.Fatalf("%s: bucket %s exists without a metadata file but did not enter the metadata cache", backend, bare)
			}
		},
		endpoints: []string{"GetObject"},
	})
}
