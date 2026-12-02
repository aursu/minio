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

// Package loginlimit limits password guessing: per account and client
// address, per address across accounts, and per account across addresses.
// LDAP logins and the SFTP and FTP logins of internal accounts use it.
package loginlimit

import (
	"fmt"
	"math"
	"net/netip"
	"sync"
	"time"
)

// Limits are the limits on password guessing (CVE-2026-33419).
type Limits struct {
	// Backoff is the wait after the first failure of an account at an
	// address before the next try.
	Backoff time.Duration
	// BackoffFactor multiplies the wait after every further failure; 1
	// keeps it at Backoff.
	BackoffFactor float64
	// MaxFailures is the number of failures in a row that locks the
	// account out for the address; 0 turns this limit off.
	MaxFailures int
	// Lockout is how long such a lockout lasts. Failures are also
	// forgotten once Lockout has passed after the last wait ended.
	Lockout time.Duration

	// MaxAccountsPerAddress is the number of different accounts that may
	// fail from one address within AddressLockout before the address is
	// locked out for every account (password spraying); 0 turns this
	// limit off.
	MaxAccountsPerAddress int
	// AddressLockout is how long an address lockout lasts, and how long a
	// failed account counts against its address.
	AddressLockout time.Duration

	// MaxFailuresPerAccount is the number of failures of one account, from
	// any addresses, within AccountWindow that locks the account out for
	// every address for AccountWindow (many addresses guessing one
	// password); 0 turns this limit off.
	MaxFailuresPerAccount int
	AccountWindow         time.Duration
}

// loginKey is one account, by the name its password check uses, at one
// client address.
type loginKey struct {
	account string
	addr    string
}

type loginState struct {
	failures int       // in a row, since the last success or lockout
	next     time.Time // no attempt before this
}

type addressState struct {
	failed      map[string]time.Time // account: its last failure
	lockedUntil time.Time
}

type accountState struct {
	failures    []time.Time // within AccountWindow, oldest first
	lockedUntil time.Time
}

// Limiter enforces Limits. It is safe for concurrent use. Its state is in
// memory and per server: a restart, or a change of the configuration that
// holds its limits, forgets it.
type Limiter struct {
	limits Limits
	now    func() time.Time

	mu        sync.Mutex
	state     map[loginKey]*loginState
	addresses map[string]*addressState
	accounts  map[string]*accountState
	nextSweep int
}

const minSweep = 1024

// New returns a Limiter that enforces limits, with no state yet.
func New(limits Limits) *Limiter {
	return &Limiter{
		limits:    limits,
		now:       time.Now,
		state:     make(map[loginKey]*loginState),
		addresses: make(map[string]*addressState),
		accounts:  make(map[string]*accountState),
		nextSweep: minSweep,
	}
}

// key returns the key for account at addr. IPv6 addresses count per /64,
// the smallest network a client is usually given, so that a client cannot
// start afresh by changing its address within its own network.
func (l *Limiter) key(account, addr string) loginKey {
	if a, err := netip.ParseAddr(addr); err == nil {
		if a = a.Unmap(); a.Is6() {
			addr = netip.PrefixFrom(a, 64).Masked().String()
		} else {
			addr = a.String()
		}
	}
	return loginKey{account: account, addr: addr}
}

func (l *Limiter) pairLimit() bool    { return l != nil && l.limits.MaxFailures > 0 }
func (l *Limiter) addressLimit() bool { return l != nil && l.limits.MaxAccountsPerAddress > 0 }
func (l *Limiter) accountLimit() bool { return l != nil && l.limits.MaxFailuresPerAccount > 0 }
func (l *Limiter) anyLimit() bool     { return l.pairLimit() || l.addressLimit() || l.accountLimit() }

// Attempt asks whether account may try a password from addr now. If so,
// the wait that would follow a failure is reserved at once, so that
// concurrent attempts are refused instead of all reaching the password
// check before the first failure is counted. Otherwise it returns how long
// to wait.
func (l *Limiter) Attempt(account, addr string) (ok bool, wait time.Duration) {
	if !l.anyLimit() {
		return true, 0
	}
	k := l.key(account, addr)

	l.mu.Lock()
	defer l.mu.Unlock()
	// Read under the lock, so that time never runs backwards between
	// the states that concurrent callers record.
	now := l.now()
	return l.attemptLocked(k, now)
}

