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
	"encoding/binary"
	"runtime"
	"testing"

	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio/internal/dsync"
	"github.com/tinylib/msgp/msgp"
)

// The msgpack decoders allocate as the data arrives, not by the size a
// header claims (fork/notes/93-msgp-bounded-allocations.md). That comes
// from the fork of tinylib/msgp the go.mod replace points to: without it,
// go generate and every other test still pass. These messages claim 2^20
// elements or a 64 MiB string and hold none of it; a decode may allocate
// claimBudget at most. The decoders of master allocate 8 MiB to 612 MiB
// for them.
const (
	claimElements = 1 << 20
	claimLength   = 64 << 20
	claimBudget   = 4 << 20
)

// msgpValue is a generated type.
type msgpValue interface {
	msgp.Unmarshaler
	msgp.Decodable
}

// claimMessage encodes one, which holds one element where two holds two,
// up to that element's header, and puts a header claiming size of the
// same kind (0xdd array, 0xdf map, 0xdb string) in its place.
func claimMessage(t *testing.T, one, two msgp.Marshaler, kind byte, size uint32) []byte {
	t.Helper()
	a, err := one.MarshalMsg(nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := two.MarshalMsg(nil)
	if err != nil {
		t.Fatal(err)
	}
	at := 0
	for at < len(a) && at < len(b) && a[at] == b[at] {
		at++
	}
	if at == len(a) || at == len(b) {
		t.Fatal("the two encodings do not differ")
	}
	return binary.BigEndian.AppendUint32(append(bytes.Clone(a[:at]), kind), size)
}

// allocated returns the bytes decode allocates.
func allocated(decode func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	decode()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestMsgpClaims(t *testing.T) {
	str := func(s string) map[string]string { return map[string]string{s: s} }
	cases := []struct {
		name   string
		msg    []byte
		newV   func() msgpValue
		stream bool // DecodeMsg only: UnmarshalMsg reads strings in place
	}{
		{
			name: "xl.meta object, PartNumbers",
			msg:  claimMessage(t, &xlMetaV2Object{PartNumbers: []int{1}}, &xlMetaV2Object{PartNumbers: []int{1, 2}}, 0xdd, claimElements),
			newV: func() msgpValue { return &xlMetaV2Object{} },
		},
		{
			name: "xl.meta object, MetaUser",
			msg:  claimMessage(t, &xlMetaV2Object{MetaUser: str("a")}, &xlMetaV2Object{MetaUser: map[string]string{"a": "a", "b": "b"}}, 0xdf, claimElements),
			newV: func() msgpValue { return &xlMetaV2Object{} },
		},
		{
			name: "FileInfoVersions, Versions",
			msg:  claimMessage(t, &FileInfoVersions{Versions: make([]FileInfo, 1)}, &FileInfoVersions{Versions: make([]FileInfo, 2)}, 0xdd, claimElements),
			newV: func() msgpValue { return &FileInfoVersions{} },
		},
		{
			name: "FileInfo, Metadata",
			msg:  claimMessage(t, &FileInfo{Metadata: str("a")}, &FileInfo{Metadata: map[string]string{"a": "a", "b": "b"}}, 0xdf, claimElements),
			newV: func() msgpValue { return &FileInfo{} },
		},
		{
			name:   "FileInfo, Name",
			msg:    claimMessage(t, &FileInfo{Name: "a"}, &FileInfo{Name: "ab"}, 0xdb, claimLength),
			newV:   func() msgpValue { return &FileInfo{} },
			stream: true,
		},
		{
			name: "DeleteBulkReq, Paths",
			msg:  claimMessage(t, &DeleteBulkReq{Paths: []string{"a"}}, &DeleteBulkReq{Paths: []string{"a", "b"}}, 0xdd, claimElements),
			newV: func() msgpValue { return &DeleteBulkReq{} },
		},
		{
			name:   "DeleteBulkReq, a field name",
			msg:    binary.BigEndian.AppendUint32([]byte{0x81, 0xdb}, claimLength),
			newV:   func() msgpValue { return &DeleteBulkReq{} },
			stream: true,
		},
		{
			name: "BucketReplicationStats, Failed.ErrCounts (madmin-go)",
			msg: claimMessage(t,
				&BucketReplicationStats{Failed: madmin.TimedErrStats{ErrCounts: map[string]int{"a": 1}}},
				&BucketReplicationStats{Failed: madmin.TimedErrStats{ErrCounts: map[string]int{"a": 1, "b": 1}}},
				0xdf, claimElements),
			newV: func() msgpValue { return &BucketReplicationStats{} },
		},
		{
			name: "dsync LockArgs, Resources",
			msg:  claimMessage(t, &dsync.LockArgs{Resources: []string{"a"}}, &dsync.LockArgs{Resources: []string{"a", "b"}}, 0xdd, claimElements),
			newV: func() msgpValue { return &dsync.LockArgs{} },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var err error
			n := allocated(func() { err = c.newV().DecodeMsg(msgp.NewReader(bytes.NewReader(c.msg))) })
			if err == nil {
				t.Error("DecodeMsg: no error")
			}
			if n > claimBudget {
				t.Errorf("DecodeMsg allocated %d bytes for a message of %d", n, len(c.msg))
			}
			if c.stream {
				return
			}
			n = allocated(func() { _, err = c.newV().UnmarshalMsg(c.msg) })
			if err == nil {
				t.Error("UnmarshalMsg: no error")
			}
			if n > claimBudget {
				t.Errorf("UnmarshalMsg allocated %d bytes for a message of %d", n, len(c.msg))
			}
		})
	}
}
