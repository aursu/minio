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
	"io"
	"sync/atomic"
	"testing"
)

// danglingFailMetaDisk fails WriteMetadata while fail is set.
type danglingFailMetaDisk struct {
	StorageAPI
	fail *atomic.Bool
}

func (d *danglingFailMetaDisk) WriteMetadata(ctx context.Context, origvolume, volume, path string, fi FileInfo) error {
	if d.fail.Load() {
		return errFaultyDisk
	}
	return d.StorageAPI.WriteMetadata(ctx, origvolume, volume, path, fi)
}

// TestDanglingCheckMergedLatest: a versioned self-copy by version ID whose
// metadata write fails on 5 of 16 drives (EC:4) leaves a new version on 11
// drives, at least half but fewer than the read quorum. Reads of the
// latest version may delete that version as dangling, never the one every
// drive holds, whichever drives failed (fork note 270).
func TestDanglingCheckMergedLatest(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failing int
		last    bool // the failing drives are the last of the set, not the first
	}{
		{"first-drives", 5, false},
		{"last-drives", 5, true},
		{"parity-only-control", 4, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			obj, fsDirs, err := prepareErasure16(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer obj.Shutdown(context.Background())
			defer removeRoots(fsDirs)
			z := obj.(*erasureServerPools)
			set := z.serverPools[0].sets[0]
			bucket, object := "bucket", "object"
			if err = obj.MakeBucket(ctx, bucket, MakeBucketOptions{VersioningEnabled: true}); err != nil {
				t.Fatal(err)
			}
			data := bytes.Repeat([]byte("a"), 1<<20)
			opts := ObjectOptions{Versioned: true}
			put, err := obj.PutObject(ctx, bucket, object, mustGetPutObjReader(t, bytes.NewReader(data), int64(len(data)), "", ""), opts)
			if err != nil {
				t.Fatal(err)
			}

			var fail atomic.Bool
			disks := set.getDisks()
			wrapped := make([]StorageAPI, len(disks))
			for i := range disks {
				failing := i < tc.failing
				if tc.last {
					failing = i >= len(disks)-tc.failing
				}
				wrapped[i] = disks[i]
				if failing {
					wrapped[i] = &danglingFailMetaDisk{StorageAPI: disks[i], fail: &fail}
				}
			}
			z.serverPools[0].erasureDisksMu.Lock()
			set.getDisks = func() []StorageAPI { return wrapped }
			z.serverPools[0].erasureDisksMu.Unlock()

			srcInfo, err := obj.GetObjectInfo(ctx, bucket, object, opts)
			if err != nil {
				t.Fatal(err)
			}
			srcInfo.metadataOnly = true
			srcInfo.UserDefined["x-amz-meta-copy"] = "new"
			srcOpts := opts
			srcOpts.VersionID = put.VersionID // as CopyObjectHandler for ?versionId=
			fail.Store(true)
			_, cerr := obj.CopyObject(ctx, bucket, object, bucket, object, srcInfo, srcOpts, ObjectOptions{Versioned: true})
			fail.Store(false)
			if (cerr == nil) != (tc.failing <= 4) {
				t.Fatalf("copy error %v with %d failing drives", cerr, tc.failing)
			}

			// Reads of the latest version, as clients retry them.
			for i := range 3 {
				oi, herr := obj.GetObjectInfo(ctx, bucket, object, opts)
				gr, gerr := obj.GetObjectNInfo(ctx, bucket, object, nil, nil, opts)
				if gerr == nil {
					io.Copy(io.Discard, gr)
					gr.Close()
				}
				t.Logf("read %d: HEAD %s err %v; GET err %v", i+1, oi.VersionID, herr, gerr)
			}

			held := 0
			for _, d := range disks {
				if _, err := d.ReadVersion(ctx, "", bucket, object, put.VersionID, ReadOptions{}); err == nil {
					held++
				}
			}
			if held != len(disks) {
				t.Errorf("version %s on %d of %d drives after the reads, want all", put.VersionID, held, len(disks))
			}
			oi, err := obj.GetObjectInfo(ctx, bucket, object, opts)
			if err != nil {
				t.Fatalf("latest version: %v", err)
			}
			if cerr != nil && oi.VersionID != put.VersionID {
				t.Errorf("latest version %s after a failed copy, want %s", oi.VersionID, put.VersionID)
			}
			gr, err := obj.GetObjectNInfo(ctx, bucket, object, nil, nil, opts)
			if err != nil {
				t.Fatalf("GET latest: %v", err)
			}
			got, err := io.ReadAll(gr)
			gr.Close()
			if err != nil || !bytes.Equal(got, data) {
				t.Errorf("GET latest: %d bytes, err %v; want the %d bytes put", len(got), err, len(data))
			}
		})
	}
}
