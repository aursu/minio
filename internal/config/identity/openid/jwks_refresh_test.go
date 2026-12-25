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
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	jwtgo "github.com/golang-jwt/jwt/v4"
	"github.com/minio/minio/internal/arn"
	xnet "github.com/minio/pkg/v3/net"
)

// The key set a provider publishes replaces the one the server holds, and
// the fetches tokens cause are limited (fork note 192).

// rotIDP is a provider whose JWKS the test changes.
type rotIDP struct {
	t       *testing.T
	keys    map[string]*rsa.PrivateKey
	mu      sync.Mutex
	set     []string // published kids; "bad" is a malformed RSA key, unsupportedJWKs names keys of other types
	noKeys  bool     // publish a document without a keys array
	status  int
	block   chan struct{} // when set, a fetch waits until it is closed
	fetches atomic.Int64
	server  *httptest.Server
}

func newRotIDP(t *testing.T, set ...string) *rotIDP {
	t.Helper()
	idp := &rotIDP{t: t, keys: map[string]*rsa.PrivateKey{}, set: set, status: http.StatusOK}
	for _, kid := range []string{"k1", "k2", "k3", "k4"} {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		idp.keys[kid] = k
	}
	idp.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		idp.fetches.Add(1)
		idp.mu.Lock()
		block := idp.block
		idp.mu.Unlock()
		if block != nil {
			<-block
		}
		idp.mu.Lock()
		defer idp.mu.Unlock()
		if idp.status != http.StatusOK {
			w.WriteHeader(idp.status)
			return
		}
		doc := map[string]any{}
		if !idp.noKeys {
			keys := []map[string]string{}
			for _, kid := range idp.set {
				if kid == "bad" {
					keys = append(keys, map[string]string{"kty": "RSA", "kid": "bad", "n": "!!!", "e": "AQAB"})
					continue
				}
				if key, ok := unsupportedJWKs[kid]; ok {
					keys = append(keys, key)
					continue
				}
				k := idp.keys[kid]
				keys = append(keys, map[string]string{
					"kty": "RSA", "kid": kid, "alg": "RS256", "use": "sig",
					"n": b64url(k.N.Bytes()), "e": b64url(big.NewInt(int64(k.E)).Bytes()),
				})
			}
			doc["keys"] = keys
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(doc)
	}))
	t.Cleanup(idp.server.Close)
	return idp
}

func (idp *rotIDP) publish(set ...string) {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	idp.set, idp.noKeys, idp.status = set, false, http.StatusOK
}

func (idp *rotIDP) publishNoKeys() {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	idp.noKeys, idp.status = true, http.StatusOK
}

func (idp *rotIDP) fail(status int) {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	idp.status = status
}

// token signs with key under kid and expires exp from now.
func (idp *rotIDP) token(kid, key string, exp time.Duration) string {
	idp.t.Helper()
	claims := algTestClaims()
	claims["exp"] = time.Now().Add(exp).Unix()
	tok := jwtgo.NewWithClaims(jwtgo.SigningMethodRS256, claims)
	tok.Header["kid"] = kid
	s, err := tok.SignedString(idp.keys[key])
	if err != nil {
		idp.t.Fatal(err)
	}
	return s
}

