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

package loginlimit

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// cluster returns n limiters on one clock, each publishing its results to
// the others as the servers of a cluster do, and the events published.
// It delivers an event at once, inside the publisher, with the sender's
// lock held: for tests where one server acts at a time. queuedCluster
// delivers the way the servers do, later.
func cluster(t *testing.T, n int, limits Limits) ([]*Limiter, *clock, *[]Event) {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
	nodes := make([]*Limiter, n)
	for i := range nodes {
		nodes[i] = New(limits)
		nodes[i].now = c.now
	}
	var published []Event
	for i, node := range nodes {
		node.SetPublisher(func(e Event) {
			published = append(published, e)
			for j, peer := range nodes {
				if j != i {
					if err := peer.Apply(e); err != nil {
						t.Errorf("Apply(%+v): %v", e, err)
					}
				}
			}
		})
	}
	return nodes, c, &published
}

// queuedCluster returns n limiters on one clock that queue the events
// they publish, and deliver, which applies the queued events to the other
// servers, as a batch every 100 ms does.
func queuedCluster(t *testing.T, n int, limits Limits) ([]*Limiter, *clock, func()) {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)}
	nodes := make([]*Limiter, n)
	queues := make([][]Event, n)
	for i := range nodes {
		nodes[i] = New(limits)
		nodes[i].now = c.now
		nodes[i].SetPublisher(func(e Event) { queues[i] = append(queues[i], e) })
	}
	deliver := func() {
		for i := range queues {
			events := queues[i]
			queues[i] = nil
			for _, e := range events {
				for j, peer := range nodes {
					if j != i {
						if err := peer.Apply(e); err != nil {
							t.Errorf("Apply(%+v): %v", e, err)
						}
					}
				}
			}
		}
	}
	return nodes, c, deliver
}

// Two servers that lock a pair out within one interval each receive the
// other's failure during their own lockout: the lockout stays, it is not
// replaced by the wait after one failure.
func TestClusterLockoutKept(t *testing.T) {
	limits := Limits{Backoff: time.Second, BackoffFactor: 1, MaxFailures: 3, Lockout: time.Hour}
	nodes, c, deliver := queuedCluster(t, 2, limits)
	for range 2 {
		fail(t, nodes[0], dn, addr)
		deliver()
		c.advance(time.Second)
	}
	if !fail(t, nodes[0], dn, addr) || !fail(t, nodes[1], dn, addr) {
		t.Fatal("the third failure did not lock out on both servers")
	}
	deliver()
	for i, node := range nodes {
		if ok, wait := node.Attempt(dn, addr); ok || wait != time.Hour {
			t.Fatalf("server %d: ok %v, wait %v; want the lockout of an hour", i, ok, wait)
		}
	}
}

// An attempt in flight that fails after shared failures have locked its
// pair out keeps the lockout, on its server and on the others.
func TestLateFailureKeepsLockout(t *testing.T) {
	limits := Limits{Backoff: time.Second, BackoffFactor: 1, MaxFailures: 3, Lockout: time.Hour}
	nodes, c, deliver := queuedCluster(t, 2, limits)
	if ok, _ := nodes[1].Attempt(dn, addr); !ok { // in flight
		t.Fatal("attempt refused")
	}
	for range 3 {
		fail(t, nodes[0], dn, addr)
		deliver()
		c.advance(time.Second)
	}
	nodes[1].Failed(dn, addr)
	deliver()
	for i, node := range nodes {
		if ok, wait := node.Attempt(dn, addr); ok || wait < time.Hour-3*time.Second {
			t.Fatalf("server %d: ok %v, wait %v; want the lockout", i, ok, wait)
		}
	}
}

