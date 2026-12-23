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
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	"github.com/prometheus/client_golang/prometheus"
)

// A metrics group read before the object layer is up is not cached: the
// first scrape after the layer is up reads again (fork/notes/228-a7-p3.md).
func TestMetricsEmptyReadBeforeObjectLayerNotCached(t *testing.T) {
	globalObjLayerMutex.RLock()
	saved := globalObjectAPI
	globalObjLayerMutex.RUnlock()
	defer setObjectLayer(saved)
	setObjectLayer(nil)

	mg := &MetricsGroupV2{
		cacheInterval:    time.Minute,
		metricsGroupOpts: MetricsGroupOpts{dependGlobalObjectAPI: true},
	}
	mg.RegisterRead(func(context.Context) []MetricV2 {
		return []MetricV2{{Description: getUsageLastScanActivityMD(), Value: 1}}
	})
	if got := mg.Get(); len(got) != 0 {
		t.Fatalf("v2 before the object layer: %d metrics, want 0", len(got))
	}
	setObjectLayer(&erasureServerPools{})
	if got := mg.Get(); len(got) != 1 {
		t.Fatalf("v2 after the object layer is up: %d metrics, want 1 (the empty read was cached)", len(got))
	}

	setObjectLayer(nil)
	if _, err := newDataUsageInfoCache().Get(); !errors.Is(err, errServerNotInitialized) {
		t.Fatalf("v3 data usage before the object layer: err %v, want errServerNotInitialized (an empty value is cached)", err)
	}

	// The object layer is up, but no usage can be read yet, as on a node
	// just started: the empty read is not cached either.
	usage := &MetricsGroupV2{
		cacheInterval:    time.Minute,
		metricsGroupOpts: MetricsGroupOpts{dependGlobalObjectAPI: true},
		retryEmpty:       true,
	}
	var reads int
	usage.RegisterRead(func(context.Context) []MetricV2 {
		if reads++; reads == 1 {
			return nil
		}
		return []MetricV2{{Description: getUsageLastScanActivityMD(), Value: 1}}
	})
	setObjectLayer(&erasureServerPools{})
	if got := usage.Get(); len(got) != 0 {
		t.Fatalf("v2 usage, first read empty: %d metrics, want 0", len(got))
	}
	if got := usage.Get(); len(got) != 1 {
		t.Fatalf("v2 usage after an empty read: %d metrics, want 1 (the empty read was cached)", len(got))
	}
	for _, name := range []string{"getClusterUsageMetrics", "getBucketUsageMetrics"} {
		g := map[string]func(MetricsGroupOpts) *MetricsGroupV2{
			"getClusterUsageMetrics": getClusterUsageMetrics,
			"getBucketUsageMetrics":  getBucketUsageMetrics,
		}[name](MetricsGroupOpts{})
		if !g.retryEmpty {
			t.Errorf("%s: an empty usage read would be cached", name)
		}
	}
}

// With the object layer up and no usage written yet, the v3 data-usage cache
// reports errDataUsageNotReady and stores nothing (fork/notes/228-a7-p3.md).
func TestDataUsageCacheEmptyNotCached(t *testing.T) {
	obj, fsDir, err := prepareFS(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Shutdown(t.Context())
	defer removeRoots([]string{fsDir})
	globalObjLayerMutex.RLock()
	saved := globalObjectAPI
	globalObjLayerMutex.RUnlock()
	defer setObjectLayer(saved)
	setObjectLayer(obj)

	if _, err := newDataUsageInfoCache().Get(); !errors.Is(err, errDataUsageNotReady) {
		t.Fatalf("v3 data usage with none written: err %v, want errDataUsageNotReady (an empty value is cached)", err)
	}
}

// The check after a decommission ignores a listing cache block that a
// listing begun before the start left on the pool, and still finds an
// object (fork/notes/228-a7-p3.md).
func TestCheckAfterDecomIgnoresListingCache(t *testing.T) {
	const bucket = "decom-check"
	b := newDecomNewerBench(t, bucket, "")
	ctx := t.Context()

	// MakeBucket put the bucket's .metadata.bin in one pool; when that is
	// pool 0, the check rightly finds it. Remove it, so pool 0 starts empty.
	_, _ = b.z.serverPools[0].DeleteObject(ctx, minioMetaBucket, pathJoin(bucketMetaPrefix, bucket, bucketMetadataFile), ObjectOptions{})
	if err := b.z.checkAfterDecom(ctx, 0); err != nil {
		t.Fatalf("an empty pool: %v", err)
	}
	block := pathJoin(bucketMetaPrefix, bucket, metacachePrefix, mustGetUUID(), "block-0.s2")
	if _, err := b.z.serverPools[0].PutObject(ctx, minioMetaBucket, block, b.reader("cache"), ObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := b.z.checkAfterDecom(ctx, 0); err != nil {
		t.Fatalf("a listing cache block left on the pool: %v, want nil", err)
	}
	if _, err := b.z.serverPools[0].PutObject(ctx, bucket, "left", b.reader("data"), ObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := b.z.checkAfterDecom(ctx, 0); err == nil {
		t.Fatal("an object left on the pool: no error")
	}
}

// A group created with a member twice stores it once; the site-replication
// comparison of members is two-way (fork/notes/228-a7-p3.md).
func TestGroupMembersOnceAndCompared(t *testing.T) {
	if got := newGroupInfo([]string{"a", "a", "b"}).Members; len(got) != 2 {
		t.Fatalf("newGroupInfo([a a b]).Members = %v, want a and b once", got)
	}
	desc := func(members ...string) madmin.GroupDesc {
		return madmin.GroupDesc{Name: "g", Status: "enabled", Members: members}
	}
	for _, c := range []struct {
		a, b []string
		want bool
	}{
		{[]string{"a", "a"}, []string{"a", "b"}, false},
		{[]string{"a", "b"}, []string{"a", "a"}, false},
		{[]string{"a", "b"}, []string{"b", "a"}, true},
		{[]string{"a", "a"}, []string{"a"}, true},
		{nil, nil, true},
	} {
		if got := isGroupDescEqual(desc(c.a...), desc(c.b...)); got != c.want {
			t.Errorf("isGroupDescEqual(%v, %v) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// The healing metrics read lastHealActivity under the sequence's lock, so
// they do not race with healing (fork/notes/228-a7-p3.md). The check is
// the race detector's: run with -race.
func TestHealMetricsLastActivityNoRace(t *testing.T) {
	saved := globalBackgroundHealState
	defer func() { globalBackgroundHealState = saved }()
	globalBackgroundHealState = newHealState(t.Context(), false)
	seq := newBgHealSequence()
	defer seq.cancelCtx()
	globalBackgroundHealState.Lock()
	globalBackgroundHealState.healSeqMap["race"] = seq
	globalBackgroundHealState.Unlock()

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				seq.countHealed(madmin.HealItemObject)
			}
		}
	})
	ch := make(chan prometheus.Metric, 64)
	wg.Go(func() {
		for range ch {
		}
	})
	for range 200 {
		getMinioHealingMetrics(MetricsGroupOpts{}).Get()
		healingMetricsPrometheus(ch)
	}
	close(stop)
	close(ch)
	wg.Wait()
}
