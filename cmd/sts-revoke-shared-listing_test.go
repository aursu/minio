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
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// gatedSTSStore counts the listings of STS sessions on disk. Each listing
// reads the disk first, then waits for the gate, so a listing can be held
// open after it has read.
type gatedSTSStore struct {
	IAMStorageAPI
	listings atomic.Int32
	gate     chan struct{}
}

func (s *gatedSTSStore) loadUsers(ctx context.Context, userType IAMUserType, m map[string]UserIdentity) error {
	err := s.IAMStorageAPI.loadUsers(ctx, userType, m)
	if userType == stsUser {
		s.listings.Add(1)
		<-s.gate
	}
	return err
}

// revokeSharedListingSuite starts a server with one user and returns an IAM
// store over a gated copy of the server's storage (same disk, same cache),
// with a cleanup. The server's own store is left alone: its background
// routines read it.
func revokeSharedListingSuite(t *testing.T) (*ipEnv, *IAMStoreSys, *gatedSTSStore, func()) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	e := &ipEnv{s: suite, c: c, t: t}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	e.user(ctx, "revokeuser", "revokeuser-secret-123", "readwrite", "")
	gated := &gatedSTSStore{IAMStorageAPI: globalIAMSys.store.IAMStorageAPI, gate: make(chan struct{})}
	return e, &IAMStoreSys{IAMStorageAPI: gated}, gated, func() { suite.TearDownSuite(c) }
}

// waitListings waits until n listings have read the disk.
func waitListings(t *testing.T, s *gatedSTSStore, n int32) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); s.listings.Load() < n; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d listings, want %d", s.listings.Load(), n)
		}
	}
}

// Concurrent revoke-tokens calls share listings of the sessions on disk:
// eight calls made while one listing runs take one more listing between
// them, not eight (fork note 229).
func TestRevokeTokensShareListing(t *testing.T) {
	_, store, gated, done := revokeSharedListingSuite(t)
	defer done()
	ctx := t.Context()

	var wg sync.WaitGroup
	wg.Go(func() { _, _ = store.RevokeTokens(ctx, "revokeuser", "first") })
	waitListings(t, gated, 1)
	for range 8 {
		wg.Go(func() { _, _ = store.RevokeTokens(ctx, "revokeuser", "other") })
	}
	time.Sleep(300 * time.Millisecond) // the eight calls are waiting
	close(gated.gate)
	wg.Wait()
	if n := gated.listings.Load(); n != 2 {
		t.Fatalf("%d listings for 9 calls, want 2", n)
	}
}

// A revoke-tokens call does not take a listing that read the disk before
// it arrived: a session created on another node while that listing runs
// (on disk only, not in this node's cache) is revoked (fork note 229).
func TestRevokeTokensListingAfterCall(t *testing.T) {
	e, store, gated, done := revokeSharedListingSuite(t)
	defer done()
	ctx := t.Context()

	var wg sync.WaitGroup
	wg.Go(func() { _, _ = store.RevokeTokens(ctx, "revokeuser", "first") })
	waitListings(t, gated, 1)

	code, body, cr, ok := e.assumeRole("revokeuser", "revokeuser-secret-123", nil)
	if !ok {
		t.Fatalf("assume role: %d %s", code, body)
	}
	cache := globalIAMSys.store.lock()
	delete(cache.iamSTSAccountsMap, cr.ak)
	globalIAMSys.store.unlock()

	revokeErr := make(chan error, 1)
	go func() {
		_, err := store.RevokeTokens(ctx, "revokeuser", "")
		revokeErr <- err
	}()
	time.Sleep(300 * time.Millisecond) // the call is waiting
	close(gated.gate)
	if err := <-revokeErr; err != nil {
		t.Fatalf("RevokeTokens: %v", err)
	}
	wg.Wait()
	if _, valid, err := globalIAMSys.CheckKey(ctx, cr.ak); valid {
		t.Fatalf("the session created after the running listing began is valid after revoke-tokens (CheckKey error %v)", err)
	}
}
