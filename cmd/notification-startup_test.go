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

// The tests below are pgsty/silo's from their PR #435 (Copyright 2026 Feng
// Ruohang and Francesco Defilippo, AGPLv3), commits c60648f22, f81adc655 and
// 57b6407e8, taken with the fix (fork/notes/227-notification-startup.md).

package cmd

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/event"
	xhttp "github.com/minio/minio/internal/http"
)

// metadataCacheLoadBarrier calls onRead once, when the bucket metadata file
// of the bucket under test is read.
type metadataCacheLoadBarrier struct {
	ObjectLayer
	key    string
	onRead func()
	once   sync.Once
}

func (b *metadataCacheLoadBarrier) GetObjectNInfo(ctx context.Context, bucket, key string, rs *HTTPRangeSpec, h http.Header, opts ObjectOptions) (*GetObjectReader, error) {
	r, err := b.ObjectLayer.GetObjectNInfo(ctx, bucket, key, rs, h, opts)
	if bucket == minioMetaBucket && key == b.key {
		b.once.Do(b.onRead)
	}
	return r, err
}

// A GET of the notification configuration while a target is not registered
// leaves the cached rules as they are (fork note 227).
func TestGetNotificationPreservesCachedRules(t *testing.T) {
	defer DetectTestLeak(t)()
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t:         t,
		endpoints: []string{"GetBucketNotification"},
		objAPITest: func(_ ObjectLayer, backend, bucket string, api http.Handler, cred auth.Credentials, t *testing.T) {
			meta, err := globalBucketMetadataSys.Get(bucket)
			if err != nil {
				t.Fatal(err)
			}
			// The bucket metadata is available before the target registers.
			id := event.TargetID{ID: "test", Name: "webhook"}
			arn := id.ToARN("us-west-2")
			q := event.Queue{ARN: arn}
			q.Events = []event.Name{event.ObjectCreatedPut}
			meta.notificationConfig = &event.Config{QueueList: []event.Queue{q}}
			globalBucketMetadataSys.Set(bucket, meta)

			req, err := newTestSignedRequestV4(http.MethodGet, getPutNotificationURL("", bucket), 0, nil, cred.AccessKey, cred.SecretKey, nil)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", backend, rec.Code, rec.Body)
			}

			var response event.Config
			if err := xml.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if len(response.QueueList) != 0 {
				t.Fatalf("%s: returned an unregistered target", backend)
			}

			cached, err := globalBucketMetadataSys.Get(bucket)
			if err != nil {
				t.Fatal(err)
			}
			if queues := cached.notificationConfig.QueueList; len(queues) != 1 || queues[0].ARN != arn {
				t.Fatalf("%s: GET changed cached queues: %+v", backend, queues)
			}
			matches := cached.notificationConfig.ToRulesMap().Match(event.ObjectCreatedPut, "a")
			if _, ok := matches[id]; !ok {
				t.Errorf("%s: GET removed cached rule for %v", backend, id)
			}
		},
	})
}

type startupWebhook struct{ event.Target }

func (startupWebhook) ID() event.TargetID       { return event.TargetID{ID: "test", Name: "webhook"} }
func (startupWebhook) Store() event.TargetStore { return nil }
func (startupWebhook) Save(event.Event) error   { return nil }

