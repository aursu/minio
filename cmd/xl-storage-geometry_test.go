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
	"math"
	"testing"

	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio/internal/config/storageclass"
	"github.com/minio/minio/internal/grid"
)

// Erasure geometry a version must have before anything computes with it.
// A block size of 0 divides by zero in ShardFileSize; a huge one overflows
// the decode buffer slicing in newParallelReader; a negative part size makes
// the expected shard size 0, so checkPart passes a truncated shard. Each
// used to panic, or to defeat the check, on a goroutine with no recover.
// The only block sizes ever written are blockSizeV1 and blockSizeV2.

// geometryCases mutate the raw fields of a stored object version.
var geometryCases = []struct {
	name   string
	mutate func(*xlMetaV2Object)
}{
	{"block size 0", func(j *xlMetaV2Object) { j.ErasureBlockSize = 0 }},
	{"negative block size", func(j *xlMetaV2Object) { j.ErasureBlockSize = -1 }},
	{"block size above blockSizeV1", func(j *xlMetaV2Object) { j.ErasureBlockSize = blockSizeV1 + 1 }},
	{"block size MaxInt64", func(j *xlMetaV2Object) { j.ErasureBlockSize = math.MaxInt64 }},
	{"negative part size", func(j *xlMetaV2Object) { j.PartSizes[0] = -5 }},
	// The purge status turns an object version into fi.Deleted, which
	// FileInfo.IsValid() does not look into. It must not switch the check off.
	{"block size 0 with a purge status", func(j *xlMetaV2Object) {
		j.ErasureBlockSize = 0
		j.MetaSys[VersionPurgeStatusKey] = []byte("PENDING")
	}},
}

// geometryFileInfo is a valid one-part object version.
func geometryFileInfo(size int64) FileInfo {
	fi := newFileInfo("obj", 2, 2)
	fi.Erasure.Index = 1
	fi.VersionID = mustGetUUID()
	fi.ModTime = UTCNow()
	fi.DataDir = mustGetUUID()
	fi.Size = size
	fi.AddObjectPart(1, "", size, size, UTCNow(), nil, nil)
	return fi
}

// poisonedXLMeta returns the xl.meta of fi with mutate applied to the raw
// version, bypassing AddVersion - as a raw write of xl.meta would.
func poisonedXLMeta(t *testing.T, fi FileInfo, mutate func(*xlMetaV2Object)) []byte {
	t.Helper()
	var x xlMetaV2
	if err := x.AddVersion(fi); err != nil {
		t.Fatal(err)
	}
	return poisonXLMeta(t, &x, mutate)
}

func poisonXLMeta(t *testing.T, x *xlMetaV2, mutate func(*xlMetaV2Object)) []byte {
	t.Helper()
	for i := range x.versions {
		ver, err := x.getIdx(i)
		if err != nil {
			t.Fatal(err)
		}
		if ver.Type != ObjectType {
			continue
		}
		if ver.ObjectV2.MetaSys == nil {
			ver.ObjectV2.MetaSys = map[string][]byte{}
		}
		mutate(ver.ObjectV2)
		if err := x.setIdx(i, *ver); err != nil {
			t.Fatal(err)
		}
	}
	buf, err := x.AppendTo(nil)
	if err != nil {
		t.Fatal(err)
	}
	return buf
}

