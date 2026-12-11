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
	"encoding/gob"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/config"
	"github.com/minio/pkg/v3/policy"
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

// TestSiteNetPerfSender: the request perfNetRequest sends to a peer
// (newPerfNetRequest) is accepted by the peer's endpoints, with no site
// region and with one set on the peer; a wrong secret and a user whose admin
// permission is another one are refused (fork note 133).
func TestSiteNetPerfSender(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	bed, err := prepareAdminErasureTestBed(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer bed.TearDown()

	// A user allowed every admin action but site replication's.
	other, err := auth.GetNewCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = globalIAMSys.CreateUser(ctx, other.AccessKey, madmin.AddOrUpdateUserReq{SecretKey: other.SecretKey, Status: madmin.AccountEnabled}); err != nil {
		t.Fatal(err)
	}
	p, err := policy.ParseConfig(strings.NewReader(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["admin:ServerInfo","admin:Prometheus","admin:BandwidthMonitor"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = globalIAMSys.SetPolicy(ctx, "site-perf-other", *p); err != nil {
		t.Fatal(err)
	}
	if _, err = globalIAMSys.PolicyDBSet(ctx, other.AccessKey, "site-perf-other", regUser, false); err != nil {
		t.Fatal(err)
	}

	devnull := "http://127.0.0.1:9000" + adminPathPrefix + adminAPIVersionPrefix + adminAPISiteReplicationDevNull
	send := func(accessKey, secretKey string) int {
		req, err := newPerfNetRequest(ctx, devnull, bytes.NewReader(bytes.Repeat([]byte("x"), 1<<20)), accessKey, secretKey)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		bed.router.ServeHTTP(rec, req)
		return rec.Code
	}
	root := globalActiveCred
	check := func(region string) {
		for _, tc := range []struct {
			name                 string
			accessKey, secretKey string
			want                 int
		}{
			{"site replicator (root-derived)", root.AccessKey, root.SecretKey, http.StatusNoContent},
			{"wrong secret", root.AccessKey, root.SecretKey + "x", http.StatusForbidden},
			{"user with other admin permissions", other.AccessKey, other.SecretKey, http.StatusForbidden},
		} {
			if got := send(tc.accessKey, tc.secretKey); got != tc.want {
				t.Errorf("site region %q, %s: HTTP %d, want %d", region, tc.name, got, tc.want)
			}
		}
	}
	check("")

	t.Setenv(config.EnvSiteRegion, "eu-central-1")
	site, err := config.LookupSite(config.DefaultSiteKVS, config.DefaultRegionKVS)
	if err != nil {
		t.Fatal(err)
	}
	saved := globalSite
	globalSite.Update(site)
	defer globalSite.Update(saved)
	check(globalSite.Region())
}

// TestReadPerfNetResult: a peer's refusal is reported as its status and
// message, a 200 answer is decoded as the result.
func TestReadPerfNetResult(t *testing.T) {
	answer := func(code int, body []byte) *http.Response {
		return &http.Response{StatusCode: code, Status: fmt.Sprintf("%d %s", code, http.StatusText(code)), Body: io.NopCloser(bytes.NewReader(body))}
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(madmin.SiteNetPerfNodeResult{Endpoint: "http://peer:9000", TX: 42}); err != nil {
		t.Fatal(err)
	}

	var ok madmin.SiteNetPerfNodeResult
	readPerfNetResult(answer(http.StatusOK, buf.Bytes()), &ok)
	if ok.Error != "" || ok.TX != 42 {
		t.Errorf("200: %+v, want TX 42 and no error", ok)
	}

	var refused madmin.SiteNetPerfNodeResult
	readPerfNetResult(answer(http.StatusForbidden, []byte(`{"Code":"AccessDenied","Message":"Access Denied."}`)), &refused)
	if !strings.HasPrefix(refused.Error, "403 Forbidden: ") || !strings.Contains(refused.Error, "AccessDenied") {
		t.Errorf("403: error %q, want the status and the peer's message", refused.Error)
	}

	var broken madmin.SiteNetPerfNodeResult
	readPerfNetResult(answer(http.StatusOK, []byte("not gob")), &broken)
	if broken.Error == "" {
		t.Errorf("200 with a broken body: no error")
	}
}
