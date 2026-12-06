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
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/klauspost/compress/s2"
	"github.com/tinylib/msgp/msgp"
)

// The decoders written by hand in cmd reserve no more than the data can
// hold for a count they read from it (fork/notes/98-msgp-hand-decoders.md).
// Each message claims 2^20 entries and holds none; a decode may allocate
// claimBudget at most (msgp-claims_test.go).
func TestMsgpHandDecoderClaims(t *testing.T) {
	map32 := func(prefix []byte) []byte { return binary.BigEndian.AppendUint32(append(prefix, 0xdf), claimElements) }
	array32 := func(prefix []byte) []byte { return binary.BigEndian.AppendUint32(append(prefix, 0xdd), claimElements) }

	// xl.meta of the legacy format: a map whose Versions claims 2^20.
	legacy := append([]byte("XL2 1   "), 0x81)
	legacy = array32(msgp.AppendString(legacy, "Versions"))

	// The indexed header: header and meta versions, then the count.
	indexed := msgp.AppendInt(msgp.AppendUint8(msgp.AppendUint8(nil, xlHeaderVersion), xlMetaVersion), claimElements)

	// The same counts over 1 MiB that does not decode (0xc1 is never used
	// in msgpack): the length checks pass, the first version fails
	// (fork/notes/100-xlmeta-versions-growth.md).
	junk := bytes.Repeat([]byte{0xc1}, 1<<20)
	legacyJunk := append(bytes.Clone(legacy), junk...)
	indexedJunk := append(msgp.AppendInt(msgp.AppendUint8(msgp.AppendUint8(nil, xlHeaderVersion), xlMetaVersion), len(junk)/4), junk...)

	// Real versions of the smallest kind fill half of the buffer, junk the
	// rest: the count, a version per four bytes, is not reserved for.
	half := append(appendIndexedV1(nil, len(junk)/2/xlIndexedVersionMin), junk[:len(junk)/2]...)
	indexedHalf := append(msgp.AppendInt(msgp.AppendUint8(msgp.AppendUint8(nil, 1), xlMetaVersion), len(half)/4), half...)

	// Legacy versions that decode, one byte each (empty maps), two more
	// than the reserve holds, then junk up to the declared count: the
	// growth past the reserve follows the versions decoded, not the count.
	prefixLen := claimElements/xlLegacyVersionHint + 2
	legacyPrefix := append(bytes.Clone(legacy), bytes.Repeat([]byte{0x80}, prefixLen)...)
	legacyPrefix = append(legacyPrefix, bytes.Repeat([]byte{0xc1}, claimElements-prefixLen)...)

	inline := func() xlMetaInlineData { return xlMetaInlineData(map32([]byte{xlMetaInlineDataVer})) }

	cases := []struct {
		name   string
		decode func() error
	}{
		{"xl.meta, legacy, Versions", func() error { var x xlMetaV2; return x.loadLegacy(legacy) }},
		{"xl.meta, indexed, the version count", func() error { var x xlMetaV2; return x.loadIndexed(indexed, nil) }},
		{"xl.meta, legacy, Versions over junk", func() error { var x xlMetaV2; return x.loadLegacy(legacyJunk) }},
		{"xl.meta, indexed, the version count over junk", func() error { var x xlMetaV2; return x.loadIndexed(indexedJunk, nil) }},
		{"xl.meta, indexed, smallest versions then junk", func() error { var x xlMetaV2; return x.loadIndexed(indexedHalf, nil) }},
		{"xl.meta, legacy, decodable versions then junk", func() error { var x xlMetaV2; return x.loadLegacy(legacyPrefix) }},
		{"xl.meta, indexed, ListVersions over junk", func() error { _, err := xlMetaBuf(indexedJunk).ListVersions("", "", false); return err }},
		{"metacache stream, forwardTo, a name of 4 GiB", func() error { return metacacheForwardTo(t, 0xfffffeff) }},
		{"inline data, list", func() error { _, err := inline().list(); return err }},
		{"inline data, repair", func() error { x := inline(); x.repair(); return nil }},
		{"inline data, replace", func() error { x := inline(); x.replace("k", []byte("v")); return nil }},
		{"inline data, rename", func() error { x := inline(); x.rename("k", "n"); return nil }},
		{"inline data, remove", func() error { x := inline(); x.remove("k"); return nil }},
		{"dataUsageHashMap, DecodeMsg", func() error {
			var m dataUsageHashMap
			return m.DecodeMsg(msgp.NewReader(bytes.NewReader(array32(nil)))) // a set, encoded as an array
		}},
		{"dataUsageHashMap, UnmarshalMsg", func() error { var m dataUsageHashMap; _, err := m.UnmarshalMsg(array32(nil)); return err }},
	}
	budgets := map[string]uint64{
		// The reserve (1/32 of the bytes, 56 each: 1.75x) and one doubling
		// past it (3.5x) for the versions that did decode.
		"xl.meta, legacy, decodable versions then junk": 2 * claimBudget,
	}
	for _, c := range cases {
		var err error
		budget, ok := budgets[c.name]
		if !ok {
			budget = claimBudget
		}
		if n := allocated(func() { err = c.decode() }); n > budget {
			t.Errorf("%s: allocated %d bytes (error %v)", c.name, n, err)
		}
	}
	if _, _, _, _, err := decodeXLHeaders(indexed); err == nil {
		t.Error("decodeXLHeaders took 2^20 versions in 0 bytes")
	}
}

