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
	"errors"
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

	// MaxWaiting is the number of attempts of one account at one address
	// that Attempt lets wait for the result of the attempt in flight,
	// instead of refusing them; 0 refuses them at once. Check never waits.
	MaxWaiting int
	// MaxWait is how long such an attempt waits at most.
	MaxWait time.Duration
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

	// An attempt in flight: Attempt allowed it, and none of Failed,
	// Succeeded and Abandon has reported its result yet. done is closed
	// when one does; the attempts waiting for it then try again.
	inFlight  bool
	done      chan struct{}
	busyUntil time.Time // an attempt that never reports is forgotten then
}

// inFlightTimeout is how long an attempt in flight holds its account and
// address when its result is never reported. A result must be reported
// before it: Failed, Succeeded and Abandon end whichever attempt of the
// pair is in flight, so a result reported later would end the next one.
// The LDAP login reports after a single request, which minio/pkg limits
// to 30 s.
const inFlightTimeout = time.Minute

type addressState struct {
	failed      map[string]time.Time // account: its last failure
	lockedUntil time.Time
}

type accountState struct {
	failures    []time.Time // within AccountWindow, oldest first
	lockedUntil time.Time
}

// Limiter enforces Limits. It is safe for concurrent use. Its state is in
// memory: a restart, or a change of the configuration that holds its
// limits, forgets it. The servers of a cluster share their failures and
// successes through SetPublisher and Apply; without them each server
// counts only the logins it receives.
type Limiter struct {
	limits          Limits
	now             func() time.Time
	inFlightTimeout time.Duration

	mu        sync.Mutex
	state     map[loginKey]*loginState
	addresses map[string]*addressState
	accounts  map[string]*accountState
	nextSweep int
	sweptAt   time.Time // when sweepLocked last went through the tables
	sweeps    int       // how often it did, for the tests
	// waiting counts the attempts of a pair waiting in Attempt. It is per
	// pair, not per loginState: a success deletes the state, and the
	// attempts it wakes keep their places for the attempt that comes next.
	waiting map[loginKey]int
	// publish, if set, is given every local failure, and every local
	// success of an account and address with failures, for the other
	// servers (SetPublisher).
	publish func(Event)
	// maxEntries bounds each table; bounds holds each table's bound
	// state; overflowLog reports a full table (bound.go).
	maxEntries  int
	bounds      [tableCount]tableBound
	overflowLog func(error)
	fullScans   int // scans of full tables, for the tests
}

const minSweep = 1024

// EventKind is the result an Event reports.
type EventKind uint8

// The results the servers of a cluster share.
const (
	EventFailed EventKind = iota + 1
	EventSucceeded
)

// Event is the result of a login on another server of the cluster, for
// Apply: a failure, or a success that clears the failures of the account
// at the address. Addr is the address as the limiter counts it (IPv6 per
// /64).
type Event struct {
	Kind    EventKind
	Account string
	Addr    string
}

// errInvalidEvent is Apply's answer to an event it cannot apply.
var errInvalidEvent = errors.New("invalid login limit event")

// SetPublisher makes the limiter give publish every failure it records
// itself, and every success of an account and address with failures, so
// that the other servers of the cluster can Apply them. publish is called
// with the limiter's lock held: it must not block, and must not call a
// limiter.
func (l *Limiter) SetPublisher(publish func(Event)) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.publish = publish
}

// Apply applies the result of a login on another server: a failure counts
// as one here, with its waits and lockouts, and a success clears the
// failures of the account at the address, as Failed and Succeeded do. It
// differs from them in two ways: it does not end an attempt in flight
// here, which reports its own result; and it does not publish. When a
// shared failure starts a lockout here, Apply describes it, for the server
// log, as Failed does: the failures of a guesser that a load balancer
// spreads over the servers may reach a limit on none of them alone, so no
// other server logs it. It refuses an event it cannot apply.
func (l *Limiter) Apply(e Event) (lockout string, err error) {
	if e.Account == "" || e.Addr == "" || (e.Kind != EventFailed && e.Kind != EventSucceeded) {
		return "", errInvalidEvent
	}
	if !l.anyLimit() {
		return "", nil
	}
	k := l.key(e.Account, e.Addr)

	l.mu.Lock()
	defer l.mu.Unlock()
	if e.Kind == EventFailed {
		return l.countFailureLocked(k, l.now()), nil
	}
	l.clearFailuresLocked(k)
	return "", nil
}

