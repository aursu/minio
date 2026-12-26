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
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/bucket/bandwidth"
	"github.com/minio/minio/internal/event"
)

// A bucket whose metadata the startup scan could not read gets its
// notification rules when its metadata first enters the cache (fork note
// 261; the defect is pgsty/silo issue #434).

// metadataReadFailOnce fails the first read of one bucket's metadata file.
type metadataReadFailOnce struct {
	ObjectLayer
	key    string
	failed atomic.Bool
}

func (l *metadataReadFailOnce) GetObjectNInfo(ctx context.Context, bucket, key string, rs *HTTPRangeSpec, h http.Header, opts ObjectOptions) (*GetObjectReader, error) {
	if bucket == minioMetaBucket && key == l.key && l.failed.CompareAndSwap(false, true) {
		return nil, errDiskNotFound
	}
	return l.ObjectLayer.GetObjectNInfo(ctx, bucket, key, rs, h, opts)
}

// notifyRestart stores a put rule for the bucket, then gives it an empty
// metadata cache and an event notifier with the rule's target registered,
// as a restart does. It returns the new metadata system and the event count.
func notifyRestart(t *testing.T, bucket string) (*BucketMetadataSys, func() int64) {
	t.Helper()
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

	oldSys, oldEndpoints, oldNotifier := globalBucketMetadataSys, globalEndpoints, globalEventNotifier
	t.Cleanup(func() {
		globalBucketMetadataSys, globalEndpoints, globalEventNotifier = oldSys, oldEndpoints, oldNotifier
	})
	globalEndpoints = EndpointServerPools{{SetCount: 1}}
	globalEventNotifier = NewEventNotifier(t.Context())
	if err := globalEventNotifier.targetList.Add(target); err != nil {
		t.Fatal(err)
	}
	sys := NewBucketMetadataSys()
	globalBucketMetadataSys = sys
	sys.loadingNotifications.Store(true)
	return sys, func() int64 {
		stats := globalEventNotifier.targetList.Stats()
		return stats.CurrentQueuedCalls + stats.TotalEvents
	}
}

func TestNotificationRulesAfterFailedStartupRead(t *testing.T) {
	defer DetectTestLeak(t)()
	for _, first := range []string{"PUT", "GET ?notification"} {
		t.Run(first, func(t *testing.T) {
			ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
				t: t,
				objAPITest: func(obj ObjectLayer, backend, bucket string, api http.Handler, cred auth.Credentials, t *testing.T) {
					sys, events := notifyRestart(t, bucket)
					layer := &metadataReadFailOnce{ObjectLayer: obj, key: pathJoin(bucketMetaPrefix, bucket, bucketMetadataFile)}
					if err := sys.Init(t.Context(), []string{bucket}, layer); err != nil {
						t.Fatal(err)
					}
					if !layer.failed.Load() {
						t.Fatal("the startup scan did not read the bucket metadata")
					}

					do := func(method, path string) {
						t.Helper()
						req, err := newTestSignedRequestV4(method, path, 0, nil, cred.AccessKey, cred.SecretKey, nil)
						if err != nil {
							t.Fatal(err)
						}
						rec := httptest.NewRecorder()
						api.ServeHTTP(rec, req)
						if rec.Code != http.StatusOK {
							t.Fatalf("%s: %s %s: %d %s", backend, method, path, rec.Code, rec.Body)
						}
					}
					if first != "PUT" {
						do(http.MethodGet, "/"+bucket+"?notification")
					}
					for _, key := range []string{"a", "b", "c"} {
						do(http.MethodPut, "/"+bucket+"/"+key)
					}
					if got := events(); got != 3 {
						t.Errorf("%s: %d events for 3 PUTs after a failed startup read, want 3", backend, got)
					}
				},
			})
		})
	}
}

