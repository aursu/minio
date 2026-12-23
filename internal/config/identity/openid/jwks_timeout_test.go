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

package openid

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/minio/minio/internal/arn"
	xnet "github.com/minio/pkg/v3/net"
)

// A provider that sends the headers of its JWKS and stops the body: the
// fetch ends at jwksFetchTimeout, so it does not hold the fetch lock, and the
// logins waiting for it, until the connection breaks (fork note 220).
func TestJWKSFetchStalledBody(t *testing.T) {
	defer func(d time.Duration) { jwksFetchTimeout = d }(jwksFetchTimeout)
	jwksFetchTimeout = 500 * time.Millisecond

	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, `{"keys":[`)
		w.(http.Flusher).Flush()
		<-release
	}))
	defer server.Close()
	defer close(release)

	u, err := xnet.ParseHTTPURL(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	p := &providerCfg{ClientID: algTestClientID}
	p.JWKS.URL = u
	cfg := &Config{
		Enabled:            true,
		pubKeys:            publicKeys{RWMutex: &sync.RWMutex{}, pkMap: map[arn.ARN]map[string]any{}},
		arnProviderCfgsMap: map[arn.ARN]*providerCfg{DummyRoleARN: p},
		ProviderCfgs:       map[string]*providerCfg{DummyRoleARN.String(): p},
		closeRespFn:        func(rc io.ReadCloser) { rc.Close() },
	}

	// Two logins with an unknown kid: one fetches, the other waits for it.
	done := make(chan error, 2)
	start := time.Now()
	for range 2 {
		go func() { done <- cfg.refreshPublicKey(DummyRoleARN, true) }()
	}
	for i := range 2 {
		select {
		case err := <-done:
			if i == 0 && err == nil {
				t.Error("a stalled JWKS body was taken for a key set")
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("login %d still waits for the stalled fetch after 5 s", i+1)
		}
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("both logins took %s, want about the fetch timeout", d)
	}
}
