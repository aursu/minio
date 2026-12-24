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
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
)

// fullDisk is an online drive without free space: it reports none, and
// refuses to create a file.
type fullDisk struct {
	StorageAPI
	inodes bool // out of inodes instead of bytes
}

func (d fullDisk) DiskInfo(ctx context.Context, opts DiskInfoOptions) (DiskInfo, error) {
	info, err := d.StorageAPI.DiskInfo(ctx, opts)
	if err != nil {
		return info, err
	}
	if d.inodes {
		info.FreeInodes, info.UsedInodes = 0, info.UsedInodes+info.FreeInodes+1
	} else {
		info.Used, info.Free = info.Total, 0
	}
	return info, nil
}

func (d fullDisk) CreateFile(context.Context, string, string, string, int64, io.Reader) error {
	return errDiskFull
}

// TestFullDriveWriteQuorum: in a set of four drives (EC:2, write quorum
// 3), one drive out of space or out of inodes no longer refuses writes for
// the set: the object is written to the three others. Two full drives
// leave no write quorum, and the write is refused (fork note 249).
func TestFullDriveWriteQuorum(t *testing.T) {
	for _, inodes := range []bool{false, true} {
		ctx := t.Context()
		obj, fsDirs, err := prepareErasure(ctx, 4)
		if err != nil {
			t.Fatal(err)
		}
		z := obj.(*erasureServerPools)
		set := z.serverPools[0].sets[0]
		healthy := set.getDisks()
		withFull := func(n int) {
			z.serverPools[0].erasureDisksMu.Lock()
			set.getDisks = func() []StorageAPI {
				disks := make([]StorageAPI, len(healthy))
				copy(disks, healthy)
				for i := range disks[:n] {
					disks[i] = fullDisk{StorageAPI: disks[i], inodes: inodes}
				}
				return disks
			}
			z.serverPools[0].erasureDisksMu.Unlock()
		}
		if err = obj.MakeBucket(ctx, "bucket", MakeBucketOptions{}); err != nil {
			t.Fatal(err)
		}
		data := bytes.Repeat([]byte("a"), 1<<20) // not inlined

		withFull(1)
		if _, err = obj.PutObject(ctx, "bucket", "one-full", mustGetPutObjReader(t, bytes.NewReader(data), int64(len(data)), "", ""), ObjectOptions{}); err != nil {
			t.Errorf("inodes %v: one full drive of four: %v, want the write on the three others", inodes, err)
		} else {
			gr, err := obj.GetObjectNInfo(ctx, "bucket", "one-full", nil, http.Header{}, ObjectOptions{})
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(gr)
			gr.Close()
			if err != nil || !bytes.Equal(got, data) {
				t.Errorf("inodes %v: read back %d bytes (%v), want %d", inodes, len(got), err, len(data))
			}
		}

		withFull(2)
		if _, err = obj.PutObject(ctx, "bucket", "two-full", mustGetPutObjReader(t, bytes.NewReader(data), int64(len(data)), "", ""), ObjectOptions{}); !errors.As(err, &StorageFull{}) {
			t.Errorf("inodes %v: two full drives of four: %v, want StorageFull", inodes, err)
		}

		obj.Shutdown(context.Background())
		removeRoots(fsDirs)
	}
}
