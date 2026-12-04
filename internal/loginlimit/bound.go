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
	"time"
)

// maxEntries bounds each table of a limiter: the accounts at addresses,
// the addresses and the accounts. Guesses from many addresses (IPv6 counts
// per /64) would otherwise grow them without bound, on every server of a
// cluster, since the servers share their failures. Measured: 50000
// addresses with one account each take about 39 MiB.
const maxEntries = 50000

// evictBatch is the share of a full table evicted at once, so that a
// guesser filling it does not cost a scan of the table per attempt.
const evictBatch = 10

// maxFullWait is how long a full table is left unscanned at most. Its
// entries can stop holding before the earliest end of what they hold: an
// attempt in flight reports, a shared success clears a wait.
const maxFullWait = time.Second

// overflowLogInterval is how often a full table is logged at most.
const overflowLogInterval = time.Minute

// table names a bounded table of a limiter.
type table int

const (
	tablePairs table = iota
	tableAddresses
	tableAccounts
	tableCount
)

var tableNames = [tableCount]string{"account and address", "address", "account"}

// tableBound is the state of one table's bound.
type tableBound struct {
	fullUntil time.Time // a table found full is not scanned again before
	loggedAt  time.Time // when the table was last logged full
}

// SetOverflowLogger makes the limiter report a table full of waits and
// lockouts, at most once per overflowLogInterval and table; nil reports
// nothing. log runs in a goroutine of its own, never under the limiter's
// lock, so it may block.
func (l *Limiter) SetOverflowLogger(log func(error)) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.overflowLog = log
}

// roomLocked reports whether table t, of n entries, can take a new one,
// with l.mu held. A full table is first swept; then evict drops its oldest
// entries that hold no wait or lockout, a tenth of the table at most, and
// returns when the first of those that hold one ends. When nothing can go,
// the key is not added to this table: its attempt is allowed, and the
// other tables still count it if they have room (fail open, as when
// sharing fails); the table is logged. It is not scanned again before the
// first end or maxFullWait, whichever comes first: a guesser filling it
// does not cost a scan per attempt.
func (l *Limiter) roomLocked(t table, n func() int, now time.Time, evict func(now time.Time, count int) (nextFree time.Time)) bool {
	if n() < l.maxEntries {
		return true
	}
	b := &l.bounds[t]
	if now.Before(b.fullUntil) {
		l.logOverflowLocked(t, now)
		return false
	}
	l.fullScans++
	// One call counts a failure in up to three tables, all at the same
	// now: a sweep at that now has left nothing for the next to drop.
	if !l.sweptAt.Equal(now) {
		l.nextSweep = 0 // sweep now
		l.sweepLocked(now)
	}
	if n() < l.maxEntries {
		return true
	}
	nextFree := evict(now, max(1, l.maxEntries/evictBatch))
	if n() < l.maxEntries {
		return true
	}
	b.fullUntil = now.Add(maxFullWait)
	if !nextFree.IsZero() && nextFree.Before(b.fullUntil) {
		b.fullUntil = nextFree
	}
	l.logOverflowLocked(t, now)
	return false
}

// logOverflowLocked logs table t full, at most once per
// overflowLogInterval, with l.mu held; the logger runs outside the lock.
func (l *Limiter) logOverflowLocked(t table, now time.Time) {
	b := &l.bounds[t]
	if l.overflowLog == nil || now.Before(b.loggedAt.Add(overflowLogInterval)) {
		return
	}
	b.loggedAt = now
	log := l.overflowLog
	err := fmt.Errorf("login limits: the %s table is full of %d waits and lockouts; new keys are not tracked in it", tableNames[t], l.maxEntries)
	go log(err)
}

// evictOldest deletes from m at most count of its entries that hold no
// wait or lockout at now, oldest first, and returns when the first of the
// others ends. age returns an entry's time and the end of what it holds.
func evictOldest[K comparable, V any](m map[K]V, now time.Time, count int, age func(V) (at, holdsUntil time.Time)) (nextFree time.Time) {
	type candidate struct {
		key K
		at  time.Time
	}
	// Not sized to the table: a table full of waits and lockouts, the
	// case scanned again and again, has no candidates at all.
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
	return l.roomLocked(tablePairs, func() int { return len(l.state) }, now, func(now time.Time, count int) time.Time {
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
	return l.roomLocked(tableAddresses, func() int { return len(l.addresses) }, now, func(now time.Time, count int) time.Time {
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
	return l.roomLocked(tableAccounts, func() int { return len(l.accounts) }, now, func(now time.Time, count int) time.Time {
		return evictOldest(l.accounts, now, count, func(ac *accountState) (time.Time, time.Time) {
			var last time.Time
			if n := len(ac.failures); n > 0 {
				last = ac.failures[n-1]
			}
			return last, ac.lockedUntil
		})
	})
}
