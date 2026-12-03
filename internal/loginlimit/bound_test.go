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
	var logged []error
	SetOverflowLogger(func(err error) { logged = append(logged, err) })
	defer SetOverflowLogger(nil)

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
	if len(logged) != 1 {
		t.Fatalf("logged %d times, want once per interval", len(logged))
	}
	c.advance(overflowLogInterval)
	fail(t, l, dn, "192.0.2.201")
	if len(logged) != 2 {
		t.Fatalf("logged %d times after the interval, want 2", len(logged))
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
		if err := l.Apply(Event{Kind: EventFailed, Account: dn, Addr: fmt.Sprintf("192.0.2.%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(l.state); n > 10 {
		t.Fatalf("%d states from shared failures, bound 10", n)
	}
}

// A table full of lockouts is not scanned again before the first of them
// ends: until then a new key is refused at once; after it, the ended
// lockout makes room.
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
	if got := l.fullUntil["account and address"]; !got.Equal(firstEnd) {
		t.Fatalf("full until %v, want the end of the first lockout %v", got, firstEnd)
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
	c.advance(firstEnd.Sub(c.now()))
	fail(t, l, dn, "192.0.2.202")
	if _, tracked := l.state[l.key(dn, "192.0.2.202")]; !tracked {
		t.Fatal("no room after the first lockout ended")
	}
	if _, kept := l.state[l.key(dn, "192.0.2.0")]; kept {
		t.Fatal("the ended lockout was kept")
	}
}
