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
	"net/url"
	"strings"
	"testing"

	"github.com/minio/minio/internal/auth"
	"github.com/minio/mux"
)

// A PUT or DELETE of a bucket that names a sub-resource never creates or
// deletes the bucket, whatever the sub-resource and its value (fork note 234).
func TestBucketSubresourceRoutes(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testBucketSubresourceRoutes})
}

func testBucketSubresourceRoutes(obj ObjectLayer, instance, _ string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	// DeleteBucket waits for the replication pool; the test server sets it
	// the same way (initTestServerWithBackend).
	if !globalReplicationPool.IsSet() {
		globalReplicationPool.Set(nil)
	}
	n := 0
	send := func(method, bucket, query string, presign bool) int {
		t.Helper()
		u := getMakeBucketURL("", bucket)
		if query != "" {
			u += "?" + query
		}
		var req *http.Request
		var err error
		if presign {
			if req, err = newTestRequest(method, u, 0, nil); err == nil {
				err = preSignV4(req, cred.AccessKey, cred.SecretKey, 600)
			}
		} else {
			req, err = newTestSignedRequestV4(method, u, 0, nil, cred.AccessKey, cred.SecretKey, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		// The signer rebuilds the query through url.Values, which drops a
		// pair Go does not parse; send such a query as written. The route
		// answers before the signature is checked.
		if _, perr := url.ParseQuery(query); perr != nil {
			req.URL.RawQuery = query
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code
	}
	exists := func(bucket string) bool {
		_, err := obj.GetBucketInfo(ctx, bucket, BucketOptions{})
		return err == nil
	}
	fresh := func() string {
		n++
		bucket := fmt.Sprintf("subres-%d", n)
		if err := obj.MakeBucket(ctx, bucket, MakeBucketOptions{}); err != nil {
			t.Fatal(err)
		}
		return bucket
	}

	// Sub-resources without a DELETE route of their own, the rejected
	// S3 APIs, extra parameters, and values the routes do not match.
	refused := []string{
		"acl", "accelerate", "analytics", "analytics&id=a1", "intelligent-tiering",
		"inventory", "inventory=id1", "location", "logging", "metrics", "metrics&id=m1",
		"notification", "object-lock", "ownershipControls", "policyStatus",
		"publicAccessBlock", "requestPayment", "versioning", "versioning=x",
		"lifecycle=%0A", "policy=%0A", "cors=%0A", "tagging=%0A", "encryption=%0A",
		"unknownparam=1&metrics",
	}
	for _, q := range refused {
		bucket := fresh()
		if code := send(http.MethodDelete, bucket, q, false); code != http.StatusNotImplemented {
			t.Errorf("%s: DELETE ?%s = %d, want %d", instance, q, code, http.StatusNotImplemented)
		}
		if !exists(bucket) {
			t.Errorf("%s: DELETE ?%s deleted the bucket", instance, q)
		}
	}
	// A query Go does not parse is refused before routing
	// (getRequestAuthType): the bucket stays.
	if bucket := fresh(); send(http.MethodDelete, bucket, "metrics;x=1", false) < 300 || !exists(bucket) {
		t.Errorf("%s: DELETE ?metrics;x=1 deleted the bucket or succeeded", instance)
	}
	for _, q := range []string{"metrics", "logging", "publicAccessBlock", "analytics", "lifecycle=%0A", "versioning=%0A"} {
		n++
		bucket := fmt.Sprintf("subres-put-%d", n)
		if code := send(http.MethodPut, bucket, q, false); code != http.StatusNotImplemented {
			t.Errorf("%s: PUT ?%s = %d, want %d", instance, q, code, http.StatusNotImplemented)
		}
		if exists(bucket) {
			t.Errorf("%s: PUT ?%s created the bucket", instance, q)
		}
	}

	// Controls: the served sub-resources keep their handlers; plain,
	// presigned and extra-parameter requests create and delete as before.
	bucket := fresh()
	if code := send(http.MethodDelete, bucket, "lifecycle", false); code != http.StatusNoContent && code != http.StatusOK {
		t.Errorf("%s: DELETE ?lifecycle = %d", instance, code)
	}
	if code := send(http.MethodDelete, bucket, "cors", false); code != http.StatusNotImplemented {
		t.Errorf("%s: DELETE ?cors = %d, want the dummy handler's 501", instance, code)
	}
	if !exists(bucket) {
		t.Errorf("%s: a served sub-resource deleted the bucket", instance)
	}
	for _, c := range []struct {
		query   string
		presign bool
	}{{"", false}, {"", true}, {"unknownparam=1", false}} {
		bucket := fresh()
		if code := send(http.MethodDelete, bucket, c.query, c.presign); code != http.StatusNoContent {
			t.Errorf("%s: DELETE ?%s (presigned %v) = %d, want 204", instance, c.query, c.presign, code)
		}
		if exists(bucket) {
			t.Errorf("%s: DELETE ?%s (presigned %v) kept the bucket", instance, c.query, c.presign)
		}
		n++
		created := fmt.Sprintf("subres-new-%d", n)
		if code := send(http.MethodPut, created, c.query, c.presign); code != http.StatusOK {
			t.Errorf("%s: PUT ?%s (presigned %v) = %d, want 200", instance, c.query, c.presign, code)
		}
		if !exists(created) {
			t.Errorf("%s: PUT ?%s (presigned %v) created no bucket", instance, c.query, c.presign)
		}
	}
}

// Every query key a bucket route matches is a listed bucket sub-resource, so
// a request for it with a value that route does not match cannot reach
// CreateBucket or DeleteBucket (fork note 234).
func TestBucketRouteQueriesAreSubresources(t *testing.T) {
	router := mux.NewRouter().SkipClean(true).UseEncodedPath()
	registerAPIRouter(router)
	seen := 0
	err := router.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		path, err := route.GetPathTemplate()
		if err != nil || strings.Contains(path, "{object") {
			return nil
		}
		queries, err := route.GetQueriesTemplates()
		if err != nil {
			return nil
		}
		for _, q := range queries {
			key, _, _ := strings.Cut(q, "=")
			seen++
			if _, ok := bucketSubresources[key]; !ok {
				t.Errorf("route %s ?%s: %q is not in bucketSubresources", path, q, key)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 40 {
		t.Fatalf("walked %d bucket query templates, want the router's (40 or more)", seen)
	}
}