// Writing a version with such geometry fails, so neither WriteMetadata nor
// RenameData stores it.
func TestXLMetaV2AddVersionGeometry(t *testing.T) {
	refused := map[string]func(*FileInfo){
		"block size 0":                 func(fi *FileInfo) { fi.Erasure.BlockSize = 0 },
		"negative block size":          func(fi *FileInfo) { fi.Erasure.BlockSize = -1 },
		"block size above blockSizeV1": func(fi *FileInfo) { fi.Erasure.BlockSize = blockSizeV1 + 1 },
		"block size MaxInt64":          func(fi *FileInfo) { fi.Erasure.BlockSize = math.MaxInt64 },
		"negative part size":           func(fi *FileInfo) { fi.Parts[0].Size = -5 },
	}
	for name, mutate := range refused {
		fi := geometryFileInfo(1 << 20)
		mutate(&fi)
		var x xlMetaV2
		if err := x.AddVersion(fi); err == nil {
			t.Errorf("%s: AddVersion accepted it", name)
		}
	}

	accepted := map[string]func(*FileInfo){
		"blockSizeV2":               func(fi *FileInfo) {},
		"blockSizeV1":               func(fi *FileInfo) { fi.Erasure.BlockSize = blockSizeV1 },
		"empty object":              func(fi *FileInfo) { fi.Size = 0; fi.Parts[0].Size, fi.Parts[0].ActualSize = 0, 0 },
		"no index (as newFileInfo)": func(fi *FileInfo) { fi.Erasure.Index = 0 },
	}
	for name, mutate := range accepted {
		fi := geometryFileInfo(1 << 20)
		mutate(&fi)
		var x xlMetaV2
		if err := x.AddVersion(fi); err != nil {
			t.Errorf("%s: AddVersion refused it: %v", name, err)
		}
	}

	// A delete marker carries no geometry at all.
	var x xlMetaV2
	if err := x.AddVersion(FileInfo{VersionID: mustGetUUID(), ModTime: UTCNow(), Deleted: true}); err != nil {
		t.Errorf("delete marker: AddVersion refused it: %v", err)
	}
}

// Such a version already on disk - written raw, or by an older release - is
// corrupt on every decode path, so the erasure layer counts its drive out
// instead of computing with it.
func TestXLMetaV2DecodeGeometry(t *testing.T) {
	for _, c := range geometryCases {
		t.Run(c.name, func(t *testing.T) {
			buf := poisonedXLMeta(t, geometryFileInfo(1<<20), c.mutate)

			if _, err := getFileInfo(buf, "vol", "obj", "", fileInfoOpts{}); !errors.Is(err, errFileCorrupt) {
				t.Errorf("getFileInfo: %v, want errFileCorrupt", err)
			}
			var x xlMetaV2
			if err := x.Load(buf); err != nil {
				t.Fatal(err)
			}
			for _, allParts := range []bool{true, false} {
				if _, err := x.ToFileInfo("vol", "obj", "", false, allParts); !errors.Is(err, errFileCorrupt) {
					t.Errorf("ToFileInfo(allParts=%v): %v, want errFileCorrupt", allParts, err)
				}
			}
			if _, err := getFileInfoVersions(buf, "vol", "obj", false); !errors.Is(err, errFileCorrupt) {
				t.Errorf("getFileInfoVersions: %v, want errFileCorrupt", err)
			}
		})
	}

	// The same file with legitimate geometry decodes.
	buf := poisonedXLMeta(t, geometryFileInfo(1<<20), func(j *xlMetaV2Object) { j.ErasureBlockSize = blockSizeV1 })
	if _, err := getFileInfo(buf, "vol", "obj", "", fileInfoOpts{}); err != nil {
		t.Errorf("blockSizeV1: %v", err)
	}
}

func TestXLMetaV1Geometry(t *testing.T) {
	v1 := func(bs, partSize int64) *xlMetaV1Object {
		return &xlMetaV1Object{
			Version: xlMetaVersion101,
			Format:  xlMetaFormat,
			Erasure: ErasureInfo{
				Algorithm: erasureAlgorithm, DataBlocks: 2, ParityBlocks: 2, BlockSize: bs,
				Index: 1, Distribution: []int{1, 2, 3, 4},
			},
			Parts: []ObjectPartInfo{{Number: 1, Size: partSize}},
		}
	}
	if !v1(blockSizeV1, 1<<20).valid() {
		t.Error("blockSizeV1: not valid")
	}
	for name, m := range map[string]*xlMetaV1Object{
		"block size 0":        v1(0, 1<<20),
		"block size MaxInt64": v1(math.MaxInt64, 1<<20),
		"negative part size":  v1(blockSizeV1, -5),
	} {
		if m.valid() {
			t.Errorf("%s: valid", name)
		}
	}
}

