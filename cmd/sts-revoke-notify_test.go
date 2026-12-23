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
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/minio/minio/internal/grid"
)

// The peers are told of revoked sessions within one timeout, however many
// sessions and whichever peer does not answer, and to the end when the
// request ends first (fork note 221).
func TestSendRevokedSessions(t *testing.T) {
	// A grid call gives up after its own timeout.
	const callTimeout = time.Second
	var mu sync.Mutex
	got := map[string]int{}
	healthy := func(ctx context.Context, _ string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		mu.Lock()
		got["healthy"]++
		mu.Unlock()
		return nil
	}
	hung := func(ctx context.Context, _ string) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(callTimeout):
			return fmt.Errorf("grid call timed out")
		}
	}
	keys := make([]string, 40)
	for i := range keys {
		keys[i] = fmt.Sprintf("session-%d", i)
	}

	for _, ended := range []bool{false, true} {
		mu.Lock()
		got["healthy"] = 0
		mu.Unlock()
		// With ended, the request has ended before the notification starts.
		ctx, cancel := context.WithCancel(t.Context())
		if ended {
			cancel()
		}
		done := make(chan map[string]error, 1)
		start := time.Now()
		go func() {
			done <- sendRevokedSessions(ctx, []revokedSessionPeer{{"healthy", healthy}, {"hung", hung}}, keys, 300*time.Millisecond)
		}()
		var failed map[string]error
		select {
		case failed = <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("request ended %t: the notification still runs after 10 s", ended)
		}
		cancel()
		if d := time.Since(start); d > callTimeout+500*time.Millisecond {
			t.Errorf("request ended %t: the notification took %s with one peer hung, want about one timeout", ended, d)
		}
		mu.Lock()
		if got["healthy"] != len(keys) {
			t.Errorf("request ended %t: the healthy peer was told of %d of %d sessions", ended, got["healthy"], len(keys))
		}
		mu.Unlock()
		if failed["hung"] == nil || failed["healthy"] != nil {
			t.Errorf("request ended %t: failed peers %v, want the hung one only", ended, failed)
		}
	}
}

// A peer drops a session another server revoked without reading the store:
// here it is still stored, and is dropped all the same (fork note 221).
func TestDropRevokedSessionWithoutRead(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	e := &ipEnv{s: suite, c: c, t: t}
	e.user(ctx, "dropuser", "dropuser-secret-123", "readwrite", "")
	code, body, cr, ok := e.assumeRole("dropuser", "dropuser-secret-123", nil)
	if !ok {
		t.Fatalf("assume role: %d %s", code, body)
	}
	cached := func() bool {
		cache := globalIAMSys.store.lock()
		defer globalIAMSys.store.unlock()
		_, ok := cache.iamSTSAccountsMap[cr.ak]
		return ok
	}
	if !cached() {
		t.Fatal("the new session is not cached")
	}

	s := &peerRESTServer{}
	if _, err := s.LoadUserHandler(grid.NewMSSWith(map[string]string{
		peerRESTUser: cr.ak, peerRESTUserTemp: "true", peerRESTUserRevoked: "true",
	})); err != nil {
		t.Fatalf("LoadUserHandler: %v", err)
	}
	if cached() {
		t.Error("the revoked session is still cached: the peer read it from the store")
	}

	// Without the flag, the peer reloads it from the store, as before.
	if _, err := s.LoadUserHandler(grid.NewMSSWith(map[string]string{
		peerRESTUser: cr.ak, peerRESTUserTemp: "true",
	})); err != nil {
		t.Fatalf("LoadUserHandler: %v", err)
	}
	if !cached() {
		t.Error("a reload without the flag did not read the stored session")
	}
}
