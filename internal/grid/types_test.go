// Copyright (c) 2015-2023 MinIO, Inc.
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

package grid

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"testing"

	"github.com/tinylib/msgp/msgp"
)

func TestMarshalUnmarshalMSS(t *testing.T) {
	v := MSS{"abc": "def", "ghi": "jkl"}
	bts, err := v.MarshalMsg(nil)
	if err != nil {
		t.Fatal(err)
	}
	var v2 MSS
	left, err := v2.UnmarshalMsg(bts)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("%d bytes left over after UnmarshalMsg(): %q", len(left), left)
	}

	left, err = msgp.Skip(bts)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Errorf("%d bytes left over after Skip(): %q", len(left), left)
	}
	if !reflect.DeepEqual(v, v2) {
		t.Errorf("MSS: %v != %v", v, v2)
	}
}

func TestMarshalUnmarshalMSSNil(t *testing.T) {
	v := MSS(nil)
	bts, err := v.MarshalMsg(nil)
	if err != nil {
		t.Fatal(err)
	}
	v2 := MSS(make(map[string]string, 1))
	left, err := v2.UnmarshalMsg(bts)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("%d bytes left over after UnmarshalMsg(): %q", len(left), left)
	}

	left, err = msgp.Skip(bts)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Errorf("%d bytes left over after Skip(): %q", len(left), left)
	}
	if !reflect.DeepEqual(v, v2) {
		t.Errorf("MSS: %v != %v", v, v2)
	}
}

func BenchmarkMarshalMsgMSS(b *testing.B) {
	v := MSS{"abc": "def", "ghi": "jkl"}
	b.ReportAllocs()

	for b.Loop() {
		v.MarshalMsg(nil)
	}
}

func BenchmarkAppendMsgMSS(b *testing.B) {
	v := MSS{"abc": "def", "ghi": "jkl"}
	bts := make([]byte, 0, v.Msgsize())
	bts, _ = v.MarshalMsg(bts[0:0])
	b.SetBytes(int64(len(bts)))
	b.ReportAllocs()

	for b.Loop() {
		bts, _ = v.MarshalMsg(bts[0:0])
	}
}

func BenchmarkUnmarshalMSS(b *testing.B) {
	v := MSS{"abc": "def", "ghi": "jkl"}
	bts, _ := v.MarshalMsg(nil)
	b.ReportAllocs()
	b.SetBytes(int64(len(bts)))

	for b.Loop() {
		_, err := v.UnmarshalMsg(bts)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func TestMarshalUnmarshalBytes(t *testing.T) {
	v := Bytes([]byte("abc123123123"))
	bts, err := v.MarshalMsg(nil)
	if err != nil {
		t.Fatal(err)
	}
	var v2 Bytes
	left, err := v2.UnmarshalMsg(bts)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("%d bytes left over after UnmarshalMsg(): %q", len(left), left)
	}

	left, err = msgp.Skip(bts)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Errorf("%d bytes left over after Skip(): %q", len(left), left)
	}
	if !reflect.DeepEqual(v, v2) {
		t.Errorf("MSS: %v != %v", v, v2)
	}
}

func TestMarshalUnmarshalBytesNil(t *testing.T) {
	v := Bytes(nil)
	bts, err := v.MarshalMsg(nil)
	if err != nil {
		t.Fatal(err)
	}
	v2 := Bytes(make([]byte, 1))
	left, err := v2.UnmarshalMsg(bts)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("%d bytes left over after UnmarshalMsg(): %q", len(left), left)
	}

	left, err = msgp.Skip(bts)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Errorf("%d bytes left over after Skip(): %q", len(left), left)
	}
	if !reflect.DeepEqual(v, v2) {
		t.Errorf("MSS: %v != %v", v, v2)
	}
}

// The decoders written by hand refuse a header that claims more elements
// than bytes are left, before they allocate: an 8-byte message claiming
// 2^22 strings allocated 64 MiB.
// A key with more values than maxClaimHint, the most UnmarshalMsg reserves
// before they decode, round-trips whole and in order.
func TestMarshalUnmarshalURLValuesMany(t *testing.T) {
	values := make([]string, 3*maxClaimHint)
	for i := range values {
		values[i] = fmt.Sprintf("v%d", i)
	}
	in := NewURLValuesWith(map[string][]string{"many": values, "one": {"x"}, "none": {}})
	b, err := in.MarshalMsg(nil)
	if err != nil {
		t.Fatal(err)
	}
	out := NewURLValues()
	rest, err := out.UnmarshalMsg(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(rest) != 0 {
		t.Fatalf("%d bytes left over", len(rest))
	}
	if len(*out) != len(*in) || !reflect.DeepEqual((*out)["many"], values) || !reflect.DeepEqual((*out)["one"], []string{"x"}) {
		t.Fatalf("got %d keys, %d values of many; want %d, %d", len(*out), len((*out)["many"]), len(*in), len(values))
	}
	if none, ok := (*out)["none"]; !ok || none != nil {
		t.Fatalf("none: %#v, present %v; want a nil slice, present", none, ok)
	}
}

func TestHandWrittenClaims(t *testing.T) {
	claim := func(prefix []byte) []byte { return append(prefix, 0x00, 0x40, 0x00, 0x00) } // 2^22
	aoMSS := NewArrayOf[*MSS](NewMSS)
	cases := []struct {
		name      string
		msg       []byte
		unmarshal func([]byte) ([]byte, error)
	}{
		{"URLValues, the values of a key", claim([]byte{0x81, 0xa1, 'k', 0xdd}), func(b []byte) ([]byte, error) { u := NewURLValues(); return u.UnmarshalMsg(b) }},
		// The values of a key claimed and backed by bytes that are not
		// strings: claimFits passes, the first value fails.
		{"URLValues, the values of a key over junk", append(claim([]byte{0x81, 0xa1, 'k', 0xdd}), bytes.Repeat([]byte{0xc0}, 1<<22)...), func(b []byte) ([]byte, error) { u := NewURLValues(); return u.UnmarshalMsg(b) }},
		{"URLValues, the keys", claim([]byte{0xdf}), func(b []byte) ([]byte, error) { u := NewURLValues(); return u.UnmarshalMsg(b) }},
		{"MSS into a nil map", claim([]byte{0xdf}), func(b []byte) ([]byte, error) { var m MSS; return m.UnmarshalMsg(b) }},
		{"Array", claim([]byte{0xdd}), func(b []byte) ([]byte, error) { return aoMSS.New().UnmarshalMsg(b) }},
	}
	for _, c := range cases {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		_, err := c.unmarshal(c.msg)
		runtime.ReadMemStats(&after)
		if len(c.msg) < 1<<20 && !errors.Is(err, msgp.ErrShortBytes) {
			t.Errorf("%s: error %v, want %v", c.name, err, msgp.ErrShortBytes)
		} else if err == nil {
			t.Errorf("%s: no error", c.name)
		}
		if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
			t.Errorf("%s: allocated %d bytes for a message of %d", c.name, n, len(c.msg))
		}
	}
}
