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
	"net/http"
	"testing"
	"time"

	"github.com/minio/minio/internal/arn"
)

// ageKeySet makes the provider's key set look fetched d ago, with no fetch
// tried since.
func ageKeySet(cfg *Config, roleArn arn.ARN, d time.Duration) {
	f := cfg.pubKeys.fetch(roleArn)
	cfg.pubKeys.Lock()
	defer cfg.pubKeys.Unlock()
	f.fetched = f.fetched.Add(-d)
	f.tried = time.Time{}
}

// A key the provider removed stops working once the set is older than
// jwksMaxAge, though no token missed (fork note 192).
func TestJWKSMaxAge(t *testing.T) {
	idp := newRotIDP(t, "k1", "k2")
	cfg := rotConfig(t, map[arn.ARN]*rotIDP{DummyRoleARN: idp})
	idp.publish("k2")

	idp.fetches.Store(0)
	if err := login(t, cfg, DummyRoleARN, idp.token("k1", "k1", time.Hour)); err != nil {
		t.Fatalf("k1 rejected while the set is fresh: %v", err)
	}
	if n := idp.fetches.Load(); n != 0 {
		t.Fatalf("a fresh set was fetched %d times", n)
	}

	ageKeySet(cfg, DummyRoleARN, jwksMaxAge+time.Second)
	if err := login(t, cfg, DummyRoleARN, idp.token("k1", "k1", time.Hour)); err == nil {
		t.Fatal("retired key k1 accepted after the set aged")
	}
	if err := login(t, cfg, DummyRoleARN, idp.token("k2", "k2", time.Hour)); err != nil {
		t.Fatalf("k2 rejected: %v", err)
	}
	if n := idp.fetches.Load(); n != 1 {
		t.Fatalf("an aged set: %d fetches, want 1", n)
	}

	// A failed fetch of an aged set keeps the last good set.
	ageKeySet(cfg, DummyRoleARN, jwksMaxAge+time.Second)
	idp.fail(http.StatusServiceUnavailable)
	if err := login(t, cfg, DummyRoleARN, idp.token("k2", "k2", time.Hour)); err != nil {
		t.Fatalf("k2 rejected when the fetch of an aged set failed: %v", err)
	}
}

// A provider that hangs while an aged set is fetched holds only the login
// that fetches: the others go on with the set they have.
func TestJWKSMaxAgeFetchDoesNotHoldOthers(t *testing.T) {
	idp := newRotIDP(t, "k2")
	cfg := rotConfig(t, map[arn.ARN]*rotIDP{DummyRoleARN: idp})
	block := make(chan struct{})
	idp.mu.Lock()
	idp.block = block
	idp.mu.Unlock()
	defer close(block)

	// rotConfig has fetched the set once: count only the aged fetch, so the
	// second login starts after the first holds the fetch (fork note 266).
	idp.fetches.Store(0)
	ageKeySet(cfg, DummyRoleARN, jwksMaxAge+time.Second)
	go login(t, cfg, DummyRoleARN, idp.token("k2", "k2", time.Hour))
	for idp.fetches.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	done := make(chan error, 1)
	go func() { done <- login(t, cfg, DummyRoleARN, idp.token("k2", "k2", time.Hour)) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("k2 rejected while another login fetches: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a login waited for the fetch of an aged set")
	}
}
