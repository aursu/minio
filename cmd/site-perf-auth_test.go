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
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// TestSiteNetPerfEndpointsAuth: the site network test endpoints answer
// only an admin signature; netperf needs site replication (fork note 133).
func TestSiteNetPerfEndpointsAuth(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	bed, err := prepareAdminErasureTestBed(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer bed.TearDown()

	body := bytes.Repeat([]byte("x"), 1<<20)
	for _, tc := range []struct {
		name, path string
		query      url.Values
		body       []byte
		signed     bool
		want       int
	}{
		{"devnull, anonymous", adminAPISiteReplicationDevNull, nil, body, false, http.StatusForbidden},
		{"netperf, anonymous", adminAPISiteReplicationNetPerf, url.Values{peerRESTDuration: {"2s"}}, nil, false, http.StatusForbidden},
		{"devnull, admin", adminAPISiteReplicationDevNull, nil, body, true, http.StatusNoContent},
		{"netperf, admin, no site replication", adminAPISiteReplicationNetPerf, url.Values{peerRESTDuration: {"2s"}}, nil, true, http.StatusNotImplemented},
	} {
		target := adminPathPrefix + adminAPIVersionPrefix + tc.path
		if len(tc.query) > 0 {
			target += "?" + tc.query.Encode()
		}
		var req *http.Request
		if tc.signed {
			req, err = buildAdminRequest(tc.query, http.MethodPost, tc.path, int64(len(tc.body)), bytes.NewReader(tc.body))
		} else {
			req, err = newTestRequest(http.MethodPost, target, int64(len(tc.body)), bytes.NewReader(tc.body))
		}
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		bed.router.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s: HTTP %d %s, want %d", tc.name, rec.Code, rec.Body.String(), tc.want)
		}
	}
}
