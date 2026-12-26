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
	"testing"

	"github.com/minio/madmin-go/v3"
)

// TestTierMinIOStoredRegion: a MinIO tier stored with a --region that is not
// its target's keeps working. The target, in region eu-west-9, refuses
// requests signed for another region, as MinIO with a site region does
// (fork note 263).
func TestTierMinIOStoredRegion(t *testing.T) {
	const targetRegion = "eu-west-9"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.URL.Query()["location"]; ok {
			w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/">` + targetRegion + `</LocationConstraint>`))
			return
		}
		if !strings.Contains(r.Header.Get("Authorization"), "/"+targetRegion+"/s3/aws4_request") {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>AuthorizationHeaderMalformed</Code><Message>The authorization header is malformed; the region is wrong; expecting '` + targetRegion + `'.</Message></Error>`))
			return
		}
		switch r.Method {
		case http.MethodPut:
			io.Copy(io.Discard, r.Body)
			w.Header().Set("ETag", `"0123456789abcdef0123456789abcdef"`)
		case http.MethodGet:
			w.Header().Set("Content-Length", "5")
			w.Header().Set("Last-Modified", "Sat, 26 Dec 2026 10:00:00 GMT")
			w.Header().Set("ETag", `"0123456789abcdef0123456789abcdef"`)
			w.Write([]byte("MinIO"))
		}
	}))
	defer srv.Close()

	for _, region := range []string{"us-west-1", "", targetRegion} {
		t.Run("stored region "+region, func(t *testing.T) {
			d, err := newWarmBackendMinIO(madmin.TierMinIO{
				Endpoint: srv.URL, AccessKey: "tieraccesskey", SecretKey: "tier-secret-key",
				Bucket: "tier", Region: region,
			}, "REGION")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = d.Put(t.Context(), "object", strings.NewReader("MinIO"), 5); err != nil {
				t.Fatalf("Put with the stored region %q: %v", region, err)
			}
			rc, err := d.Get(t.Context(), "object", "", WarmBackendGetOpts{})
			if err != nil {
				t.Fatalf("Get with the stored region %q: %v", region, err)
			}
			defer rc.Close()
			if got, _ := io.ReadAll(rc); string(got) != "MinIO" {
				t.Fatalf("Get with the stored region %q: %q, want %q", region, got, "MinIO")
			}
		})
	}
}
