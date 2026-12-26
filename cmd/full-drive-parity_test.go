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
	"fmt"
	"testing"
)

// TestFullDriveRaisesParity: in a set of 16 drives (EC:4, write quorum 12),
// four full drives leave the write quorum (fork note 249). The object is
// then written to 12 drives; its parity is raised by one for each full
// drive, as for an offline drive, so it keeps redundancy. Without full
// drives the parity stays 4 (fork note 267).
func TestFullDriveRaisesParity(t *testing.T) {
	for _, inodes := range []bool{false, true} {
		t.Run(fmt.Sprintf("inodes %v", inodes), func(t *testing.T) {
			ctx := t.Context()
			obj, fsDirs, err := prepareErasure16(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer removeRoots(fsDirs)
			defer obj.Shutdown(context.Background())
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
			put := func(name string) ObjectInfo {
				t.Helper()
				oi, err := obj.PutObject(ctx, "bucket", name, mustGetPutObjReader(t, bytes.NewReader(data), int64(len(data)), "", ""), ObjectOptions{})
				if err != nil {
					t.Fatalf("PutObject %s: %v", name, err)
				}
				return oi
			}
			multipart := func(name string) ObjectInfo {
				t.Helper()
				res, err := obj.NewMultipartUpload(ctx, "bucket", name, ObjectOptions{})
				if err != nil {
					t.Fatalf("NewMultipartUpload %s: %v", name, err)
				}
				part, err := obj.PutObjectPart(ctx, "bucket", name, res.UploadID, 1, mustGetPutObjReader(t, bytes.NewReader(data), int64(len(data)), "", ""), ObjectOptions{})
				if err != nil {
					t.Fatalf("PutObjectPart %s: %v", name, err)
				}
				oi, err := obj.CompleteMultipartUpload(ctx, "bucket", name, res.UploadID, []CompletePart{{PartNumber: 1, ETag: part.ETag}}, ObjectOptions{})
				if err != nil {
					t.Fatalf("CompleteMultipartUpload %s: %v", name, err)
				}
				return oi
			}

			for _, c := range []struct {
				full       int
				wantParity int
			}{
				{0, 4},
				{4, 8},
			} {
				withFull(c.full)
				if oi := put(fmt.Sprintf("put-%d-full", c.full)); oi.ParityBlocks != c.wantParity {
					t.Errorf("PUT with %d full drives of 16: parity %d, want %d", c.full, oi.ParityBlocks, c.wantParity)
				}
				if oi := multipart(fmt.Sprintf("mp-%d-full", c.full)); oi.ParityBlocks != c.wantParity {
					t.Errorf("multipart upload with %d full drives of 16: parity %d, want %d", c.full, oi.ParityBlocks, c.wantParity)
				}
			}
		})
	}
}
