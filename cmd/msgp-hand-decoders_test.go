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

	inline := func() xlMetaInlineData { return xlMetaInlineData(map32([]byte{xlMetaInlineDataVer})) }

	cases := []struct {
		name   string
		decode func() error
	}{
		{"xl.meta, legacy, Versions", func() error { var x xlMetaV2; return x.loadLegacy(legacy) }},
		{"xl.meta, indexed, the version count", func() error { var x xlMetaV2; return x.loadIndexed(indexed, nil) }},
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
	for _, c := range cases {
		var err error
		if n := allocated(func() { err = c.decode() }); n > claimBudget {
			t.Errorf("%s: allocated %d bytes (error %v)", c.name, n, err)
		}
	}
	if _, _, _, _, err := decodeXLHeaders(indexed); err == nil {
		t.Error("decodeXLHeaders took 2^20 versions in 0 bytes")
	}
}