// A guesser whose attempts a load balancer spreads over the servers gets
// login_max_failures in all, not that many per server.
func TestClusterRoundRobin(t *testing.T) {
	limits := Limits{BackoffFactor: 1, MaxFailures: 3, Lockout: time.Hour}
	nodes, _, _ := cluster(t, 3, limits)
	for i := range 3 {
		fail(t, nodes[i], dn, addr)
	}
	for i, node := range nodes {
		if ok, wait := node.Attempt(dn, addr); ok || wait != time.Hour {
			t.Fatalf("server %d after 3 failures in the cluster: ok %v, wait %v; want the lockout", i, ok, wait)
		}
	}
}

// The wait after a failure holds on every server.
func TestClusterBackoff(t *testing.T) {
	nodes, c, _ := cluster(t, 2, defaultLimits)
	fail(t, nodes[0], dn, addr)
	wantWait(t, nodes[1], dn, addr, time.Second)
	c.advance(time.Second)
	wantWait(t, nodes[1], dn, addr, 0)
}

// A success on one server clears the failures of the account at the
// address on all of them.
func TestClusterSuccess(t *testing.T) {
	nodes, c, _ := cluster(t, 2, defaultLimits)
	fail(t, nodes[0], dn, addr)
	c.advance(time.Second)
	fail(t, nodes[0], dn, addr)
	c.advance(2 * time.Second)
	wantWait(t, nodes[1], dn, addr, 0)
	nodes[1].Succeeded(dn, addr)
	for i, node := range nodes {
		if n := node.size(); n != 0 {
			t.Fatalf("server %d keeps %d states after the success", i, n)
		}
	}
}

// The address and account limits count failures from every server.
func TestClusterAddressAndAccount(t *testing.T) {
	limits := Limits{
		BackoffFactor: 1, MaxFailures: 10, Lockout: time.Hour,
		MaxAccountsPerAddress: 2, AddressLockout: time.Hour,
		MaxFailuresPerAccount: 2, AccountWindow: time.Hour,
	}
	nodes, _, _ := cluster(t, 2, limits)
	fail(t, nodes[0], "user1", addr)
	fail(t, nodes[1], "user2", addr)
	if ok, _ := nodes[0].Attempt("user3", addr); ok {
		t.Fatal("the address was not locked out after failures of two accounts on two servers")
	}
	fail(t, nodes[0], dn, "192.0.2.10")
	fail(t, nodes[1], dn, "192.0.2.11")
	if ok, _ := nodes[0].Attempt(dn, "192.0.2.12"); ok {
		t.Fatal("the account was not locked out after failures from two addresses on two servers")
	}
}

// Only failures, and successes after failures, are published: an ordinary
// login sends nothing to the other servers.
func TestClusterPublishes(t *testing.T) {
	nodes, c, published := cluster(t, 2, defaultLimits)
	if ok, _ := nodes[0].Check(dn, addr, func() bool { return true }); !ok {
		t.Fatal("right password refused")
	}
	if ok, _ := nodes[0].Attempt(dn, addr); !ok {
		t.Fatal("attempt refused")
	}
	nodes[0].Succeeded(dn, addr)
	if len(*published) != 0 {
		t.Fatalf("logins without failures published %v", *published)
	}
	fail(t, nodes[0], dn, addr)
	c.advance(time.Second)
	if ok, _ := nodes[0].Check(dn, addr, func() bool { return true }); !ok {
		t.Fatal("right password refused after the wait")
	}
	want := []Event{
		{Kind: EventFailed, Account: dn, Addr: addr},
		{Kind: EventSucceeded, Account: dn, Addr: addr},
	}
	if len(*published) != len(want) || (*published)[0] != want[0] || (*published)[1] != want[1] {
		t.Fatalf("published %v, want %v", *published, want)
	}
}

