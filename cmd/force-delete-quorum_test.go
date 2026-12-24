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
	"errors"
	"testing"
)

// TestForceDeletePrefixWriteQuorum: a force delete of a prefix (the
// x-minio-force-delete header) that a set cannot do with write quorum
// fails with the quorum error, and the objects stay; with every drive
// answering it deletes them (fork note 244).
func TestForceDeletePrefixWriteQuorum(t *testing.T) {
	ctx := t.Context()
	obj, fsDirs, err := prepareErasure(ctx, 4) // EC:2, as the M3 stand
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Shutdown(t.Context())
	defer removeRoots(fsDirs)

	const bucket = "bucket"
	if err = obj.MakeBucket(ctx, bucket, MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	names := []string{"dir/a", "dir/b"}
	for _, name := range names {
		if _, err = obj.PutObject(ctx, bucket, name, mustGetPutObjReader(t, bytes.NewReader([]byte("abcd")), 4, "", ""), ObjectOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	force := ObjectOptions{DeletePrefix: true} // what delOpts sets for the header

	// Two of the four drives fail every delete: two answer, the delete's
	// write quorum is three; the two that keep the objects are a read
	// quorum.
	z := obj.(*erasureServerPools)
	set := z.serverPools[0].sets[0]
	healthy := set.getDisks()
	z.serverPools[0].erasureDisksMu.Lock()
	set.getDisks = func() []StorageAPI {
		disks := make([]StorageAPI, len(healthy))
		copy(disks, healthy)
		for i := range disks[:2] {
			disks[i] = newNaughtyDisk(disks[i], nil, errFaultyDisk)
		}
		return disks
	}
	z.serverPools[0].erasureDisksMu.Unlock()

	_, err = obj.DeleteObject(ctx, bucket, "dir/", force)
	if !errors.As(err, &InsufficientWriteQuorum{}) {
		t.Fatalf("force delete without write quorum: %v, want InsufficientWriteQuorum", err)
	}

	z.serverPools[0].erasureDisksMu.Lock()
	set.getDisks = func() []StorageAPI { return healthy }
	z.serverPools[0].erasureDisksMu.Unlock()
	for _, name := range names {
		if _, err = obj.GetObjectInfo(ctx, bucket, name, ObjectOptions{}); err != nil {
			t.Fatalf("%s after the refused force delete: %v, want it still there", name, err)
		}
	}

	if _, err = obj.DeleteObject(ctx, bucket, "dir/", force); err != nil {
		t.Fatalf("force delete with every drive: %v", err)
	}
	for _, name := range names {
		if _, err = obj.GetObjectInfo(ctx, bucket, name, ObjectOptions{}); !isErrObjectNotFound(err) {
			t.Fatalf("%s after the force delete: %v, want ObjectNotFound", name, err)
		}
	}
}

// TestForceDeletePrefixOneSetWithoutQuorum: one set of two without write
// quorum fails the force delete, though the other deleted its part (fork
// note 244).
func TestForceDeletePrefixOneSetWithoutQuorum(t *testing.T) {
	ctx := t.Context()
	obj, fsDirs, err := prepareErasure(ctx, 32)
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Shutdown(t.Context())
	defer removeRoots(fsDirs)

	z := obj.(*erasureServerPools)
	if n := len(z.serverPools[0].sets); n != 2 {
		t.Fatalf("%d sets, want 2", n)
	}
	const bucket = "bucket"
	if err = obj.MakeBucket(ctx, bucket, MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = obj.PutObject(ctx, bucket, "dir/a", mustGetPutObjReader(t, bytes.NewReader([]byte("abcd")), 4, "", ""), ObjectOptions{}); err != nil {
		t.Fatal(err)
	}

	// The second set: eight of its sixteen drives fail every delete; the
	// delete's write quorum is nine.
	set := z.serverPools[0].sets[1]
	healthy := set.getDisks()
	z.serverPools[0].erasureDisksMu.Lock()
	set.getDisks = func() []StorageAPI {
		disks := make([]StorageAPI, len(healthy))
		copy(disks, healthy)
		for i := range disks[:8] {
			disks[i] = newNaughtyDisk(disks[i], nil, errFaultyDisk)
		}
		return disks
	}
	z.serverPools[0].erasureDisksMu.Unlock()

	if _, err = obj.DeleteObject(ctx, bucket, "dir/", ObjectOptions{DeletePrefix: true}); !errors.As(err, &InsufficientWriteQuorum{}) {
		t.Fatalf("force delete, one set without write quorum: %v, want InsufficientWriteQuorum", err)
	}
}
