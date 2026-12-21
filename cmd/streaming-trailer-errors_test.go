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
	"bufio"
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// failingConn returns data, then err on every read, as a connection that
// was reset or whose read deadline passed (fork note 204).
type failingConn struct {
	data  []byte
	err   error
	reads int
}

func (c *failingConn) Read(p []byte) (int, error) {
	if len(c.data) > 0 {
		n := copy(p, c.data)
		c.data = c.data[n:]
		return n, nil
	}
	c.reads++
	if c.reads > 1000 {
		// Stop a reader that ignores errors, so that the test ends.
		return 0, io.EOF
	}
	return 0, c.err
}

// trailerReaders runs readTrailers of the unsigned and the signed chunked
// reader on src.
func trailerReaders() map[string]func(io.Reader) error {
	return map[string]func(io.Reader) error{
		"unsigned": func(src io.Reader) error {
			return (&s3UnsignedChunkedReader{reader: bufio.NewReader(src), trailers: http.Header{"X-Amz-Checksum-Crc32": nil}}).readTrailers()
		},
		"signed": func(src io.Reader) error {
			return (&s3ChunkedReader{reader: bufio.NewReader(src), trailers: http.Header{"X-Amz-Checksum-Crc32": nil}}).readTrailers()
		},
	}
}

// TestTrailerReadError: a read error inside a trailer ends it with that
// error at once, in both the value and the line end, instead of looping
// over zero bytes (fork note 204).
func TestTrailerReadError(t *testing.T) {
	reset := errors.New("read tcp: connection reset by peer")
	for name, read := range trailerReaders() {
		for _, data := range []string{
			"x-amz-checksum-crc32:AAAA",     // inside the value
			"x-amz-checksum-crc32:AAAA\r",   // inside the line end
			"x-amz-checksum-crc32:AAAA\r\n", // signed: inside the signature line
		} {
			src := &failingConn{data: []byte(data), err: reset}
			err := read(src)
			if !errors.Is(err, reset) && !(name == "unsigned" && err == errMalformedEncoding) {
				t.Errorf("%s, data %q: got %v, want the read error", name, data, err)
			}
			if src.reads > 1 {
				t.Errorf("%s, data %q: %d reads after the error, want 1", name, data, src.reads)
			}
		}
	}
}

// TestTrailerLineTooLong: a trailer line is bounded as a chunk header line
// is (fork note 204).
func TestTrailerLineTooLong(t *testing.T) {
	for name, read := range trailerReaders() {
		long := "x-amz-checksum-crc32:" + strings.Repeat("A", maxLineLength) + "\r\n\r\n"
		if err := read(bytes.NewReader([]byte(long))); err != errLineTooLong {
			t.Errorf("%s: a %d-byte trailer line: got %v, want %v", name, len(long), err, errLineTooLong)
		}
	}
	// The signed reader bounds the signature line too.
	sig := "x-amz-checksum-crc32:AAAA\r\nx-amz-trailer-signature:" + strings.Repeat("0", maxLineLength) + "\r\n\r\n"
	if err := trailerReaders()["signed"](bytes.NewReader([]byte(sig))); err != errLineTooLong {
		t.Errorf("signed: a long signature line: got %v, want %v", err, errLineTooLong)
	}
}

// TestTrailerUnsignedValid: a well-formed trailer still parses (control).
func TestTrailerUnsignedValid(t *testing.T) {
	cr := &s3UnsignedChunkedReader{
		reader:   bufio.NewReader(strings.NewReader("x-amz-checksum-crc32:AAAAAA==\r\n\r\n")),
		trailers: http.Header{"X-Amz-Checksum-Crc32": nil},
	}
	if err := cr.readTrailers(); err != nil {
		t.Fatalf("readTrailers: %v", err)
	}
	if got := cr.trailers.Get("x-amz-checksum-crc32"); got != "AAAAAA==" {
		t.Errorf("trailer value %q", got)
	}
}
