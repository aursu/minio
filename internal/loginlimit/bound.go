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
	"slices"
	"sync/atomic"
	"time"
)

// maxEntries bounds each table of a limiter: the accounts at addresses,
// the addresses and the accounts. Guesses from many addresses (IPv6 counts
// per /64) would otherwise grow them without bound, on every server of a
// cluster, since the servers share their failures. Measured: 50000
// addresses with one account each take about 33 MiB.
const maxEntries = 50000

// evictBatch is the share of a full table evicted at once, so that a
// guesser filling it does not cost a scan of the table per attempt.
const evictBatch = 10

// overflowLogInterval is how often a full table is logged at most.
const overflowLogInterval = time.Minute

var overflowLogger atomic.Pointer[func(error)]

// SetOverflowLogger makes the limiters report a table that is full of
// waits and lockouts, at most once per overflowLogInterval and limiter;
// nil reports nothing. log is called with a limiter's lock held: it must
// not block.
func SetOverflowLogger(log func(error)) {
	if log == nil {
		overflowLogger.Store(nil)
		return
	}
	overflowLogger.Store(&log)
}

// roomLocked reports whether a table of n entries, named name, can take a
// new one, with l.mu held. A full table is first swept; then evict drops
// its oldest entries that hold no wait or lockout, a tenth of the table at
// most, and returns when the first of those that hold one ends. When
// nothing can go, the new key is not tracked: its attempt is allowed and
// counted nowhere (fail open, as when sharing fails), and the table is
// logged. Until that first end no entry can go, so the table is not
// scanned again before it: a guesser filling it does not cost a scan per
// attempt.
func (l *Limiter) roomLocked(name string, n func() int, now time.Time, evict func(now time.Time, count int) (nextFree time.Time)) bool {
	if n() < l.maxEntries {
		return true
	}
	if now.Before(l.fullUntil[name]) {
		l.logOverflowLocked(name, now)
		return false
	}
	l.fullScans++
	l.nextSweep = 0 // sweep now
	l.sweepLocked(now)
	if n() < l.maxEntries {
		return true
	}
	nextFree := evict(now, max(1, l.maxEntries/evictBatch))
	if n() < l.maxEntries {
		return true
	}
	l.fullUntil[name] = nextFree
	l.logOverflowLocked(name, now)
	return false
}

// logOverflowLocked logs the full table name, at most once per
// overflowLogInterval, with l.mu held.
func (l *Limiter) logOverflowLocked(name string, now time.Time) {
	if log := overflowLogger.Load(); log != nil && !now.Before(l.overflowLoggedAt.Add(overflowLogInterval)) {
		l.overflowLoggedAt = now
		(*log)(fmt.Errorf("login limits: the %s table is full of %d waits and lockouts; new keys are not tracked", name, l.maxEntries))
	}
}

// evictOldest deletes from m at most count of its entries that hold no
// wait or lockout at now, oldest first, and returns when the first of the
// others ends. age returns an entry's time and the end of what it holds.
func evictOldest[K comparable, V any](m map[K]V, now time.Time, count int, age func(V) (at, holdsUntil time.Time)) (nextFree time.Time) {
	type candidate struct {
		key K
		at  time.Time
	}
	var candidates []candidate
	for k, v := range m {
		at, holdsUntil := age(v)
		if !now.Before(holdsUntil) {
			candidates = append(candidates, candidate{k, at})
		} else if nextFree.IsZero() || holdsUntil.Before(nextFree) {
			nextFree = holdsUntil
		}
	}
	slices.SortFunc(candidates, func(a, b candidate) int { return a.at.Compare(b.at) })
	for _, c := range candidates[:min(count, len(candidates))] {
		delete(m, c.key)
	}
	return nextFree
}

func (l *Limiter) roomForPairLocked(now time.Time) bool {
	return l.roomLocked("account and address", func() int { return len(l.state) }, now, func(now time.Time, count int) time.Time {
		return evictOldest(l.state, now, count, func(st *loginState) (time.Time, time.Time) {
			holds := st.next
			if st.inFlight && st.busyUntil.After(holds) {
				holds = st.busyUntil
			}
			return st.next, holds
		})
	})
}

func (l *Limiter) roomForAddressLocked(now time.Time) bool {
	return l.roomLocked("address", func() int { return len(l.addresses) }, now, func(now time.Time, count int) time.Time {
		return evictOldest(l.addresses, now, count, func(as *addressState) (time.Time, time.Time) {
			var last time.Time
			for _, at := range as.failed {
				if at.After(last) {
					last = at
				}
			}
			return last, as.lockedUntil
		})
	})
}

func (l *Limiter) roomForAccountLocked(now time.Time) bool {
	return l.roomLocked("account", func() int { return len(l.accounts) }, now, func(now time.Time, count int) time.Time {
		return evictOldest(l.accounts, now, count, func(ac *accountState) (time.Time, time.Time) {
			var last time.Time
			if n := len(ac.failures); n > 0 {
				last = ac.failures[n-1]
			}
			return last, ac.lockedUntil
		})
	})
}