// Check runs verify, a password check, and the limits as one step: whether
// account may try from addr now, the check, and its result. It holds the
// limiter's lock throughout, so concurrent checks see each other's results:
// the right password is never refused only because another check of the
// same account is in progress, as it can be between Attempt and Succeeded.
// verify must therefore be quick and local, such as a comparison in
// memory, never a network call, and must not use the limiter. Check returns
// whether the attempt was allowed and verify passed, and, when a failure
// starts a lockout, its description for the server log.
func (l *Limiter) Check(account, addr string, verify func() bool) (ok bool, lockout string) {
	if !l.anyLimit() {
		return verify(), ""
	}
	k := l.key(account, addr)

	l.mu.Lock()
	defer l.mu.Unlock()
	// Read under the lock, so that time never runs backwards between
	// the states that concurrent callers record.
	now := l.now()
	if allowed, _ := l.attemptLocked(k, now); !allowed {
		return false, ""
	}
	if !verify() {
		return false, l.failedLocked(k, now)
	}
	l.succeededLocked(k)
	return true, ""
}

// attemptLocked is Attempt, with l.mu held.
func (l *Limiter) attemptLocked(k loginKey, now time.Time) (ok bool, wait time.Duration) {
	if as := l.addresses[k.addr]; as != nil && now.Before(as.lockedUntil) {
		return false, as.lockedUntil.Sub(now)
	}
	if ac := l.accounts[k.account]; ac != nil && now.Before(ac.lockedUntil) {
		return false, ac.lockedUntil.Sub(now)
	}
	if !l.pairLimit() {
		return true, 0
	}
	st := l.state[k]
	if st != nil && l.expired(st, now) {
		st = nil
	}
	if st != nil && now.Before(st.next) {
		return false, st.next.Sub(now)
	}
	if st == nil {
		// Sweep before the new state is in the map: until its wait is
		// set below, it would look expired and be swept.
		l.sweepLocked(now)
		st = &loginState{}
		l.state[k] = st
	}
	st.next = now.Add(l.waitAfter(st.failures + 1))
	return true, 0
}

// Failed records a failed attempt. When the failure starts a lockout, it
// returns a description of it, for the server log.
func (l *Limiter) Failed(account, addr string) (lockout string) {
	if !l.anyLimit() {
		return ""
	}
	k := l.key(account, addr)

	l.mu.Lock()
	defer l.mu.Unlock()
	// Read under the lock, so that time never runs backwards between
	// the states that concurrent callers record.
	now := l.now()
	return l.failedLocked(k, now)
}

// failedLocked is Failed, with l.mu held.
func (l *Limiter) failedLocked(k loginKey, now time.Time) (lockout string) {
	account := k.account
	if l.pairLimit() {
		st := l.state[k]
		if st == nil {
			st = &loginState{}
			l.state[k] = st
		}
		st.failures++
		if st.failures >= l.limits.MaxFailures {
			st.failures = 0
			st.next = now.Add(l.limits.Lockout)
			lockout = fmt.Sprintf("%s from %s locked out for %v after %d failures",
				account, k.addr, l.limits.Lockout, l.limits.MaxFailures)
		} else {
			st.next = now.Add(l.waitAfter(st.failures))
		}
	}
	if l.addressLimit() {
		as := l.addresses[k.addr]
		if as == nil {
			l.sweepLocked(now) // before the new, still empty state is in the map
			as = &addressState{failed: make(map[string]time.Time)}
			l.addresses[k.addr] = as
		}
		l.forgetOldFailures(as, now)
		as.failed[account] = now
		if len(as.failed) >= l.limits.MaxAccountsPerAddress {
			as.lockedUntil = now.Add(l.limits.AddressLockout)
			clear(as.failed)
			if lockout != "" {
				lockout += "; "
			}
			lockout += fmt.Sprintf("address %s locked out for %v after failures on %d accounts",
				k.addr, l.limits.AddressLockout, l.limits.MaxAccountsPerAddress)
		}
	}
	if l.accountLimit() {
		ac := l.accounts[account]
		if ac == nil {
			l.sweepLocked(now) // before the new, still empty state is in the map
			ac = &accountState{}
			l.accounts[account] = ac
		}
		l.forgetOldAccountFailures(ac, now)
		ac.failures = append(ac.failures, now)
		if len(ac.failures) >= l.limits.MaxFailuresPerAccount {
			ac.lockedUntil = now.Add(l.limits.AccountWindow)
			ac.failures = nil
			if lockout != "" {
				lockout += "; "
			}
			lockout += fmt.Sprintf("%s locked out from every address for %v after %d failures within %v",
				account, l.limits.AccountWindow, l.limits.MaxFailuresPerAccount, l.limits.AccountWindow)
		}
	}
	return lockout
}