// Until the bucket rules are installed, every S3 request that emits an event
// or manages notification rules answers 503 XMinioServerNotInitialized, and
// other requests are served; after the scan a PUT is accepted and emits its
// event (fork note 227).
func TestNotificationStartupAdmission(t *testing.T) {
	defer DetectTestLeak(t)()
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t,
		objAPITest: func(obj ObjectLayer, backend, bucket string, api http.Handler, cred auth.Credentials, t *testing.T) {
			target := startupWebhook{}
			queue := event.Queue{ARN: target.ID().ToARN("")}
			queue.Events = []event.Name{event.ObjectCreatedPut}
			config, err := xml.Marshal(event.Config{QueueList: []event.Queue{queue}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = globalBucketMetadataSys.Update(t.Context(), bucket, bucketNotificationConfig, config); err != nil {
				t.Fatal(err)
			}

			// Restart with a registered target, an empty cache and no send workers.
			oldSys, oldEndpoints, oldNotifier := globalBucketMetadataSys, globalEndpoints, globalEventNotifier
			defer func() {
				globalBucketMetadataSys, globalEndpoints, globalEventNotifier = oldSys, oldEndpoints, oldNotifier
			}()
			globalEndpoints = EndpointServerPools{{SetCount: 1}}
			globalEventNotifier = NewEventNotifier(t.Context())
			if err := globalEventNotifier.targetList.Add(target); err != nil {
				t.Fatal(err)
			}
			sys := NewBucketMetadataSys()
			globalBucketMetadataSys = sys
			sys.loadingNotifications.Store(true)

			check := func(method, path string, headers map[string]string, want int) {
				t.Helper()
				req, err := newTestSignedRequestV4(method, path, 0, nil, cred.AccessKey, cred.SecretKey, headers)
				if err != nil {
					t.Fatal(err)
				}
				// POST policy requests carry their signature in the form.
				if isRequestPostPolicySignatureV4(req) {
					req.Header.Del(xhttp.Authorization)
				}
				rec := httptest.NewRecorder()
				api.ServeHTTP(rec, req)
				if rec.Code != want {
					t.Errorf("%s: %s %s %v: got %d, want %d: %s", backend, method, path, headers, rec.Code, want, rec.Body)
					return
				}
				if want == http.StatusServiceUnavailable {
					// HEAD and GetObjectAttributes report the error in headers.
					code := rec.Header().Get(xMinIOErrCodeHeader)
					if code == "" {
						code = apiErrorCode(t, rec)
					}
					if code != "XMinioServerNotInitialized" {
						t.Errorf("%s: %s %s: unexpected startup error %q", backend, method, path, code)
					}
				}
			}

			b := "/" + bucket
			notification := b + "?notification"
			key := b + "/early"
			check(http.MethodGet, "/", nil, http.StatusOK)
			check(http.MethodHead, b, nil, http.StatusOK)
			check(http.MethodGet, b+"?list-type=2", nil, http.StatusOK)
			check(http.MethodGet, b+"?location", nil, http.StatusOK)
			for _, r := range []struct {
				method, path string
				headers      map[string]string
			}{
				{http.MethodGet, notification, nil},
				{http.MethodPut, notification, nil},
				{http.MethodHead, key, nil},
				{http.MethodGet, key + "?attributes", nil},
				{http.MethodGet, key, nil},
				{http.MethodPut, key, nil},
				{http.MethodDelete, key, nil},
				{http.MethodPut, key, map[string]string{xhttp.AmzCopySource: b + "/src"}},
				{http.MethodPut, key, map[string]string{xhttp.AmzSnowballExtract: "true"}},
				{http.MethodPost, key + "?uploadId=id", nil},
				{http.MethodPost, key + "?select&select-type=2", nil},
				{http.MethodPost, key + "?restore", nil},
				{http.MethodPut, key + "?tagging", nil},
				{http.MethodDelete, key + "?tagging", nil},
				{http.MethodGet, key + "?retention", nil},
				{http.MethodPut, key + "?retention", nil},
				{http.MethodGet, key + "?legal-hold", nil},
				{http.MethodPut, key + "?legal-hold", nil},
				{http.MethodPut, b, nil},
				{http.MethodPost, b, map[string]string{xhttp.ContentType: "multipart/form-data; boundary=test"}},
				{http.MethodPost, b + "?delete", nil},
				{http.MethodDelete, "/missing-bucket", nil},
			} {
				check(r.method, r.path, r.headers, http.StatusServiceUnavailable)
			}

			var blockedDuringScan bool
			layer := &metadataCacheLoadBarrier{
				ObjectLayer: obj,
				key:         pathJoin(bucketMetaPrefix, bucket, bucketMetadataFile),
				onRead:      func() { blockedDuringScan = sys.loadingNotifications.Load() },
			}
			if err := sys.Init(t.Context(), []string{bucket}, layer); err != nil {
				t.Fatal(err)
			}
			if !blockedDuringScan {
				t.Fatal("event requests were admitted before the scan read the bucket rules")
			}
			check(http.MethodGet, notification, nil, http.StatusOK)
			check(http.MethodHead, key, nil, http.StatusNotFound)
			check(http.MethodPut, key, nil, http.StatusOK)
			stats := globalEventNotifier.targetList.Stats()
			if got := stats.CurrentQueuedCalls + stats.TotalEvents; got != 1 {
				t.Errorf("%s: got %d events after retry, want 1", backend, got)
			}
		},
	})
}

// apiErrorCode decodes the S3 error code from an XML error body.
func apiErrorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var e APIErrorResponse
	if err := xml.Unmarshal(rec.Body.Bytes(), &e); err != nil {
		t.Fatalf("decode error response %q: %v", rec.Body.String(), err)
	}
	return e.Code
}