// metacacheForwardTo runs forwardTo on a metacache stream whose first
// entry declares a name of size bytes and holds none.
func metacacheForwardTo(t *testing.T, size uint32) error {
	t.Helper()
	raw := binary.BigEndian.AppendUint32([]byte{metacacheStreamVersion, 0xc3, 0xdb}, size)
	var buf bytes.Buffer
	w := s2.NewWriter(&buf)
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := newMetacacheReader(&buf)
	defer r.Close()
	return r.forwardTo("x")
}

// A name length the stream declares near 2^32 overflowed the reserve
// (sz+256 in uint32) and made the reader slice past it.
func TestMetacacheForwardToNameLength(t *testing.T) {
	for _, size := range []uint32{0xffffffff, 0xffffff00, 0xfffffeff, 1 << 31} {
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("name of %d bytes: panic %v", size, p)
				}
			}()
			if err := metacacheForwardTo(t, size); err == nil {
				t.Errorf("name of %d bytes in an empty stream: no error", size)
			}
		}()
	}
}

// xlMetaV2.ListVersions makes a FileInfo, 584 bytes, per version: legacy
// versions of one byte that do not convert must not make it reserve for
// all of them first.
func TestXLMetaListVersionsReserve(t *testing.T) {
	const n = 1 << 16
	b := append([]byte("XL2 1   "), 0x81)
	b = msgp.AppendArrayHeader(msgp.AppendString(b, "Versions"), n)
	b = append(b, bytes.Repeat([]byte{0x80}, n)...)
	var x xlMetaV2
	if err := x.loadLegacy(b); err != nil {
		t.Fatal(err)
	}
	if len(x.versions) != n {
		t.Fatalf("loaded %d versions, want %d", len(x.versions), n)
	}
	var err error
	if a := allocated(func() { _, err = x.ListVersions("", "", false) }); a > claimBudget {
		t.Errorf("ListVersions allocated %d bytes (error %v)", a, err)
	}
	if err == nil {
		t.Error("empty legacy versions listed without an error")
	}
}

// ListVersions reserves at most xlListVersionsHint and doubles past it:
// objects with more versions than that list all of them, newest first, in
// both forms.
func TestXLMetaListVersionsGrowth(t *testing.T) {
	for _, n := range []int{xlListVersionsHint, xlListVersionsHint + 1, 3000} {
		var src xlMetaV2
		ids := make([]string, n)
		for i := range n {
			id := uuid.New()
			ids[i] = id.String()
			v := xlMetaV2Version{
				Type:             DeleteType,
				DeleteMarker:     &xlMetaV2DeleteMarker{VersionID: id, ModTime: time.Unix(0, int64(n-i)).UnixNano()},
				WrittenByVersion: globalVersionUnix,
			}
			meta, err := v.MarshalMsg(nil)
			if err != nil {
				t.Fatal(err)
			}
			src.versions = append(src.versions, xlMetaV2ShallowVersion{header: v.header(), meta: meta})
		}
		src.metaV = xlMetaVersion
		raw, err := src.AppendTo(nil)
		if err != nil {
			t.Fatal(err)
		}
		buf, _, err := isIndexedMetaV2(raw)
		if err != nil {
			t.Fatal(err)
		}
		var x xlMetaV2
		if err = x.Load(raw); err != nil {
			t.Fatal(err)
		}
		for name, list := range map[string]func() ([]FileInfo, error){
			"xlMetaBuf": func() ([]FileInfo, error) { return buf.ListVersions("bucket", "object", false) },
			"xlMetaV2":  func() ([]FileInfo, error) { return x.ListVersions("bucket", "object", false) },
		} {
			fis, err := list()
			if err != nil {
				t.Fatalf("%s, %d versions: %v", name, n, err)
			}
			if len(fis) != n {
				t.Fatalf("%s: listed %d of %d versions", name, len(fis), n)
			}
			for i, fi := range fis {
				if fi.VersionID != ids[i] {
					t.Fatalf("%s, %d versions: version %d is %s, want %s", name, n, i, fi.VersionID, ids[i])
				}
			}
		}
	}
}

