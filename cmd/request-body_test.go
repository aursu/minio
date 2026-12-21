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
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/minio/minio/internal/hash"
)

func TestReadRequestBody(t *testing.T) {
	newReq := func(body string) *http.Request {
		r, err := http.NewRequest(http.MethodPut, "http://localhost/b?tagging", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// Up to the limit the body comes back whole, and stays readable as the
	// request's body for a later authentication.
	r := newReq("12345")
	if got, err := readRequestBody(r, 5); err != nil || string(got) != "12345" {
		t.Fatalf("body at the limit: %q, %v", got, err)
	}
	if again, err := io.ReadAll(r.Body); err != nil || string(again) != "12345" {
		t.Fatalf("body after the read: %q, %v", again, err)
	}
	// One byte over is refused, not cut.
	var tooLarge hash.SizeTooLarge
	if got, err := readRequestBody(newReq("123456"), 5); !errors.As(err, &tooLarge) || got != nil {
		t.Fatalf("body over the limit: %q, %v; want hash.SizeTooLarge", got, err)
	}
	// No body.
	r = newReq("")
	r.Body = nil
	if got, err := readRequestBody(r, 5); err != nil || got != nil {
		t.Fatalf("no body: %q, %v", got, err)
	}

	// A payload hash over the body is compared, also when the body is a
	// document a decoder would stop in, followed by more bytes.
	signed := []byte("<Tagging></Tagging>")
	sum := sha256.Sum256(signed)
	for _, sent := range []string{"<Tagging> </Tagging>", "<Tagging></Tagging>" + strings.Repeat(" ", 8<<10)} {
		r = newReq(sent)
		hr, err := hash.NewReader(t.Context(), r.Body, -1, "", hex.EncodeToString(sum[:]), -1)
		if err != nil {
			t.Fatal(err)
		}
		r.Body = io.NopCloser(hr)
		var mismatch hash.SHA256Mismatch
		if _, err = readRequestBody(r, 1<<20); !errors.As(err, &mismatch) {
			t.Fatalf("sent %d bytes: %v; want hash.SHA256Mismatch", len(sent), err)
		}
	}
}

func TestCheckContentMD5V2(t *testing.T) {
	signed := []byte("<Delete><Object><Key>a</Key></Object></Delete>")
	sum := md5.Sum(signed)
	md5b64 := base64.StdEncoding.EncodeToString(sum[:])
	newReq := func(body []byte, contentMD5 string) *http.Request {
		r, err := http.NewRequest(http.MethodPost, "http://localhost/b?delete", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if contentMD5 != "" {
			r.Header.Set("Content-Md5", contentMD5)
		}
		return r
	}

	// No Content-MD5: nothing to compare, the body is left as it is.
	r := newReq(signed, "")
	body := r.Body
	if code := checkContentMD5V2(t.Context(), r); code != ErrNone || r.Body != body {
		t.Fatalf("no Content-MD5: %v, body replaced %v", code, r.Body != body)
	}
	// A malformed Content-MD5 is refused.
	if code := checkContentMD5V2(t.Context(), newReq(signed, "not-base64!")); code != ErrInvalidDigest {
		t.Fatalf("malformed Content-MD5: %v; want ErrInvalidDigest", code)
	}
	// The signed body passes.
	r = newReq(signed, md5b64)
	if code := checkContentMD5V2(t.Context(), r); code != ErrNone {
		t.Fatal(code)
	}
	if got, err := readRequestBody(r, 1<<20); err != nil || !bytes.Equal(got, signed) {
		t.Fatalf("signed body: %q, %v", got, err)
	}
	// Another body of the same length is refused once read to its end.
	other := bytes.Replace(signed, []byte(">a<"), []byte(">b<"), 1)
	r = newReq(other, md5b64)
	if code := checkContentMD5V2(t.Context(), r); code != ErrNone {
		t.Fatal(code)
	}
	var bad hash.BadDigest
	if _, err := readRequestBody(r, 1<<20); !errors.As(err, &bad) {
		t.Fatalf("other body: %v; want hash.BadDigest", err)
	}
}