// A result from another server does not end an attempt in flight here:
// that attempt reports its own result, and wakes its waiters then.
func TestApplyKeepsAttemptInFlight(t *testing.T) {
	l := New(queueLimits)
	if ok, _ := l.Attempt(dn, addr); !ok {
		t.Fatal("first attempt refused")
	}
	result := make(chan bool)
	go func() {
		ok, _ := l.Attempt(dn, addr)
		result <- ok
	}()
	waitForWaiting(t, l, dn, addr, 1)

	for _, kind := range []EventKind{EventFailed, EventSucceeded} {
		if err := l.Apply(Event{Kind: kind, Account: dn, Addr: addr}); err != nil {
			t.Fatal(err)
		}
		l.mu.Lock()
		st := l.state[l.key(dn, addr)]
		inFlight := st != nil && st.inFlight
		l.mu.Unlock()
		if !inFlight {
			t.Fatalf("event %d ended the attempt in flight", kind)
		}
	}
	select {
	case <-result:
		t.Fatal("a remote result woke the waiting attempt")
	case <-time.After(50 * time.Millisecond):
	}
	l.Succeeded(dn, addr)
	if !<-result {
		t.Fatal("the waiting attempt was refused after the success")
	}
	l.Succeeded(dn, addr)
}

// Apply refuses what it cannot apply and changes nothing; a nil or
// disabled limiter takes valid events.
func TestApplyInvalid(t *testing.T) {
	l := New(defaultLimits)
	for _, e := range []Event{
		{Kind: 0, Account: dn, Addr: addr},
		{Kind: 9, Account: dn, Addr: addr},
		{Kind: EventFailed, Addr: addr},
		{Kind: EventFailed, Account: dn},
	} {
		if err := l.Apply(e); !errors.Is(err, errInvalidEvent) {
			t.Fatalf("Apply(%+v): %v, want errInvalidEvent", e, err)
		}
	}
	if n := l.size(); n != 0 {
		t.Fatalf("invalid events left %d states", n)
	}
	var none *Limiter
	none.SetPublisher(func(Event) {})
	if err := none.Apply(Event{Kind: EventFailed, Account: dn, Addr: addr}); err != nil {
		t.Fatalf("nil limiter: %v", err)
	}
}

// A server that only receives the failures of others still sweeps them:
// with the address and account limits off, Apply alone adds states.
func TestApplySweeps(t *testing.T) {
	limits := Limits{Backoff: time.Second, BackoffFactor: 1, MaxFailures: 10, Lockout: time.Minute}
	l, c := testLimiter(limits)
	for i := range 5000 {
		if err := l.Apply(Event{Kind: EventFailed, Account: dn, Addr: fmt.Sprintf("2001:db8:%x::1", i)}); err != nil {
			t.Fatal(err)
		}
		if i%100 == 99 {
			c.advance(2 * time.Minute) // the failures so far expire
		}
	}
	if n := len(l.state); n > 2*minSweep {
		t.Fatalf("%d states kept from expired shared failures, want at most %d", n, 2*minSweep)
	}
}

// An IPv6 client counts per /64 on every server: a failure is shared with
// the address as counted, and counting that again gives the same key.
func TestClusterIPv6Network(t *testing.T) {
	nodes, c, published := cluster(t, 2, defaultLimits)
	fail(t, nodes[0], dn, "2001:db8:1:2::1")
	if e := (*published)[0]; e.Addr != "2001:db8:1:2::/64" {
		t.Fatalf("shared address %q, want the /64", e.Addr)
	}
	if k := nodes[1].key(dn, "2001:db8:1:2::/64"); k != nodes[1].key(dn, "2001:db8:1:2::1") {
		t.Fatalf("the key of a counted address is %+v, not the key itself", k)
	}
	wantWait(t, nodes[1], dn, "2001:db8:1:2:ffff::99", time.Second)
	wantWait(t, nodes[1], dn, "2001:db8:1:3::1", 0)

	// The next failure, of another host of the network on the other
	// server, is the second of the same row on both.
	c.advance(time.Second)
	fail(t, nodes[1], dn, "2001:db8:1:2:ffff::99")
	wantWait(t, nodes[0], dn, "2001:db8:1:2::1", 2*time.Second)
}