// appendIndexedV1 appends n indexed versions of the smallest kind,
// xlIndexedVersionMin bytes each: a header of version 1 and empty metadata.
func appendIndexedV1(b []byte, n int) []byte {
	var hdr []byte
	for i := range n {
		hdr = msgp.AppendArrayHeader(hdr[:0], 4)
		hdr = msgp.AppendBytes(hdr, make([]byte, 16))
		hdr = msgp.AppendInt64(hdr, int64(i%100))
		hdr = msgp.AppendUint8(hdr, uint8(DeleteType))
		hdr = msgp.AppendUint8(hdr, 0)
		b = msgp.AppendBytes(msgp.AppendBytes(b, hdr), nil)
	}
	return b
}

// The versions xl.meta declares are reserved up to what its bytes hold,
// and grow once past that: both formats load all of them in order, into a
// new xlMetaV2 and into one that holds fewer. Empty legacy versions, one
// byte each, take the growth; indexed versions of the smallest kind fit
// the reserve.
func TestXLMetaVersionsGrowth(t *testing.T) {
	const n = 3000
	versions := make([]xlMetaV2Version, n)
	for i := range versions {
		versions[i] = xlMetaV2Version{
			Type:             DeleteType,
			DeleteMarker:     &xlMetaV2DeleteMarker{VersionID: uuid.New(), ModTime: time.Unix(0, int64(n-i)).UnixNano()},
			WrittenByVersion: globalVersionUnix,
		}
	}

	var src xlMetaV2
	src.versions = make([]xlMetaV2ShallowVersion, 0, n)
	legacy := msgp.AppendArrayHeader(msgp.AppendString(msgp.AppendMapHeader([]byte("XL2 1   "), 1), "Versions"), n)
	for i := range versions {
		meta, err := versions[i].MarshalMsg(nil)
		if err != nil {
			t.Fatal(err)
		}
		legacy = append(legacy, meta...)
		src.versions = append(src.versions, xlMetaV2ShallowVersion{header: versions[i].header(), meta: meta})
	}
	src.metaV = xlMetaVersion
	indexed, err := src.AppendTo(nil)
	if err != nil {
		t.Fatal(err)
	}

	empty := msgp.AppendArrayHeader(msgp.AppendString(msgp.AppendMapHeader([]byte("XL2 1   "), 1), "Versions"), n)
	empty = append(empty, bytes.Repeat([]byte{0x80}, n)...)
	for _, have := range []int{0, 10} {
		x := xlMetaV2{versions: make([]xlMetaV2ShallowVersion, have)}
		if err := x.Load(empty); err != nil || len(x.versions) != n {
			t.Fatalf("legacy, empty versions, %d held: %d versions, error %v; want %d", have, len(x.versions), err, n)
		}
	}

	small := appendIndexedV1(msgp.AppendInt(msgp.AppendUint8(msgp.AppendUint8(nil, 1), xlMetaVersion), n), n)
	if per := (len(small) - 5) / n; per != xlIndexedVersionMin {
		t.Fatalf("the smallest indexed version takes %d bytes, want %d", per, xlIndexedVersionMin)
	}
	for _, have := range []int{0, 10} {
		x := xlMetaV2{versions: make([]xlMetaV2ShallowVersion, have)}
		if err := x.loadIndexed(small, nil); err != nil || len(x.versions) != n {
			t.Fatalf("indexed, smallest versions, %d held: %d versions, error %v; want %d", have, len(x.versions), err, n)
		}
	}

	for _, f := range []struct {
		name string
		buf  []byte
	}{{"legacy", legacy}, {"indexed", indexed}} {
		for _, have := range []int{0, 10} {
			x := xlMetaV2{versions: make([]xlMetaV2ShallowVersion, have)}
			if err := x.Load(f.buf); err != nil {
				t.Fatalf("%s, %d held: %v", f.name, have, err)
			}
			if len(x.versions) != n {
				t.Fatalf("%s, %d held: %d versions, want %d", f.name, have, len(x.versions), n)
			}
			for i := range x.versions {
				if x.versions[i].header != src.versions[i].header {
					t.Fatalf("%s, %d held: version %d is %v, want %v", f.name, have, i, x.versions[i].header, src.versions[i].header)
				}
			}
		}
	}
}
