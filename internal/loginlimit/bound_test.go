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
	"fmt"
	"testing"
	"time"
)

// A full table drops its oldest entries that hold no wait or lockout.
func TestBoundEvictsOldestFree(t *testing.T) {
	l, c := testLimiter(defaultLimits)
	l.maxEntries = 10
	for i := range 10 {
		fail(t, l, dn, fmt.Sprintf("192.0.2.%d", i))
		c.advance(time.Second)
	}
	c.advance(time.Minute) // every wait has passed
	fail(t, l, dn, "192.0.2.200")
	if n := len(l.state); n > 10 {
		t.Fatalf("%d states, want at most 10", n)
	}
	if _, kept := l.state[l.key(dn, "192.0.2.0")]; kept {
		t.Fatal("the oldest state was kept")
	}
	if _, kept := l.state[l.key(dn, "192.0.2.200")]; !kept {
		t.Fatal("the new state was not tracked")
	}
}

// A table full of lockouts keeps them all; a new key is not tracked, its
// attempt is allowed, and the full table is logged once per interval.
func TestBoundKeepsLockouts(t *testing.T) {
	limits := Limits{BackoffFactor: 1, MaxFailures: 1, Lockout: time.Hour}
	l, c := testLimiter(limits)
	l.maxEntries = 10
	logged := make(chan error, 10)
	l.SetOverflowLogger(func(err error) { logged <- err })

	for i := range 10 {
		fail(t, l, dn, fmt.Sprintf("192.0.2.%d", i)) // locked out at once
	}
	for range 3 {
		fail(t, l, dn, "192.0.2.200")
		c.advance(time.Second)
	}
	if n := len(l.state); n != 10 {
		t.Fatalf("%d states, want the 10 lockouts", n)
	}
	for i := range 10 {
		if ok, _ := l.Attempt(dn, fmt.Sprintf("192.0.2.%d", i)); ok {
			t.Fatalf("lockout %d was evicted", i)
		}
	}
	if ok, _ := l.Attempt(dn, "192.0.2.200"); !ok {
		t.Fatal("an untracked key was refused")
	}
	if n := receivedLogs(logged); n != 1 {
		t.Fatalf("logged %d times, want once per interval", n)
	}
	c.advance(overflowLogInterval)
	fail(t, l, dn, "192.0.2.201")
	if n := receivedLogs(logged); n != 1 {
		t.Fatalf("logged %d more times after the interval, want 1", n)
	}
}

// Guesses spread over many addresses never grow a table past the bound.
func TestBoundSpray(t *testing.T) {
	limits := defaultLimits
	limits.MaxAccountsPerAddress, limits.AddressLockout = 10, time.Hour
	l, c := testLimiter(limits)
	l.maxEntries = 1000
	for i := range 20000 {
		addr := fmt.Sprintf("2001:db8:%x:%x::1", i>>16, i&0xffff)
		fail(t, l, dn, addr)
		if i%100 == 0 {
			c.advance(time.Second)
		}
	}
	if len(l.state) > l.maxEntries || len(l.addresses) > l.maxEntries {
		t.Fatalf("states %d, addresses %d; bound %d", len(l.state), len(l.addresses), l.maxEntries)
	}
}

