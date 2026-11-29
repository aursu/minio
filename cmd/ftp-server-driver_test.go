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
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// rangeObjectServer serves one object at /bkt/obj: HEAD, and GET with or
// without a "bytes=N-" range, which is all the minio-go Object reader sends
// for a seek and a read; enough of S3 for this test.
func rangeObjectServer(data []byte) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bkt/obj" || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("ETag", `"0123456789abcdef0123456789abcdef"`)
		h.Set("Last-Modified", "Mon, 02 Jan 2006 15:04:05 GMT")
		h.Set("Content-Type", "application/octet-stream")
		if r.Method == http.MethodHead {
			h.Set("Content-Length", strconv.Itoa(len(data)))
			return
		}
		start := 0
		if rg := r.Header.Get("Range"); rg != "" {
			s, _, _ := strings.Cut(strings.TrimPrefix(rg, "bytes="), "-")
			start, _ = strconv.Atoi(s)
			if start >= len(data) {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>InvalidRange</Code><Message>range</Message></Error>`)
				return
			}
			h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
			h.Set("Content-Length", strconv.Itoa(len(data)-start))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			h.Set("Content-Length", strconv.Itoa(len(data)))
		}
		w.Write(data[start:])
	}))
}

// TestFTPOpenObjectAt checks the read side of FTP REST + RETR: from any
// offset, the reader must return the object to its end, and the size must
// count what is left. In minio-go v7.4.1 (not v7.0.91) Object.Stat reports
// the remaining size while Read keeps comparing the absolute offset with it,
// so a Stat after the Seek used to end the download at size-offset.
func TestFTPOpenObjectAt(t *testing.T) {
	data := make([]byte, 3<<20)
	rand.New(rand.NewSource(1)).Read(data)
	srv := rangeObjectServer(data)
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	clnt, err := minio.New(u.Host, &minio.Options{
		Creds:  credentials.NewStaticV4("access", "secret-key-0123", ""),
		Region: "us-east-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, offset := range []int64{0, 1, 1 << 20, int64(len(data)) - 1} {
		n, rc, err := ftpOpenObjectAt(context.Background(), clnt, "bkt", "obj", offset)
		if err != nil {
			t.Fatalf("offset %d: %v", offset, err)
		}
		got, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatalf("offset %d: read: %v", offset, err)
		}
		if want := int64(len(data)) - offset; n != want {
			t.Errorf("offset %d: size %d, want %d", offset, n, want)
		}
		if !bytes.Equal(got, data[offset:]) {
			t.Errorf("offset %d: read %d bytes, want the %d from the offset to the end", offset, len(got), len(data)-int(offset))
		}
	}
}
