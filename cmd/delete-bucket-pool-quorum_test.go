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
	"testing"
)

// deleteVolFailDrive refuses DeleteVol, as a drive whose file system went
// read-only does.
type deleteVolFailDrive struct {
	StorageAPI
	err error
}

func (d deleteVolFailDrive) DeleteVol(context.Context, string, bool) error {
	return d.err
}

// TestDeleteBucketPoolQuorum: on a node with a pool of four drives and a
// pool of eight, a bucket delete that does not reach the write quorum of
// one pool fails, so it never answers success while that pool still has
// the bucket by read quorum; a bucket on the older pool only is deleted;
// a bucket that is nowhere is not found (fork note 262).
func TestDeleteBucketPoolQuorum(t *testing.T) {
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

	// failing replaces two drives of the older pool in the node's drive
	// map with drives that refuse DeleteVol, and returns the undo.
	failing := func(cause error) func() {
		globalLocalDrivesMu.Lock()
		defer globalLocalDrivesMu.Unlock()
		saved := make(map[string]StorageAPI, 2)
		for _, d := range older[2:] {
			key := d.Endpoint().String()
			saved[key] = globalLocalDrivesMap[key]
			globalLocalDrivesMap[key] = deleteVolFailDrive{StorageAPI: d, err: cause}
		}
		return func() {
			globalLocalDrivesMu.Lock()
			defer globalLocalDrivesMu.Unlock()
			for key, d := range saved {
				globalLocalDrivesMap[key] = d
			}
		}
	}

	for _, tc := range []struct {
		bucket string
		cause  error
	}{
		{"b-del-faulty", errFaultyDisk},
		{"b-del-denied", errDiskAccessDenied},
	} {
		bucket, cause := tc.bucket, tc.cause
		t.Run("two drives of the four refuse: "+cause.Error(), func(t *testing.T) {
			if err := makeBucketLocal(ctx, bucket, MakeBucketOptions{}); err != nil {
				t.Fatal(err)
			}
			undo := failing(cause)
			delErr := deleteBucketLocal(ctx, bucket, DeleteBucketOptions{Force: true})
			undo()
			_, infoErr := getBucketInfoLocal(ctx, bucket, BucketOptions{})
			if delErr == nil && infoErr == nil {
				t.Fatalf("deleteBucketLocal(%s) answered success, but the bucket is still found", bucket)
			}
			if delErr == nil {
				t.Fatalf("deleteBucketLocal(%s): success with two of the older pool's four drives refusing, want an error", bucket)
			}
		})
	}

	t.Run("a bucket on the older pool only is deleted", func(t *testing.T) {
		for _, d := range older {
			if err := d.MakeVol(ctx, "b-old"); err != nil {
				t.Fatal(err)
			}
		}
		if err := deleteBucketLocal(ctx, "b-old", DeleteBucketOptions{}); err != nil {
			t.Fatalf("deleteBucketLocal(b-old): %v, want success", err)
		}
		if _, err := getBucketInfoLocal(ctx, "b-old", BucketOptions{}); err == nil {
			t.Fatal("getBucketInfoLocal(b-old): found after the delete")
		}
	})

	t.Run("a bucket that is nowhere", func(t *testing.T) {
		if err := deleteBucketLocal(ctx, "b-none", DeleteBucketOptions{}); !errors.Is(err, errVolumeNotFound) {
			t.Fatalf("deleteBucketLocal(b-none): %v, want %v", err, errVolumeNotFound)
		}
	})

	t.Run("one drive of the eight refuses", func(t *testing.T) {
		if err := makeBucketLocal(ctx, "b-one", MakeBucketOptions{}); err != nil {
			t.Fatal(err)
		}
		newer := z.serverPools[1].sets[0].getDisks()
		key := newer[0].Endpoint().String()
		globalLocalDrivesMu.Lock()
		saved := globalLocalDrivesMap[key]
		globalLocalDrivesMap[key] = deleteVolFailDrive{StorageAPI: newer[0], err: errFaultyDisk}
		globalLocalDrivesMu.Unlock()
		err := deleteBucketLocal(ctx, "b-one", DeleteBucketOptions{})
		globalLocalDrivesMu.Lock()
		globalLocalDrivesMap[key] = saved
		globalLocalDrivesMu.Unlock()
		if err != nil {
			t.Fatalf("deleteBucketLocal(b-one): %v, want success (seven of eight and four of four)", err)
		}
	})
}
