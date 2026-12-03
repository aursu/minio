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
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// rawStorageRequest sends one storage REST request by hand over TCP, so that
// Content-Length and the query can claim more than the body holds, as a node
// holding the internode token could. chunked sends the body without a length.
func rawStorageRequest(t *testing.T, client *storageRESTClient, httpMethod, method string, values url.Values, contentLength int64, chunked bool, body []byte) (*http.Response, string) {
	t.Helper()
	u := url.URL{
		Path:     path.Join(storageRESTPrefix, client.endpoint.Path, storageRESTVersion) + method,
		RawQuery: values.Encode(),
	}
	conn, err := net.Dial("tcp", client.endpoint.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var hdr bytes.Buffer
	fmt.Fprintf(&hdr, "%s %s HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nX-Minio-Time: %d\r\nConnection: close\r\n",
		httpMethod, u.RequestURI(), client.endpoint.Host, newCachedAuthToken()(), time.Now().UnixNano())
	if chunked {
		fmt.Fprintf(&hdr, "Transfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n0\r\n\r\n", len(body), body)
	} else {
		fmt.Fprintf(&hdr, "Content-Length: %d\r\n\r\n%s", contentLength, body)
	}
	if _, err = conn.Write(hdr.Bytes()); err != nil {
		t.Fatal(err)
	}
	conn.(*net.TCPConn).CloseWrite()
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		// The connection was dropped: on master, a handler panic.
		return nil, err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

// allocatedDuring returns the bytes the process allocated while f ran.
func allocatedDuring(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// AppendFile, DeleteVersions and ReadFile sized their buffers from the
// peer's Content-Length or query before any data arrived: a request of a
// few bytes reserved what it claimed, and a negative or unknown length
// panicked in make. Each must now allocate in proportion to the data, and
// refuse what it cannot have.
func TestStorageRESTPeerDeclaredSizes(t *testing.T) {
	const claim = 256 << 20 // what a request claims
	const budget = 32 << 20 // what the server may allocate for it

	client := newStorageRESTHTTPServerClient(t)
	const volume = "foo" // made by newStorageRESTHTTPServerClient
	// A legitimate append and read still round-trip.
	if err := client.AppendFile(t.Context(), volume, "f", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := client.ReadFile(t.Context(), volume, "f", 0, buf, nil); err != nil || string(buf) != "hello" {
		t.Fatalf("ReadFile: %q, %v", buf, err)
	}

	q := func(kv ...string) url.Values {
		v := url.Values{}
		for i := 0; i+1 < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		return v
	}
	for _, tc := range []struct {
		name    string
		http    string
		method  string
		values  url.Values
		length  int64
		chunked bool
		body    string
	}{
		{
			"AppendFile, Content-Length beyond the body", http.MethodPost, storageRESTMethodAppendFile,
			q(storageRESTVolume, volume, storageRESTFilePath, "g"), claim, false, "0123456789",
		},
		{
			"AppendFile, no Content-Length", http.MethodPost, storageRESTMethodAppendFile,
			q(storageRESTVolume, volume, storageRESTFilePath, "g"), 0, true, "0123456789",
		},
		{
			"DeleteVersions, a count beyond the body", http.MethodPost, storageRESTMethodDeleteVersions,
			q(storageRESTVolume, volume, storageRESTTotalVersions, strconv.Itoa(claim/128)), 0, false, "",
		},
		{
			"DeleteVersions, a negative count", http.MethodPost, storageRESTMethodDeleteVersions,
			q(storageRESTVolume, volume, storageRESTTotalVersions, "-1"), 0, false, "",
		},
		{
			"ReadFile, a length beyond the file", http.MethodGet, storageRESTMethodReadFile,
			q(storageRESTVolume, volume, storageRESTFilePath, "f", storageRESTOffset, "0", storageRESTLength, strconv.Itoa(claim)), 0, false, "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var resp *http.Response
			var body string
			got := allocatedDuring(func() {
				resp, body = rawStorageRequest(t, client, tc.http, tc.method, tc.values, tc.length, tc.chunked, []byte(tc.body))
			})
			if resp == nil {
				t.Fatalf("no response (the handler panicked?): %s", body)
			}
			if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotFound {
				t.Fatalf("status %d: the request did not reach the handler", resp.StatusCode)
			}
			if resp.StatusCode == http.StatusOK {
				t.Fatalf("status 200 for a request that cannot be served: %q", body)
			}
			if testing.Verbose() {
				t.Logf("status %d, allocated %d KiB, %q", resp.StatusCode, got>>10, body)
			}
			if got > budget {
				t.Fatalf("allocated %d MiB for a request of %d bytes (budget %d MiB): %q", got>>20, len(tc.body), budget>>20, body)
			}
		})
	}
}