// The replication targets of such a bucket are loaded the same way.
func TestReplicationTargetsAfterFailedStartupRead(t *testing.T) {
	defer DetectTestLeak(t)()
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t,
		objAPITest: func(obj ObjectLayer, backend, bucket string, _ http.Handler, _ auth.Credentials, t *testing.T) {
			const arn = "arn:minio:replication::target-id:target-bucket"
			targets, err := json.Marshal(madmin.BucketTargets{Targets: []madmin.BucketTarget{{
				SourceBucket: bucket,
				Endpoint:     "127.0.0.1:9",
				Credentials:  &madmin.Credentials{AccessKey: "target-user", SecretKey: "target-secret"},
				TargetBucket: "target-bucket",
				Arn:          arn,
				Type:         madmin.ReplicationService,
			}}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = globalBucketMetadataSys.Update(t.Context(), bucket, bucketTargetsFile, targets); err != nil {
				t.Fatal(err)
			}
			sys, _ := notifyRestart(t, bucket)
			oldTargets, oldMonitor := globalBucketTargetSys, globalBucketMonitor
			defer func() { globalBucketTargetSys, globalBucketMonitor = oldTargets, oldMonitor }()
			globalBucketTargetSys = &BucketTargetSys{
				arnRemotesMap: map[string]arnTarget{},
				targetsMap:    map[string][]madmin.BucketTarget{},
				arnErrsMap:    map[string]arnErrs{},
				hc:            map[string]epHealth{},
			}
			globalBucketMonitor = bandwidth.NewMonitor(t.Context(), 1)

			layer := &metadataReadFailOnce{ObjectLayer: obj, key: pathJoin(bucketMetaPrefix, bucket, bucketMetadataFile)}
			if err := sys.Init(t.Context(), []string{bucket}, layer); err != nil {
				t.Fatal(err)
			}
			if !layer.failed.Load() {
				t.Fatal("the startup scan did not read the bucket metadata")
			}
			// The first request that reads the bucket's configuration.
			if _, _, err := sys.GetConfig(t.Context(), bucket); err != nil {
				t.Fatal(err)
			}
			globalBucketTargetSys.RLock()
			loaded := globalBucketTargetSys.targetsMap[bucket]
			_, client := globalBucketTargetSys.arnRemotesMap[arn]
			globalBucketTargetSys.RUnlock()
			if len(loaded) != 1 || !client {
				t.Errorf("%s: replication target not loaded after a failed startup read: %d targets, client %v", backend, len(loaded), client)
			}
		},
	})
}

// slowMetadataRead calls during once, while the first read of one bucket's
// metadata file is in progress.
type slowMetadataRead struct {
	ObjectLayer
	key    string
	during func()
	done   atomic.Bool
}

func (l *slowMetadataRead) GetObjectNInfo(ctx context.Context, bucket, key string, rs *HTTPRangeSpec, h http.Header, opts ObjectOptions) (*GetObjectReader, error) {
	r, err := l.ObjectLayer.GetObjectNInfo(ctx, bucket, key, rs, h, opts)
	if bucket == minioMetaBucket && key == l.key && l.done.CompareAndSwap(false, true) {
		l.during()
	}
	return r, err
}

// A load that read the metadata before a newer entry was stored does not
// replace that entry or its rules (fork note 261).
func TestBucketMetadataLoadKeepsNewerEntry(t *testing.T) {
	defer DetectTestLeak(t)()
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t,
		objAPITest: func(obj ObjectLayer, backend, bucket string, _ http.Handler, _ auth.Credentials, t *testing.T) {
			sys, _ := notifyRestart(t, bucket)
			sys.Lock()
			sys.initialized = true
			sys.Unlock()
			sys.loadingNotifications.Store(false)

			// While GetConfig reads the stored put rule, the rule is removed:
			// a newer entry without rules enters the cache.
			newer := newBucketMetadata(bucket)
			newer.notificationConfig = &event.Config{}
			newer.NotificationConfigUpdatedAt = time.Now().Add(time.Hour)
			layer := &slowMetadataRead{
				ObjectLayer: obj,
				key:         pathJoin(bucketMetaPrefix, bucket, bucketMetadataFile),
				during: func() {
					sys.Set(bucket, newer)
					globalEventNotifier.set(bucket, newer)
				},
			}
			oldLayer := newObjectLayerFn()
			setObjectLayer(layer)
			defer setObjectLayer(oldLayer)

			meta, _, err := sys.GetConfig(t.Context(), bucket)
			if err != nil {
				t.Fatal(err)
			}
			if !layer.done.Load() {
				t.Fatal("GetConfig did not read the bucket metadata")
			}
			if !meta.NotificationConfigUpdatedAt.Equal(newer.NotificationConfigUpdatedAt) {
				t.Errorf("%s: GetConfig returned the older metadata", backend)
			}
			cached, err := sys.Get(bucket)
			if err != nil {
				t.Fatal(err)
			}
			if !cached.NotificationConfigUpdatedAt.Equal(newer.NotificationConfigUpdatedAt) {
				t.Errorf("%s: the older metadata replaced the newer cache entry", backend)
			}
			globalEventNotifier.RLock()
			rules := globalEventNotifier.bucketRulesMap[bucket]
			globalEventNotifier.RUnlock()
			if len(rules.Match(event.ObjectCreatedPut, "a")) != 0 {
				t.Errorf("%s: the removed put rule was installed again", backend)
			}
		},
	})
}