// rotConfig is an OpenID config with one provider per role ARN, each on its
// own provider, keys loaded as LookupConfig loads them.
func rotConfig(t *testing.T, idps map[arn.ARN]*rotIDP) *Config {
	t.Helper()
	cfg := &Config{
		Enabled: true,
		pubKeys: publicKeys{
			RWMutex: &sync.RWMutex{},
			pkMap:   map[arn.ARN]map[string]any{},
		},
		arnProviderCfgsMap: map[arn.ARN]*providerCfg{},
		ProviderCfgs:       map[string]*providerCfg{},
		closeRespFn:        func(rc io.ReadCloser) { rc.Close() },
	}
	for roleArn, idp := range idps {
		u, err := xnet.ParseHTTPURL(idp.server.URL)
		if err != nil {
			t.Fatal(err)
		}
		p := &providerCfg{ClientID: algTestClientID}
		p.JWKS.URL = u
		cfg.arnProviderCfgsMap[roleArn] = p
		cfg.ProviderCfgs[roleArn.String()] = p
		if err := cfg.PopulatePublicKey(roleArn); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

func login(t *testing.T, cfg *Config, roleArn arn.ARN, token string) error {
	return cfg.Validate(t.Context(), roleArn, token, "", "", map[string]any{})
}

// rotWait outlasts the retry interval of on-demand fetches.
const rotWait = 5*time.Second + 500*time.Millisecond

func TestJWKSRefreshReplacesKeySet(t *testing.T) {
	idp := newRotIDP(t, "k1", "k2")
	cfg := rotConfig(t, map[arn.ARN]*rotIDP{DummyRoleARN: idp})
	clone := cfg.Clone()
	for _, k := range []string{"k1", "k2"} {
		if err := login(t, cfg, DummyRoleARN, idp.token(k, k, time.Hour)); err != nil {
			t.Fatalf("%s rejected while published: %v", k, err)
		}
	}

	// k1 is retired; a token with an unknown kid makes the server fetch.
	idp.publish("k2")
	if err := login(t, cfg, DummyRoleARN, idp.token("kx", "k3", time.Hour)); err == nil {
		t.Fatal("unknown kid accepted")
	}
	if err := login(t, cfg, DummyRoleARN, idp.token("k1", "k1", time.Hour)); err == nil {
		t.Fatal("retired key k1 still accepted after the provider removed it")
	}
	if err := login(t, &clone, DummyRoleARN, idp.token("k1", "k1", time.Hour)); err == nil {
		t.Fatal("retired key k1 still accepted by a config clone")
	}
	if err := login(t, cfg, DummyRoleARN, idp.token("k2", "k2", time.Hour)); err != nil {
		t.Fatalf("k2 rejected while published: %v", err)
	}
}

func TestJWKSRefreshKeepsLastGoodSet(t *testing.T) {
	cases := []struct {
		name    string
		publish func(*rotIDP)
	}{
		{"malformed key", func(idp *rotIDP) { idp.publish("k3", "bad", "k4") }},
		{"no keys array", func(idp *rotIDP) { idp.publishNoKeys() }},
		{"status 500", func(idp *rotIDP) { idp.fail(http.StatusInternalServerError) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			idp := newRotIDP(t, "k2")
			cfg := rotConfig(t, map[arn.ARN]*rotIDP{DummyRoleARN: idp})
			tc.publish(idp)
			if err := login(t, cfg, DummyRoleARN, idp.token("k4", "k4", time.Hour)); err == nil {
				t.Fatal("token accepted from a JWKS that failed")
			}
			if err := login(t, cfg, DummyRoleARN, idp.token("k3", "k3", time.Hour)); err == nil {
				t.Fatal("a key from a JWKS that failed was added")
			}
			if err := login(t, cfg, DummyRoleARN, idp.token("k2", "k2", time.Hour)); err != nil {
				t.Fatalf("last good set lost: %v", err)
			}
		})
	}
}

func TestJWKSRefreshEmptySetClears(t *testing.T) {
	idp := newRotIDP(t, "k2")
	cfg := rotConfig(t, map[arn.ARN]*rotIDP{DummyRoleARN: idp})
	idp.publish()
	if err := login(t, cfg, DummyRoleARN, idp.token("kx", "k3", time.Hour)); err == nil {
		t.Fatal("unknown kid accepted")
	}
	if err := login(t, cfg, DummyRoleARN, idp.token("k2", "k2", time.Hour)); err == nil {
		t.Fatal("k2 still accepted after the provider published an empty set")
	}
}

func TestJWKSRefreshOtherProviderKept(t *testing.T) {
	other, err := arn.NewIAMRoleARN("other-provider", "")
	if err != nil {
		t.Fatal(err)
	}
	a, b := newRotIDP(t, "k1"), newRotIDP(t, "k2")
	cfg := rotConfig(t, map[arn.ARN]*rotIDP{DummyRoleARN: a, other: b})
	a.publish("k3")
	if err := login(t, cfg, DummyRoleARN, a.token("k3", "k3", time.Hour)); err != nil {
		t.Fatalf("new key k3 rejected: %v", err)
	}
	if err := login(t, cfg, other, b.token("k2", "k2", time.Hour)); err != nil {
		t.Fatalf("the other provider lost its keys: %v", err)
	}
	// A provider's keys do not verify tokens for another provider's role.
	if err := login(t, cfg, other, a.token("k3", "k3", time.Hour)); err == nil {
		t.Fatal("a key of one provider verified a token for another")
	}
}

func TestJWKSRefreshLimited(t *testing.T) {
	idp := newRotIDP(t, "k2")
	cfg := rotConfig(t, map[arn.ARN]*rotIDP{DummyRoleARN: idp})

	count := func(name string, limit int64, run func()) {
		t.Helper()
		idp.fetches.Store(0)
		run()
		if n := idp.fetches.Load(); n > limit {
			t.Errorf("%s: %d JWKS fetches, want at most %d", name, n, limit)
		}
	}

	unknown := idp.token("kx", "k3", time.Hour)
	count("100 unknown kids in a row", 1, func() {
		for range 100 {
			login(t, cfg, DummyRoleARN, unknown)
		}
	})
	time.Sleep(rotWait)
	count("50 unknown kids at once", 1, func() {
		var wg sync.WaitGroup
		for range 50 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				login(t, cfg, DummyRoleARN, unknown)
			}()
		}
		wg.Wait()
	})
	time.Sleep(rotWait)
	count("expired tokens with a known kid", 0, func() {
		for range 20 {
			if err := login(t, cfg, DummyRoleARN, idp.token("k2", "k2", -10*time.Minute)); err == nil {
				t.Fatal("expired token accepted")
			}
		}
	})
	count("malformed tokens", 0, func() {
		for range 20 {
			login(t, cfg, DummyRoleARN, "abc.def.ghi")
		}
	})

	// After the interval a new key is fetched again.
	time.Sleep(rotWait)
	idp.publish("k2", "k4")
	if err := login(t, cfg, DummyRoleARN, idp.token("k4", "k4", time.Hour)); err != nil {
		t.Fatalf("new key k4 rejected after the retry interval: %v", err)
	}
}