// CheckParts and VerifyFile compute shard sizes from the caller's FileInfo,
// which is never stored. Through the storage REST client, as a peer sends it.
func TestStorageRESTGeometry(t *testing.T) {
	client := newStorageRESTHTTPServerClient(t)
	ctx := t.Context()

	fi := geometryFileInfo(1 << 20)
	fi.Erasure.BlockSize = 0
	if _, err := client.CheckParts(ctx, "foo", "obj", fi); !errors.Is(err, errFileCorrupt) {
		t.Errorf("CheckParts: %v, want errFileCorrupt", err)
	}
	if _, err := client.VerifyFile(ctx, "foo", "obj", fi); !errors.Is(err, errFileCorrupt) {
		t.Errorf("VerifyFile: %v, want errFileCorrupt", err)
	}
	if err := client.WriteMetadata(ctx, "", "foo", "obj", fi); err == nil {
		t.Errorf("WriteMetadata: accepted block size 0")
	}

	// A legitimate FileInfo still goes through; the part is missing.
	fi = geometryFileInfo(1 << 20)
	if _, err := client.CheckParts(ctx, "foo", "obj", fi); err != nil {
		t.Errorf("CheckParts, valid: %v", err)
	}
	if _, err := client.VerifyFile(ctx, "foo", "obj", fi); err != nil {
		t.Errorf("VerifyFile, valid: %v", err)
	}
}

// A peer can answer ReadVersion with any FileInfo it likes, without writing
// it anywhere; the receiving node checks what it gets.
func TestStorageRESTReadVersionGeometry(t *testing.T) {
	tg, err := grid.SetupTestGrid(2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tg.Cleanup)

	const route = "/geometry"
	answer := geometryFileInfo(1 << 20)
	answer.Erasure.BlockSize = 0
	for _, m := range tg.Managers {
		err := storageReadVersionRPC.Register(m, func(*grid.MSS) (*FileInfo, *grid.RemoteErr) {
			fi := answer
			return &fi, nil
		}, route)
		if err != nil {
			t.Fatal(err)
		}
	}
	conn := tg.Managers[0].Connection(tg.Hosts[1])
	if err := conn.WaitForConnect(t.Context()); err != nil {
		t.Fatal(err)
	}
	client := &storageRESTClient{gridConn: conn.Subroute(route)}
	client.diskID.Store(new(string))

	if _, err := client.ReadVersion(t.Context(), "", "foo", "obj", "", ReadOptions{}); !errors.Is(err, errFileCorrupt) {
		t.Errorf("ReadVersion: %v, want errFileCorrupt", err)
	}

	// A delete marker has no geometry and is passed through.
	answer = FileInfo{Volume: "foo", Name: "obj", VersionID: mustGetUUID(), ModTime: UTCNow(), Deleted: true}
	if _, err := client.ReadVersion(t.Context(), "", "foo", "obj", "", ReadOptions{}); err != nil {
		t.Errorf("ReadVersion, delete marker: %v", err)
	}
}