// Succeeded forgets the failures of account at addr. The account no longer
// counts against the address either; the other accounts that failed there
// still do, so that a guesser cannot clear them with an account of its own.
// The failures of the account from other addresses still count too: a
// success of the owner during an attack would otherwise give the attackers
// a fresh count.
func (l *Limiter) Succeeded(account, addr string) {
	if !l.anyLimit() {
		return
	}
	k := l.key(account, addr)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.succeededLocked(k)
}

// succeededLocked is Succeeded, with l.mu held.
func (l *Limiter) succeededLocked(k loginKey) {
	delete(l.state, k)
	if as := l.addresses[k.addr]; as != nil {
		delete(as.failed, k.account)
	}
}

// waitAfter returns the wait after failure number n of a row: Backoff,
// multiplied by BackoffFactor for each failure after the first, never more
// than Lockout. The failure that reaches MaxFailures waits Lockout.
func (l *Limiter) waitAfter(n int) time.Duration {
	if n >= l.limits.MaxFailures {
		return l.limits.Lockout
	}
	lockout := float64(l.limits.Lockout)
	wait := float64(l.limits.Backoff)
	for i := 1; i < n && wait < lockout; i++ {
		wait *= l.limits.BackoffFactor
	}
	// Cap before the conversion: a float64 beyond the int64 range, or NaN,
	// converts to an implementation-defined Duration (math.MinInt64 on
	// amd64), which would end the wait at once and forget the failures.
	if math.IsNaN(wait) || wait >= lockout {
		return l.limits.Lockout
	}
	return time.Duration(wait)
}

// expired reports whether st can be forgotten: its wait ended at least
// Lockout ago.
func (l *Limiter) expired(st *loginState, now time.Time) bool {
	return !now.Before(st.next.Add(l.limits.Lockout))
}

// forgetOldFailures drops the accounts that failed at an address longer
// than AddressLockout ago.
func (l *Limiter) forgetOldFailures(as *addressState, now time.Time) {
	for account, at := range as.failed {
		if !now.Before(at.Add(l.limits.AddressLockout)) {
			delete(as.failed, account)
		}
	}
}

// forgetOldAccountFailures drops the failures of an account older than
// AccountWindow.
func (l *Limiter) forgetOldAccountFailures(ac *accountState, now time.Time) {
	i := 0
	for i < len(ac.failures) && !now.Before(ac.failures[i].Add(l.limits.AccountWindow)) {
		i++
	}
	ac.failures = ac.failures[i:]
}

func (l *Limiter) size() int { return len(l.state) + len(l.addresses) + len(l.accounts) }

// sweepLocked drops expired states once the maps have doubled since the
// last sweep, so that memory follows the number of live states. It is
// called before a new state is added.
func (l *Limiter) sweepLocked(now time.Time) {
	if l.size() < l.nextSweep {
		return
	}
	for k, st := range l.state {
		if l.expired(st, now) {
			delete(l.state, k)
		}
	}
	for addr, as := range l.addresses {
		l.forgetOldFailures(as, now)
		if len(as.failed) == 0 && !now.Before(as.lockedUntil) {
			delete(l.addresses, addr)
		}
	}
	for account, ac := range l.accounts {
		l.forgetOldAccountFailures(ac, now)
		if len(ac.failures) == 0 && !now.Before(ac.lockedUntil) {
			delete(l.accounts, account)
		}
	}
	l.nextSweep = max(minSweep, 2*l.size())
}
