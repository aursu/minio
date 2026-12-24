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
	"slices"
	"testing"
)

// TestMultiPoolNodeBuckets: on a node whose drives belong to a pool of four
// and a pool of eight, a bucket on the four drives of the older pool only
// (made before the second pool was added) is listed and found; a directory
// on one drive of the four is not a bucket (fork note 250).
func TestMultiPoolNodeBuckets(t *testing.T) {
	ctx := t.Context()
	fsDirs, err := getRandomDisks(12)
	if err != nil {
		t.Fatal(err)
	}
	defer removeRoots(fsDirs)
	pools := mustGetPoolEndpoints(0, fsDirs[:4]...)
	pools = append(pools, mustGetPoolEndpoints(1, fsDirs[4:]...)...)
	obj, _, err := initObjectLayer(ctx, pools)
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Shutdown(context.Background())

	z := obj.(*erasureServerPools)
	older := z.serverPools[0].sets[0].getDisks()
	for _, d := range older {
		if err := d.MakeVol(ctx, "b-old"); err != nil {
			t.Fatal(err)
		}
	}
	if err := older[0].MakeVol(ctx, "b-stray"); err != nil {
		t.Fatal(err)
	}

	buckets, err := listBucketsLocal(ctx, BucketOptions{})
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(buckets))
	for _, b := range buckets {
		names = append(names, b.Name)
	}
	if !slices.Contains(names, "b-old") {
		t.Errorf("listed %v, want b-old (on the older pool's four drives)", names)
	}
	if slices.Contains(names, "b-stray") {
		t.Errorf("listed %v, want no b-stray (on one drive of four)", names)
	}

	if bi, err := getBucketInfoLocal(ctx, "b-old", BucketOptions{}); err != nil || bi.Name != "b-old" {
		t.Errorf("getBucketInfoLocal(b-old): %+v, %v; want found", bi, err)
	}
	if _, err := getBucketInfoLocal(ctx, "b-stray", BucketOptions{}); err == nil {
		t.Error("getBucketInfoLocal(b-stray): found, want not found")
	}
}