// New returns a Limiter that enforces limits, with no state yet.
func New(limits Limits) *Limiter {
	return &Limiter{
		limits:          limits,
		now:             time.Now,
		inFlightTimeout: inFlightTimeout,
		state:           make(map[loginKey]*loginState),
		addresses:       make(map[string]*addressState),
		accounts:        make(map[string]*accountState),
		nextSweep:       minSweep,
		waiting:         make(map[loginKey]int),
		maxEntries:      maxEntries,
	}
}

// key returns the key for account at addr. IPv6 addresses count per /64,
// the smallest network a client is usually given, so that a client cannot
// start afresh by changing its address within its own network. A key's
// address gives the same key again: the servers of a cluster share
// addresses as counted (Event.Addr), and a /64 is not an address to
// parse, so it is kept as it is.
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

// Attempt asks whether account may try a password from addr now; if not,
// it returns how long to wait. An allowed attempt is in flight until the
// caller reports its result with Failed, Succeeded or Abandon, and must
// report it.
//
// While an attempt of the same account and address is in flight, another
// one waits for its result, up to MaxWaiting of them for at most MaxWait,
// and then tries again: after a success it goes ahead, after a failure it
// meets the wait that follows. So the parallel logins of an honest client
// are not refused, and a parallel burst of guesses still reaches the
// password check one at a time. An attempt that cannot wait is refused,
// with the wait that would follow a failure.
func (l *Limiter) Attempt(account, addr string) (ok bool, wait time.Duration) {
	if !l.anyLimit() {
		return true, 0
	}
	k := l.key(account, addr)

	l.mu.Lock()
	defer l.mu.Unlock()
	var waitStart time.Time // real time: the wait is a real one
	for {
		ok, wait, busy := l.attemptLocked(k, l.now(), true)
		if busy == nil {
			return ok, wait
		}
		if waitStart.IsZero() {
			// A new attempt takes a place, if one is free; an attempt
			// woken up keeps its own until it leaves.
			if l.waiting[k] >= l.limits.MaxWaiting || l.limits.MaxWait <= 0 {
				return false, wait
			}
			l.waiting[k]++
			defer l.stopWaitingLocked(k) // runs before the unlock
			waitStart = time.Now()
		}
		remaining := l.limits.MaxWait - time.Since(waitStart)
		if remaining <= 0 {
			return false, wait
		}
		done := busy.done
		l.mu.Unlock()
		timer := time.NewTimer(remaining)
		select {
		case <-done:
		case <-timer.C:
		}
		timer.Stop()
		l.mu.Lock()
	}
}

// stopWaitingLocked gives up the place of an attempt that waited, with
// l.mu held.
func (l *Limiter) stopWaitingLocked(k loginKey) {
	if n := l.waiting[k] - 1; n > 0 {
		l.waiting[k] = n
	} else {
		delete(l.waiting, k)
	}
}

// Abandon reports that an attempt allowed by Attempt ended without a
// verdict on the password, such as a lost connection to the LDAP server:
// nothing is counted, and the attempts waiting for it go ahead.
func (l *Limiter) Abandon(account, addr string) {
	if !l.pairLimit() {
		return
	}
	k := l.key(account, addr)
	l.mu.Lock()
	defer l.mu.Unlock()
	if st := l.state[k]; st != nil {
		st.release()
	}
}

// release ends the attempt in flight, if any, and wakes its waiters.
func (st *loginState) release() {
	if st.inFlight {
		st.inFlight = false
		close(st.done)
		st.done = nil
	}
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
	if allowed, _, _ := l.attemptLocked(k, now, false); !allowed {
		return false, ""
	}
	if !verify() {
		return false, l.failedLocked(k, now)
	}
	l.succeededLocked(k)
	return true, ""
}

