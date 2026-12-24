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
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// gatedSTSStore counts the listings of STS sessions on disk. Each listing
// reads the disk first, then waits for the gate, so a listing can be held
// open after it has read. A listing whose context ends stops waiting.
type gatedSTSStore struct {
	IAMStorageAPI
	listings atomic.Int32
	gate     chan struct{}
	// stuck: a listing waits for the gate even when its context ends, as
	// drives that never answer.
	stuck bool
}

func (s *gatedSTSStore) loadUsers(ctx context.Context, userType IAMUserType, m map[string]UserIdentity) error {
	err := s.IAMStorageAPI.loadUsers(ctx, userType, m)
	if userType == stsUser {
		s.listings.Add(1)
		if s.stuck {
			<-s.gate
			return err
		}
		select {
		case <-s.gate:
		case <-ctx.Done(): // drives that answer when the listing is given up
			return ctx.Err()
		}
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

// revokeResult runs RevokeTokens and sends its error.
func revokeResult(ctx context.Context, store *IAMStoreSys, revokeType string) <-chan error {
	ch := make(chan error, 1)
	go func() {
		_, err := store.RevokeTokens(ctx, "revokeuser", revokeType)
		ch <- err
	}()
	return ch
}

// receiveWithin returns the error sent on ch within d; ok is false if none
// came.
func receiveWithin(ch <-chan error, d time.Duration) (ok bool, err error) {
	select {
	case err = <-ch:
		return true, err
	case <-time.After(d):
		return false, nil
	}
}

// A call that leads the next listing and waits for the running one leaves
// when its request ends; the calls that joined it still get the next
// listing (fork note 242).
func TestRevokeTokensLeaderLeaves(t *testing.T) {
	_, store, gated, done := revokeSharedListingSuite(t)
	defer done()

	first := revokeResult(t.Context(), store, "first")
	waitListings(t, gated, 1)
	leaderCtx, cancelLeader := context.WithCancel(t.Context())
	leader := revokeResult(leaderCtx, store, "leader")
	time.Sleep(300 * time.Millisecond) // the leader waits for the first listing
	joined := revokeResult(t.Context(), store, "joined")
	time.Sleep(300 * time.Millisecond) // the call has joined the leader's listing

	cancelLeader()
	ok, err := receiveWithin(leader, 5*time.Second)
	close(gated.gate) // on master the leader leaves only now
	if !ok {
		t.Fatal("the leader did not leave when its request ended")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("the leader: %v, want context.Canceled", err)
	}
	for name, ch := range map[string]<-chan error{"first": first, "joined": joined} {
		if ok, err := receiveWithin(ch, 30*time.Second); !ok || err != nil {
			t.Fatalf("the %s call: %v (returned %v), want nil", name, err, ok)
		}
	}
	if n := gated.listings.Load(); n != 2 {
		t.Fatalf("%d listings, want 2", n)
	}
}

// A listing whose read does not end fails when stsDiskListingTimeout
// passes, and its read, told by its context, ends: the next call lists
// again (fork note 242).
func TestRevokeTokensListingTimeout(t *testing.T) {
	_, store, gated, done := revokeSharedListingSuite(t)
	defer done()
	saved := stsDiskListingTimeout
	stsDiskListingTimeout = 300 * time.Millisecond
	defer func() { stsDiskListingTimeout = saved }()

	for i := 1; i <= 2; i++ {
		ok, err := receiveWithin(revokeResult(context.Background(), store, ""), 5*time.Second)
		if !ok {
			close(gated.gate) // on master the call returns only now
			t.Fatalf("call %d: the listing did not end at its timeout", i)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			close(gated.gate)
			t.Fatalf("call %d: %v, want context.DeadlineExceeded", i, err)
		}
	}
	close(gated.gate)
	if n := gated.listings.Load(); n != 2 {
		t.Fatalf("%d listings for two calls, want 2", n)
	}
}

// A listing whose drives never answer, even to their context, fails at
// the timeout; the next one fails at its own timeout without a second read
// beside it; once the drives answer, a later call lists again (fork note
// 242).
func TestRevokeTokensStuckListing(t *testing.T) {
	_, store, gated, done := revokeSharedListingSuite(t)
	defer done()
	gated.stuck = true
	saved := stsDiskListingTimeout
	stsDiskListingTimeout = 300 * time.Millisecond
	defer func() { stsDiskListingTimeout = saved }()

	stuck := revokeResult(context.Background(), store, "stuck")
	waitListings(t, gated, 1)
	if ok, err := receiveWithin(stuck, 5*time.Second); !ok || !errors.Is(err, context.DeadlineExceeded) {
		close(gated.gate) // on master the call returns only now
		t.Fatalf("the call of the stuck listing: %v (returned %v), want context.DeadlineExceeded at the timeout", err, ok)
	}
	for i := 1; i <= 2; i++ {
		ok, err := receiveWithin(revokeResult(context.Background(), store, ""), 5*time.Second)
		if !ok {
			close(gated.gate) // on master the calls return only now
			t.Fatalf("call %d behind the stuck listing did not end at the timeout", i)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			close(gated.gate)
			t.Fatalf("call %d: %v, want context.DeadlineExceeded", i, err)
		}
	}
	if n := gated.listings.Load(); n != 1 {
		close(gated.gate)
		t.Fatalf("%d listings beside the stuck one, want none", n-1)
	}

	close(gated.gate)
	if ok, err := receiveWithin(revokeResult(context.Background(), store, ""), 30*time.Second); !ok || err != nil {
		t.Fatalf("a call after the stuck listing ended: %v (returned %v), want nil", err, ok)
	}
	if n := gated.listings.Load(); n != 2 {
		t.Fatalf("%d listings, want 2", n)
	}
}