// Failures shared by other servers are bounded the same way.
func TestBoundApply(t *testing.T) {
	l, _ := testLimiter(defaultLimits)
	l.maxEntries = 10
	for i := range 100 {
		if _, err := l.Apply(Event{Kind: EventFailed, Account: dn, Addr: fmt.Sprintf("192.0.2.%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(l.state); n > 10 {
		t.Fatalf("%d states from shared failures, bound 10", n)
	}
}

// receivedLogs counts the lines the logger, which runs in goroutines of
// its own, sends within a short wait.
func receivedLogs(logged <-chan error) (n int) {
	for {
		select {
		case <-logged:
			n++
		case <-time.After(100 * time.Millisecond):
			return n
		}
	}
}

// A table full of lockouts is not scanned again for maxFullWait: until
// then a new key is not tracked, without a scan; after it the table is
// scanned again, and once the first lockout has ended it makes room.
func TestBoundFullNotRescanned(t *testing.T) {
	limits := Limits{BackoffFactor: 1, MaxFailures: 1, Lockout: time.Hour}
	l, c := testLimiter(limits)
	l.maxEntries = 10
	for i := range 10 {
		fail(t, l, dn, fmt.Sprintf("192.0.2.%d", i)) // the first ends first
		c.advance(time.Minute)
	}
	firstEnd := c.now().Add(-10 * time.Minute).Add(time.Hour)
	fail(t, l, dn, "192.0.2.200")
	if got, want := l.bounds[tablePairs].fullUntil, c.now().Add(maxFullWait); !got.Equal(want) {
		t.Fatalf("full until %v, want %v", got, want)
	}
	scans := l.fullScans
	for i := range 100 {
		fail(t, l, dn, fmt.Sprintf("198.51.100.%d", i))
	}
	if l.fullScans != scans {
		t.Fatalf("%d more scans of the full table, want none", l.fullScans-scans)
	}
	if _, tracked := l.state[l.key(dn, "198.51.100.0")]; tracked {
		t.Fatal("a key was tracked while the table was full")
	}
	c.advance(maxFullWait)
	fail(t, l, dn, "198.51.100.200")
	if l.fullScans != scans+1 { // one scan of the pair table, the only one on
		t.Fatalf("%d scans after maxFullWait, want 1", l.fullScans-scans)
	}
	c.advance(firstEnd.Sub(c.now()))
	fail(t, l, dn, "192.0.2.202")
	if _, tracked := l.state[l.key(dn, "192.0.2.202")]; !tracked {
		t.Fatal("no room after the first lockout ended")
	}
	if _, kept := l.state[l.key(dn, "192.0.2.0")]; kept {
		t.Fatal("the ended lockout was kept")
	}
}

// An entry that stops holding before the earliest end the table recorded,
// such as an attempt in flight that reports, makes room within
// maxFullWait, not when the attempt would have timed out.
func TestBoundFullRecheckedSoon(t *testing.T) {
	limits := Limits{BackoffFactor: 1, MaxFailures: 10, Lockout: time.Hour} // no wait after a failure
	l, c := testLimiter(limits)
	l.maxEntries = 10
	for i := range 10 {
		if ok, _ := l.Attempt(dn, fmt.Sprintf("192.0.2.%d", i)); !ok { // in flight, held a minute
			t.Fatal("attempt refused")
		}
	}
	if ok, _ := l.Attempt(dn, "192.0.2.200"); !ok {
		t.Fatal("an untracked attempt was refused")
	}
	l.Failed(dn, "192.0.2.0") // reports: holds nothing now, still in the table
	c.advance(maxFullWait)
	if ok, _ := l.Attempt(dn, "192.0.2.201"); !ok {
		t.Fatal("attempt refused")
	}
	if _, tracked := l.state[l.key(dn, "192.0.2.201")]; !tracked {
		t.Fatal("no room within maxFullWait after an entry stopped holding")
	}
}

// Lockouts that end one by one do not cost a scan per new key: a scan that
// freed less than a batch is not repeated before maxFullWait.
func TestBoundEndsOneByOne(t *testing.T) {
	limits := Limits{BackoffFactor: 1, MaxFailures: 1, Lockout: time.Hour}
	l, c := testLimiter(limits)
	l.maxEntries = 100 // a batch of 10
	for i := range 100 {
		fail(t, l, dn, fmt.Sprintf("192.0.2.%d", i)) // the lockouts end 10 ms apart
		c.advance(10 * time.Millisecond)
	}
	c.advance(time.Hour - time.Second) // the first has just ended
	scans := l.fullScans
	for i := range 100 { // one ends with each new key, for a second
		fail(t, l, dn, fmt.Sprintf("198.51.100.%d", i))
		c.advance(10 * time.Millisecond)
	}
	if n := l.fullScans - scans; n > 2 {
		t.Fatalf("%d scans in a second, want at most 2", n)
	}
	if n := len(l.state); n > l.maxEntries {
		t.Fatalf("%d states, bound %d", n, l.maxEntries)
	}
}

// A scan that sweeps less than a batch evicts the rest of the batch, so
// that the next keys are added without a scan.
func TestBoundScanFreesABatch(t *testing.T) {
	l, c := testLimiter(defaultLimits)
	l.maxEntries = 100 // a batch of 10
	for i := range 5 { // swept by the time the table is full
		fail(t, l, dn, fmt.Sprintf("192.0.2.%d", i))
	}
	c.advance(time.Hour)
	for i := range 95 { // no wait left, not swept yet
		fail(t, l, dn, fmt.Sprintf("198.51.100.%d", i))
	}
	c.advance(time.Minute)
	scans := l.fullScans
	fail(t, l, dn, "203.0.113.0")
	if n := len(l.state); n != 91 {
		t.Fatalf("%d states after one scan, want 91: 5 swept, 5 evicted, 1 added", n)
	}
	if !l.bounds[tablePairs].fullUntil.IsZero() {
		t.Fatal("a scan that freed a batch left the table full")
	}
	for i := 1; i < 10; i++ {
		fail(t, l, dn, fmt.Sprintf("203.0.113.%d", i))
	}
	if n := l.fullScans - scans; n != 1 {
		t.Fatalf("%d scans for 10 new keys, want 1", n)
	}
	if n := len(l.state); n != 100 {
		t.Fatalf("%d states, want the 100 of a full table", n)
	}
}

// A logger that blocks does not hold the limiter: it runs outside the
// lock.
func TestBoundLoggerOutsideLock(t *testing.T) {
	limits := Limits{BackoffFactor: 1, MaxFailures: 1, Lockout: time.Hour}
	l, _ := testLimiter(limits)
	l.maxEntries = 10
	release := make(chan struct{})
	defer close(release)
	l.SetOverflowLogger(func(error) { <-release })
	for i := range 10 {
		fail(t, l, dn, fmt.Sprintf("192.0.2.%d", i))
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 100 {
			l.Attempt(dn, fmt.Sprintf("198.51.100.%d", i)) // logs the full table
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the limiter waited for a blocked logger")
	}
}

// A full address table evicts the address with the oldest failure that is
// not locked out, and keeps every address lockout; when only lockouts are
// left, a new address is not tracked.
func TestBoundAddressTable(t *testing.T) {
	limits := Limits{MaxAccountsPerAddress: 2, AddressLockout: time.Hour}
	l, c := testLimiter(limits)
	l.maxEntries = 10
	at := func(i int) string { return fmt.Sprintf("192.0.2.%d", i) }
	for i := range 5 { // locked out: two accounts failed there
		fail(t, l, "user1", at(i))
		fail(t, l, "user2", at(i))
	}
	for i := 5; i < 10; i++ { // one failure each, the oldest first
		fail(t, l, "user1", at(i))
		c.advance(time.Second)
	}
	fail(t, l, "user1", at(200))
	if n := len(l.addresses); n != 10 {
		t.Fatalf("%d addresses, want the bound of 10", n)
	}
	if l.addresses[at(5)] != nil || l.addresses[at(6)] == nil || l.addresses[at(200)] == nil {
		t.Fatal("want the address with the oldest failure evicted, the next and the new one kept")
	}

	for _, i := range []int{6, 7, 8, 9, 200} { // now every address is locked out
		fail(t, l, "user2", at(i))
	}
	fail(t, l, "user1", at(201))
	fail(t, l, "user2", at(201))
	if ok, _ := l.Attempt("user3", at(201)); !ok {
		t.Fatal("an untracked address was refused")
	}
	for _, i := range []int{0, 1, 2, 3, 4, 6, 7, 8, 9, 200} {
		if ok, _ := l.Attempt("user3", at(i)); ok {
			t.Fatalf("the lockout of address %s was evicted", at(i))
		}
	}
}

// The account table does the same with the account lockouts.
func TestBoundAccountTable(t *testing.T) {
	limits := Limits{MaxFailuresPerAccount: 2, AccountWindow: time.Hour}
	l, c := testLimiter(limits)
	l.maxEntries = 10
	user := func(i int) string { return fmt.Sprintf("user%d", i) }
	for i := range 5 { // locked out: two failures
		fail(t, l, user(i), "192.0.2.1")
		fail(t, l, user(i), "192.0.2.2")
	}
	for i := 5; i < 10; i++ { // one failure each, the oldest first
		fail(t, l, user(i), "192.0.2.1")
		c.advance(time.Second)
	}
	fail(t, l, user(200), "192.0.2.1")
	if n := len(l.accounts); n != 10 {
		t.Fatalf("%d accounts, want the bound of 10", n)
	}
	if l.accounts[user(5)] != nil || l.accounts[user(6)] == nil || l.accounts[user(200)] == nil {
		t.Fatal("want the account with the oldest failure evicted, the next and the new one kept")
	}

	for _, i := range []int{6, 7, 8, 9, 200} { // now every account is locked out
		fail(t, l, user(i), "192.0.2.2")
	}
	fail(t, l, user(201), "192.0.2.1")
	fail(t, l, user(201), "192.0.2.2")
	if ok, _ := l.Attempt(user(201), "192.0.2.3"); !ok {
		t.Fatal("an untracked account was refused")
	}
	for _, i := range []int{0, 1, 2, 3, 4, 6, 7, 8, 9, 200} {
		if ok, _ := l.Attempt(user(i), "192.0.2.3"); ok {
			t.Fatalf("the lockout of account %s was evicted", user(i))
		}
	}
}

// One failure that finds all three tables full of lockouts scans each
// table for room, and sweeps them once, not once per table.
func TestBoundSweepsOncePerCall(t *testing.T) {
	limits := Limits{
		BackoffFactor: 1, MaxFailures: 1, Lockout: time.Hour,
		MaxAccountsPerAddress: 1, AddressLockout: time.Hour,
		MaxFailuresPerAccount: 1, AccountWindow: time.Hour,
	}
	l, c := testLimiter(limits)
	l.maxEntries = 10
	for i := range 10 {
		if _, err := l.Apply(Event{Kind: EventFailed, Account: fmt.Sprintf("user%d", i), Addr: fmt.Sprintf("192.0.2.%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if len(l.state) != 10 || len(l.addresses) != 10 || len(l.accounts) != 10 {
		t.Fatalf("tables of %d, %d and %d entries, want 10 each", len(l.state), len(l.addresses), len(l.accounts))
	}
	c.advance(time.Second)
	scans, sweeps := l.fullScans, l.sweeps
	if _, err := l.Apply(Event{Kind: EventFailed, Account: "user200", Addr: "192.0.2.200"}); err != nil {
		t.Fatal(err)
	}
	if scans, sweeps = l.fullScans-scans, l.sweeps-sweeps; scans != 3 || sweeps != 1 {
		t.Fatalf("%d scans and %d sweeps, want 3 and 1", scans, sweeps)
	}
}