// attemptLocked is one try of Attempt, with l.mu held. When an attempt of
// the same account and address is in flight, it refuses and returns that
// state as busy, so that Attempt can wait for it. An allowed attempt is
// put in flight when hold is set; Check does not, as it reports the
// result under the same lock, and a check that panics must leave nothing
// in flight.
func (l *Limiter) attemptLocked(k loginKey, now time.Time, hold bool) (ok bool, wait time.Duration, busy *loginState) {
	if as := l.addresses[k.addr]; as != nil && now.Before(as.lockedUntil) {
		return false, as.lockedUntil.Sub(now), nil
	}
	if ac := l.accounts[k.account]; ac != nil && now.Before(ac.lockedUntil) {
		return false, ac.lockedUntil.Sub(now), nil
	}
	if !l.pairLimit() {
		return true, 0, nil
	}
	st := l.state[k]
	if st != nil && st.inFlight {
		if now.Before(st.busyUntil) {
			return false, l.waitAfter(st.failures + 1), st
		}
		st.release() // its result was never reported
	}
	if st != nil && l.expired(st, now) {
		st = nil
	}
	if st != nil && now.Before(st.next) {
		return false, st.next.Sub(now), nil
	}
	if st == nil {
		// Sweep before the new state is in the map: until it is in
		// flight, it would look expired and be swept.
		l.sweepLocked(now)
		if !l.roomForPairLocked(now) {
			return true, 0, nil // not tracked (bound.go)
		}
		st = &loginState{}
		l.state[k] = st
	}
	if hold {
		st.inFlight, st.done, st.busyUntil = true, make(chan struct{}), now.Add(l.inFlightTimeout)
	}
	return true, 0, nil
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

// failedLocked is Failed, with l.mu held: it counts the failure, ends the
// attempt in flight and publishes the failure. It counts first: expired
// keeps the failures of a state whose attempt is in flight, so an attempt
// that outlasts Lockout does not make its own failure the first of a new
// row.
func (l *Limiter) failedLocked(k loginKey, now time.Time) (lockout string) {
	st := l.state[k]
	lockout = l.countFailureLocked(k, now)
	if st != nil {
		st.release()
	}
	if l.publish != nil {
		l.publish(Event{Kind: EventFailed, Account: k.account, Addr: k.addr})
	}
	return lockout
}

// countFailureLocked counts a failure of k at now against every limit,
// with l.mu held, and describes the lockout it starts, if any.
func (l *Limiter) countFailureLocked(k loginKey, now time.Time) (lockout string) {
	account := k.account
	if st := l.state[k]; l.pairLimit() && (st != nil || l.roomForPairLocked(now)) {
		if st == nil {
			// A server that only receives the failures of others (Apply)
			// adds states here, never in attemptLocked: sweep here too.
			l.sweepLocked(now)
			st = &loginState{}
			l.state[k] = st
		} else if l.expired(st, now) {
			// Not swept yet: its failures are forgotten, as attemptLocked
			// forgets them for a local attempt. A shared failure (Apply)
			// meets such a state without an attempt here.
			st.failures, st.next = 0, time.Time{}
		}
		st.failures++
		if st.failures >= l.limits.MaxFailures {
			st.failures = 0
			st.next = now.Add(l.limits.Lockout)
			lockout = fmt.Sprintf("%s from %s locked out for %v after %d failures",
				account, k.addr, l.limits.Lockout, l.limits.MaxFailures)
		} else if next := now.Add(l.waitAfter(st.failures)); next.After(st.next) {
			// A failure never shortens a wait or lockout in force: one
			// shared by another server, or reported by an attempt that was
			// in flight, can arrive during a lockout.
			st.next = next
		}
	}
	if as := l.addresses[k.addr]; l.addressLimit() && (as != nil || l.roomForAddressLocked(now)) {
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
	if ac := l.accounts[account]; l.accountLimit() && (ac != nil || l.roomForAccountLocked(now)) {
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

// succeededLocked is Succeeded, with l.mu held: it ends the attempt in
// flight, clears the failures and, when there were any, publishes the
// success.
func (l *Limiter) succeededLocked(k loginKey) {
	st := l.state[k]
	if st != nil {
		st.release()
	}
	_, failedAtAddress := l.addresses[k.addr].failedAccount(k.account)
	hadFailures := failedAtAddress || (st != nil && (st.failures > 0 || !st.next.IsZero()))
	l.clearFailuresLocked(k)
	if hadFailures && l.publish != nil {
		l.publish(Event{Kind: EventSucceeded, Account: k.account, Addr: k.addr})
	}
}

// failedAccount reports whether account failed at the address; as may be
// nil.
func (as *addressState) failedAccount(account string) (time.Time, bool) {
	if as == nil {
		return time.Time{}, false
	}
	at, ok := as.failed[account]
	return at, ok
}

// clearFailuresLocked forgets the failures of k, with l.mu held. An
// attempt still in flight keeps its state, without the failures, so that
// the attempts waiting for it are woken when it reports.
func (l *Limiter) clearFailuresLocked(k loginKey) {
	if st := l.state[k]; st != nil && st.inFlight {
		st.failures, st.next = 0, time.Time{}
	} else {
		delete(l.state, k)
	}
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
	if st.inFlight && now.Before(st.busyUntil) {
		return false
	}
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
			st.release() // wake the attempts waiting for a lost one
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
	l.sweptAt = now
	l.sweeps++
}
