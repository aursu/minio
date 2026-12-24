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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/minio/madmin-go/v3"
)

// TestTierMinIORegion: a MinIO tier signs its requests for the region it
// was configured with (--region), as the S3 tier does (fork note 253).
func TestTierMinIORegion(t *testing.T) {
	var (
		mu    sync.Mutex
		auths []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Method+" "+r.URL.RawQuery+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		io.Copy(io.Discard, r.Body)
		if _, ok := r.URL.Query()["location"]; ok {
			w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></LocationConstraint>`))
			return
		}
		w.Header().Set("ETag", `"0123456789abcdef0123456789abcdef"`)
	}))
	defer srv.Close()

	d, err := newWarmBackendMinIO(madmin.TierMinIO{
		Endpoint: srv.URL, AccessKey: "tieraccesskey", SecretKey: "tier-secret-key",
		Bucket: "tier", Region: "eu-west-9",
	}, "REGION")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.Put(t.Context(), "object", strings.NewReader("MinIO"), 5); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(auths) == 0 {
		t.Fatal("no request reached the tier")
	}
	for _, a := range auths {
		if !strings.Contains(a, "/eu-west-9/s3/aws4_request") {
			t.Errorf("request %q is not signed for eu-west-9", a)
		}
	}
}
