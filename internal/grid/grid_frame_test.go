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

package grid

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"runtime"
	"testing"

	"github.com/gobwas/ws"
	"github.com/gobwas/ws/wsutil"
)

// frames encodes data frames as a server sends them (unmasked): each
// payload is a frame, the first with opcode op, the rest continuations, the
// last with Fin.
func frames(t testing.TB, op ws.OpCode, payloads ...[]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	for i, p := range payloads {
		h := ws.Header{Fin: i == len(payloads)-1, OpCode: ws.OpContinuation, Length: int64(len(p))}
		if i == 0 {
			h.OpCode = op
		}
		if err := ws.WriteHeader(&b, h); err != nil {
			t.Fatal(err)
		}
		b.Write(p)
	}
	return b.Bytes()
}

// readMessage reads one binary message from data with readMessageInto, as
// the client side of a connection does.
func readMessage(data []byte, dst []byte) ([]byte, error) {
	r := &wsutil.Reader{Source: bytes.NewReader(data), State: ws.StateClientSide, CheckUTF8: true}
	control := wsutil.ControlFrameHandler(io.Discard, ws.StateClientSide)
	r.OnIntermediate = control
	return readMessageInto(dst, r, control, ws.OpBinary)
}

// A frame header claims its length before the data: the reader reserves
// no more than frameHintMax for it, whatever it claims.
func TestReadMessageClaim(t *testing.T) {
	for _, claim := range []int64{frameHintMax + 1, 1 << 30, 1 << 40, 1 << 62} {
		t.Run(fmt.Sprint(claim), func(t *testing.T) {
			var b bytes.Buffer
			if err := ws.WriteHeader(&b, ws.Header{Fin: true, OpCode: ws.OpBinary, Length: claim}); err != nil {
				t.Fatal(err)
			}
			b.Write(make([]byte, 16))
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			_, err := readMessage(b.Bytes(), nil)
			runtime.ReadMemStats(&after)
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("err %v, want %v", err, io.ErrUnexpectedEOF)
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > 2*frameHintMax {
				t.Errorf("allocated %d bytes for a frame of 16 claiming %d", n, claim)
			}
		})
	}
}

// Messages of any size arrive whole: below, at and above frameHintMax, in
// one frame or in fragments, after a frame of another opcode.
func TestReadMessageSizes(t *testing.T) {
	payload := func(n int) []byte {
		p := make([]byte, n)
		for i := range p {
			p[i] = byte(i * 7)
		}
		return p
	}
	for _, n := range []int{0, 100, frameHintMax, frameHintMax + 1, 4 << 20} {
		want := payload(n)
		for _, c := range []struct {
			name string
			data []byte
		}{
			{"one frame", frames(t, ws.OpBinary, want)},
			{"fragments", frames(t, ws.OpBinary, want[:n/3], want[n/3:2*n/3], want[2*n/3:])},
			{"after text", append(frames(t, ws.OpText, []byte("skip")), frames(t, ws.OpBinary, want)...)},
		} {
			t.Run(fmt.Sprintf("%d/%s", n, c.name), func(t *testing.T) {
				for _, dst := range [][]byte{nil, make([]byte, 0, 64)} {
					got, err := readMessage(c.data, dst)
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(got, want) {
						t.Fatalf("read %d bytes, want %d", len(got), len(want))
					}
				}
			})
		}
	}
}

func BenchmarkReadMessage(b *testing.B) {
	for _, n := range []int{16 << 10, 1 << 20, 4 << 20, 64 << 20} {
		data := frames(b, ws.OpBinary, make([]byte, n))
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.SetBytes(int64(n))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := readMessage(data, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