// The whole path: an object whose xl.meta is poisoned on some or all drives
// of the set. A GET or heal must not take the process down.
func TestErasurePoisonedGeometry(t *testing.T) {
	for _, c := range []struct {
		name     string
		poisoned int
		mutate   func(*xlMetaV2Object)
	}{
		{"block size 0 on all drives", 16, func(j *xlMetaV2Object) { j.ErasureBlockSize = 0 }},
		{"block size MaxInt64 on all drives", 16, func(j *xlMetaV2Object) { j.ErasureBlockSize = math.MaxInt64 }},
		{"block size 0 on 4 drives", 4, func(j *xlMetaV2Object) { j.ErasureBlockSize = 0 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			resetGlobalHealState()
			defer resetGlobalHealState()
			// The parity of 16 drives, whatever a test before set: an
			// ErasureSD test server leaves parity 0, and then 4 poisoned
			// drives are more than the object can lose.
			saveSC := globalStorageClass
			defer func() { globalStorageClass.Update(saveSC) }()
			globalStorageClass.Update(storageclass.Config{Standard: storageclass.StorageClass{Parity: 4}})

			obj, dirs, err := prepareErasure16(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer obj.Shutdown(context.Background())
			defer removeRoots(dirs)

			const bucket, object = "bucket", "object"
			data := bytes.Repeat([]byte("abcdefgh"), 128<<10) // 1 MiB, not inlined
			if err = obj.MakeBucket(ctx, bucket, MakeBucketOptions{}); err != nil {
				t.Fatal(err)
			}
			if _, err = obj.PutObject(ctx, bucket, object, mustGetPutObjReader(t, bytes.NewReader(data), int64(len(data)), "", ""), ObjectOptions{}); err != nil {
				t.Fatal(err)
			}

			disks := obj.(*erasureServerPools).serverPools[0].sets[0].getDisks()
			metaPath := pathJoin(object, xlStorageFormatFile)
			for _, d := range disks[:c.poisoned] {
				buf, err := d.ReadAll(ctx, bucket, metaPath)
				if err != nil {
					t.Fatal(err)
				}
				var x xlMetaV2
				if err := x.Load(buf); err != nil {
					t.Fatal(err)
				}
				if err := d.WriteAll(ctx, bucket, metaPath, poisonXLMeta(t, &x, c.mutate)); err != nil {
					t.Fatal(err)
				}
			}

			gr, err := obj.GetObjectNInfo(ctx, bucket, object, nil, nil, ObjectOptions{})
			var got []byte
			if err == nil {
				got, err = io.ReadAll(gr)
				gr.Close()
			}
			_, herr := obj.HealObject(ctx, bucket, object, "", madmin.HealOpts{ScanMode: madmin.HealDeepScan})

			if c.poisoned == len(disks) {
				// No good copy is left: an error, as for any object whose
				// xl.meta is corrupt on every drive. A plain DELETE reads the
				// metadata first and fails the same way; a forced delete
				// (x-minio-force-delete, mc rm --force) removes it.
				if err == nil {
					t.Errorf("GET: no error")
				}
				if herr == nil {
					t.Errorf("heal: no error")
				}
				if _, err := obj.DeleteObject(ctx, bucket, object, ObjectOptions{DeletePrefix: true}); err != nil {
					t.Errorf("forced DeleteObject: %v", err)
				}
				if _, err := obj.GetObjectInfo(ctx, bucket, object, ObjectOptions{}); !isErrObjectNotFound(err) {
					t.Errorf("after the forced delete: %v, want ObjectNotFound", err)
				}
				return
			}
			// Enough good copies: the object is served, and heal rewrites the
			// poisoned ones.
			if err != nil || !bytes.Equal(got, data) {
				t.Errorf("GET: %d bytes, %v", len(got), err)
			}
			if herr != nil {
				t.Errorf("heal: %v", herr)
			}
			for i, d := range disks[:c.poisoned] {
				fi, err := d.ReadVersion(ctx, "", bucket, object, "", ReadOptions{})
				if err != nil || fi.Erasure.BlockSize != blockSizeV2 {
					t.Errorf("drive %d after heal: block size %d, %v", i, fi.Erasure.BlockSize, err)
				}
			}
		})
	}
}

// The merge of all drives' metadata keeps one drive's copy of each version.
// When that copy is the corrupt one, the version is still named, so that the
// drives with a sound copy are read.
func TestMergedLatestVersionID(t *testing.T) {
	sound := geometryFileInfo(1 << 20)
	var x xlMetaV2
	if err := x.AddVersion(sound); err != nil {
		t.Fatal(err)
	}
	poisonXLMeta(t, &x, func(j *xlMetaV2Object) { j.ErasureBlockSize = 0 })
	got, err := mergedLatestVersionID(&x, "vol", "obj", false)
	if err != nil || got != sound.VersionID {
		t.Errorf("corrupt copy: %q, %v; want %q", got, err, sound.VersionID)
	}

	// The null version.
	null := geometryFileInfo(1 << 20)
	null.VersionID = ""
	x = xlMetaV2{}
	if err := x.AddVersion(null); err != nil {
		t.Fatal(err)
	}
	poisonXLMeta(t, &x, func(j *xlMetaV2Object) { j.ErasureBlockSize = 0 })
	if got, err := mergedLatestVersionID(&x, "vol", "obj", false); err != nil || got != nullVersionID {
		t.Errorf("corrupt null version: %q, %v; want %q", got, err, nullVersionID)
	}

	// A sound copy decodes as before.
	x = xlMetaV2{}
	if err := x.AddVersion(sound); err != nil {
		t.Fatal(err)
	}
	if got, err := mergedLatestVersionID(&x, "vol", "obj", false); err != nil || got != sound.VersionID {
		t.Errorf("sound copy: %q, %v; want %q", got, err, sound.VersionID)
	}
}
