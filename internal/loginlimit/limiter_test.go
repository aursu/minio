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
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// clock is a fake time source for the limiter.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func testLimiter(limits Limits) (*Limiter, *clock) {
	c := &clock{t: time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)}
	l := New(limits)
	l.now = c.now
	return l, c
}

// defaultLimits are the defaults, without the address limit, which has
// tests of its own.
var defaultLimits = Limits{Backoff: time.Second, BackoffFactor: 2, MaxFailures: 10, Lockout: 15 * time.Minute}

const dn, addr = "uid=dillon,ou=people,dc=min,dc=io", "192.0.2.1"

// fail makes one failed attempt that must be allowed, and returns whether
// it started a lockout.
func fail(t *testing.T, l *Limiter, account, addr string) bool {
	t.Helper()
	if ok, wait := l.Attempt(account, addr); !ok {
		t.Fatalf("attempt refused, wait %v", wait)
	}
	return l.Failed(account, addr) != ""
}

func wantWait(t *testing.T, l *Limiter, account, addr string, want time.Duration) {
	t.Helper()
	ok, wait := l.Attempt(account, addr)
	if want == 0 {
		if !ok {
			t.Fatalf("attempt refused, wait %v; want allowed", wait)
		}
		return
	}
	if ok || wait != want {
		t.Fatalf("attempt: ok %v, wait %v; want refused, wait %v", ok, wait, want)
	}
}

func TestLoginLimiterBackoffAndLockout(t *testing.T) {
	l, c := testLimiter(defaultLimits)
	for n := 1; n <= 9; n++ {
		if fail(t, l, dn, addr) {
			t.Fatalf("failure %d started a lockout", n)
		}
		want := time.Second << (n - 1) // 1s, 2s, 4s ... 256s
		wantWait(t, l, dn, addr, want)
		c.advance(want - time.Millisecond)
		wantWait(t, l, dn, addr, time.Millisecond)
		c.advance(time.Millisecond)
	}
	if !fail(t, l, dn, addr) {
		t.Fatal("failure 10 did not start a lockout")
	}
	wantWait(t, l, dn, addr, 15*time.Minute)
	c.advance(15 * time.Minute)

	// After the lockout the count starts again.
	if fail(t, l, dn, addr) {
		t.Fatal("first failure after the lockout started another")
	}
	wantWait(t, l, dn, addr, time.Second)
}

// An attempt that takes longer than Lockout keeps the failures before it:
// its failure is counted while it is still in flight.
func TestLoginLimiterSlowAttemptKeepsFailures(t *testing.T) {
	limits := Limits{Backoff: time.Second, BackoffFactor: 1, MaxFailures: 3, Lockout: 10 * time.Second}
	l, c := testLimiter(limits)
	for n := 1; n <= 3; n++ {
		if ok, wait := l.Attempt(dn, addr); !ok {
			t.Fatalf("attempt %d refused, wait %v", n, wait)
		}
		c.advance(11 * time.Second) // the attempt outlasts Lockout
		if locked := l.Failed(dn, addr) != ""; locked != (n == 3) {
			t.Fatalf("failure %d: lockout %v, want %v", n, locked, n == 3)
		}
		c.advance(time.Second)
	}
}

func TestLoginLimiterStaticPeriod(t *testing.T) {
	limits := defaultLimits
	limits.BackoffFactor = 1
	l, c := testLimiter(limits)
	for range 5 {
		fail(t, l, dn, addr)
		wantWait(t, l, dn, addr, time.Second)
		c.advance(time.Second)
	}
}

func TestLoginLimiterWaitCapped(t *testing.T) {
	limits := defaultLimits
	limits.BackoffFactor = 1000
	l, c := testLimiter(limits)
	fail(t, l, dn, addr)
	c.advance(time.Second)
	fail(t, l, dn, addr)
	c.advance(1000 * time.Second)
	fail(t, l, dn, addr)
	wantWait(t, l, dn, addr, 15*time.Minute) // 1e6 s, capped
}

// A wait beyond the Duration range, or NaN (Parse refuses a NaN factor, a
// Limits value can still hold one), is capped at Lockout too, instead of
// converting to a negative Duration that ends the wait and forgets the
// failures.
func TestLoginLimiterWaitOverflow(t *testing.T) {
	for _, factor := range []float64{1e10, 1e308, math.NaN()} {
		limits := defaultLimits
		limits.BackoffFactor = factor
		limits.MaxFailures = 3
		l, c := testLimiter(limits)
		if got := l.waitAfter(2); got != limits.Lockout {
			t.Fatalf("factor %v: wait after failure 2 is %v, want %v", factor, got, limits.Lockout)
		}
		// Three failures, each after its wait, still lock the account out.
		fail(t, l, dn, addr)
		c.advance(time.Second)
		fail(t, l, dn, addr)
		c.advance(limits.Lockout)
		if !fail(t, l, dn, addr) {
			t.Fatalf("factor %v: failure 3 did not start a lockout", factor)
		}
		wantWait(t, l, dn, addr, limits.Lockout)
	}
}

// An attempt reserves the wait at once: a concurrent attempt is refused
// before the first one has a result.
func TestLoginLimiterConcurrentAttempts(t *testing.T) {
	l, _ := testLimiter(defaultLimits)
	wantWait(t, l, dn, addr, 0)
	wantWait(t, l, dn, addr, time.Second)

	// The attempt that would reach MaxFailures reserves the lockout.
	l, c := testLimiter(defaultLimits)
	for n := 1; n <= 9; n++ {
		fail(t, l, dn, addr)
		c.advance(time.Second << (n - 1))
	}
	wantWait(t, l, dn, addr, 0)
	wantWait(t, l, dn, addr, 15*time.Minute)
}

// simultaneously runs check in n goroutines released at once.
func simultaneously(n int, check func()) {
	var start, done sync.WaitGroup
	start.Add(1)
	for range n {
		done.Go(func() {
			start.Wait()
			check()
		})
	}
	start.Done()
	done.Wait()
}

// Check is one step: the parallel logins of one client with the right
// password are never refused, which Attempt and Succeeded allow between
// them; a parallel burst of wrong passwords still reaches the check once.
func TestLoginLimiterCheckConcurrent(t *testing.T) {
	l := New(defaultLimits)
	var refused atomic.Int64
	for range 2000 {
		simultaneously(8, func() {
			if ok, _ := l.Check(dn, addr, func() bool { return true }); !ok {
				refused.Add(1)
			}
		})
	}
	if n := refused.Load(); n != 0 {
		t.Fatalf("%d of 16000 parallel right-password logins refused", n)
	}

	l, _ = testLimiter(defaultLimits) // a clock that stands still
	var verified atomic.Int64
	simultaneously(8, func() {
		l.Check(dn, addr, func() bool { verified.Add(1); return false })
	})
	if n := verified.Load(); n != 1 {
		t.Fatalf("a parallel burst of 8 wrong passwords reached the check %d times, want 1", n)
	}
}

func TestLoginLimiterSuccessForgets(t *testing.T) {
	l, c := testLimiter(defaultLimits)
	for n := 1; n <= 5; n++ {
		fail(t, l, dn, addr)
		c.advance(time.Second << (n - 1))
	}
	wantWait(t, l, dn, addr, 0)
	l.Succeeded(dn, addr)
	fail(t, l, dn, addr)
	wantWait(t, l, dn, addr, time.Second)
}

func TestLoginLimiterKeys(t *testing.T) {
	l, _ := testLimiter(defaultLimits)
	fail(t, l, dn, addr)

	// Another address, and another account, are not affected.
	wantWait(t, l, dn, "192.0.2.2", 0)
	wantWait(t, l, "uid=other,dc=min,dc=io", addr, 0)

	// IPv4-mapped IPv6 is the IPv4 address.
	wantWait(t, l, dn, "::ffff:"+addr, time.Second)

	// IPv6 counts per /64.
	fail(t, l, dn, "2001:db8:1:2::1")
	wantWait(t, l, dn, "2001:db8:1:2:ffff::9", time.Second)
	wantWait(t, l, dn, "2001:db8:1:3::1", 0)
}

func TestLoginLimiterForgets(t *testing.T) {
	l, c := testLimiter(defaultLimits)
	for n := 1; n <= 5; n++ {
		fail(t, l, dn, addr)
		c.advance(time.Second << (n - 1))
	}
	// The wait after failure 5 (16s) has ended; once a lockout's length
	// more has passed, the failures are forgotten.
	c.advance(15*time.Minute - time.Millisecond)
	fail(t, l, dn, addr)
	wantWait(t, l, dn, addr, 32*time.Second)

	c.advance(32*time.Second + 15*time.Minute)
	fail(t, l, dn, addr)
	wantWait(t, l, dn, addr, time.Second)
}

func TestLoginLimiterDisabled(t *testing.T) {
	limits := defaultLimits
	limits.MaxFailures = 0
	l, _ := testLimiter(limits)
	for range 100 {
		fail(t, l, dn, addr)
	}
	wantWait(t, l, dn, addr, 0)
	if l.size() != 0 {
		t.Fatalf("disabled limiter keeps %d states", l.size())
	}

	var none *Limiter
	if ok, _ := none.Attempt(dn, addr); !ok || none.Failed(dn, addr) != "" {
		t.Fatal("a nil limiter must allow everything")
	}
	none.Succeeded(dn, addr)
	none.Abandon(dn, addr)

	// Check on a disabled or nil limiter only runs the check.
	for _, lim := range []*Limiter{l, none} {
		if ok, lockout := lim.Check(dn, addr, func() bool { return true }); !ok || lockout != "" {
			t.Fatal("Check refused the right password without limits")
		}
		if ok, _ := lim.Check(dn, addr, func() bool { return false }); ok {
			t.Fatal("Check accepted a wrong password without limits")
		}
	}
}

func TestLoginLimiterSweep(t *testing.T) {
	l, c := testLimiter(defaultLimits)
	for i := range minSweep {
		fail(t, l, dn, fmt.Sprintf("10.0.%d.%d", i/256, i%256))
	}
	if l.nextSweep != minSweep || len(l.state) != minSweep {
		t.Fatalf("%d states, next sweep at %d", len(l.state), l.nextSweep)
	}
	c.advance(time.Hour)
	fail(t, l, dn, addr) // one more state, which sweeps: every other one has expired
	if len(l.state) != 1 {
		t.Fatalf("%d states after the sweep, want 1", len(l.state))
	}
	if l.nextSweep != minSweep {
		t.Fatalf("next sweep at %d, want %d", l.nextSweep, minSweep)
	}
}

// The attempt that triggers a sweep keeps its reservation: the new state
// must not be swept as expired before its wait is set.
func TestLoginLimiterSweepKeepsNewState(t *testing.T) {
	l, _ := testLimiter(defaultLimits)
	l.nextSweep = 1
	wantWait(t, l, dn, addr, 0) // sweeps
	wantWait(t, l, dn, addr, time.Second)
}

var addressLimits = Limits{
	Backoff: time.Second, BackoffFactor: 2, MaxFailures: 10, Lockout: 15 * time.Minute,
	MaxAccountsPerAddress: 3, AddressLockout: 15 * time.Minute,
}

func account(i int) string { return fmt.Sprintf("uid=user%d,ou=people,dc=min,dc=io", i) }

// Failures on MaxAccountsPerAddress different accounts lock the address out
// for every account, other addresses not.
func TestLoginLimiterAddressLockout(t *testing.T) {
	l, c := testLimiter(addressLimits)
	fail(t, l, account(1), addr)
	fail(t, l, account(1), "192.0.2.2") // another address does not count here
	c.advance(time.Second)
	fail(t, l, account(1), addr) // the same account twice counts once
	fail(t, l, account(2), addr)
	if lockout := func() string { l.Attempt(account(3), addr); return l.Failed(account(3), addr) }(); lockout == "" {
		t.Fatal("failures on 3 accounts did not lock the address out")
	}
	wantWait(t, l, account(4), addr, 15*time.Minute)
	wantWait(t, l, dn, addr, 15*time.Minute)
	wantWait(t, l, account(4), "192.0.2.2", 0)

	// IPv6: the lockout covers the /64.
	for i := 1; i <= 3; i++ {
		fail(t, l, account(i), fmt.Sprintf("2001:db8:1:2::%d", i))
	}
	wantWait(t, l, account(9), "2001:db8:1:2:ffff::1", 15*time.Minute)

	c.advance(15 * time.Minute)
	wantWait(t, l, account(4), addr, 0)
}

// An account counts against its address for AddressLockout only.
func TestLoginLimiterAddressWindow(t *testing.T) {
	l, c := testLimiter(addressLimits)
	fail(t, l, account(1), addr)
	fail(t, l, account(2), addr)
	c.advance(15 * time.Minute)
	if fail(t, l, account(3), addr) {
		t.Fatal("failures older than the window still counted")
	}
	wantWait(t, l, account(4), addr, 0)
}

// A success takes only its own account off the address: a guesser cannot
// clear its failures with an account of its own.
func TestLoginLimiterAddressSuccess(t *testing.T) {
	l, _ := testLimiter(addressLimits)
	fail(t, l, account(1), addr)
	fail(t, l, account(2), addr)
	l.Succeeded(account(1), addr)
	l.Succeeded(dn, addr)
	if fail(t, l, account(3), addr) {
		t.Fatal("account 1 still counted after its success")
	}
	if !fail(t, l, account(4), addr) {
		t.Fatal("the success of another account cleared the address")
	}
}

// Each limit works with the other turned off.
func TestLoginLimiterLimitsIndependent(t *testing.T) {
	onlyAddress := addressLimits
	onlyAddress.MaxFailures = 0
	l, _ := testLimiter(onlyAddress)
	for range 20 {
		fail(t, l, dn, addr) // no wait between failures of one account
	}
	fail(t, l, account(1), addr)
	if !fail(t, l, account(2), addr) {
		t.Fatal("address limit did not apply with the account limit off")
	}

	onlyAccount := addressLimits
	onlyAccount.MaxAccountsPerAddress = 0
	l, _ = testLimiter(onlyAccount)
	for i := range 20 {
		fail(t, l, account(i), addr)
	}
	wantWait(t, l, account(99), addr, 0)
	if len(l.addresses) != 0 {
		t.Fatalf("%d address states with the address limit off", len(l.addresses))
	}
}

func TestLoginLimiterAddressSweep(t *testing.T) {
	l, c := testLimiter(addressLimits)
	for i := range minSweep / 2 {
		fail(t, l, dn, fmt.Sprintf("10.0.%d.%d", i/256, i%256))
	}
	c.advance(time.Hour)
	fail(t, l, dn, addr) // two more states; the first sweeps
	if len(l.state) != 1 || len(l.addresses) != 1 {
		t.Fatalf("after the sweep: %d states, %d addresses; want 1 and 1", len(l.state), len(l.addresses))
	}
}

var accountLimits = Limits{
	Backoff: time.Second, BackoffFactor: 2, MaxFailures: 10, Lockout: 15 * time.Minute,
	MaxFailuresPerAccount: 3, AccountWindow: 15 * time.Minute,
}

func address(i int) string { return fmt.Sprintf("198.51.100.%d", i) }

// MaxFailuresPerAccount failures of one account from any addresses lock the
// account out for every address; other accounts are not affected.
func TestLoginLimiterAccountLockout(t *testing.T) {
	l, c := testLimiter(accountLimits)
	fail(t, l, dn, address(1))
	fail(t, l, dn, address(2))
	if !fail(t, l, dn, address(3)) {
		t.Fatal("3 failures from 3 addresses did not lock the account out")
	}
	wantWait(t, l, dn, address(4), 15*time.Minute)
	wantWait(t, l, account(1), address(4), 0)

	c.advance(15 * time.Minute)
	wantWait(t, l, dn, address(5), 0)
}

// Failures count within AccountWindow only, and a success does not clear
// them.
func TestLoginLimiterAccountWindowAndSuccess(t *testing.T) {
	l, c := testLimiter(accountLimits)
	fail(t, l, dn, address(1))
	c.advance(10 * time.Minute)
	fail(t, l, dn, address(2))
	c.advance(5 * time.Minute) // the first failure leaves the window
	if fail(t, l, dn, address(3)) {
		t.Fatal("a failure older than the window still counted")
	}
	l.Succeeded(dn, address(9))
	if !fail(t, l, dn, address(4)) {
		t.Fatal("a success cleared the failures from other addresses")
	}
}

func TestLoginLimiterAccountOnly(t *testing.T) {
	onlyAccount := Limits{MaxFailuresPerAccount: 3, AccountWindow: 15 * time.Minute}
	l, _ := testLimiter(onlyAccount)
	fail(t, l, dn, addr) // no wait between failures from one address
	fail(t, l, dn, addr)
	if !fail(t, l, dn, addr) {
		t.Fatal("account limit did not apply alone")
	}
	if len(l.state)+len(l.addresses) != 0 {
		t.Fatalf("%d other states with only the account limit", len(l.state)+len(l.addresses))
	}
}

func TestLoginLimiterAccountSweep(t *testing.T) {
	l, c := testLimiter(Limits{MaxFailuresPerAccount: 3, AccountWindow: 15 * time.Minute})
	for i := range minSweep {
		fail(t, l, account(i), addr)
	}
	c.advance(time.Hour)
	fail(t, l, dn, addr)
	if len(l.accounts) != 1 {
		t.Fatalf("%d account states after the sweep, want 1", len(l.accounts))
	}
}

// queueLimits let up to 16 attempts of a pair wait up to a second.
var queueLimits = Limits{
	Backoff: time.Second, BackoffFactor: 2, MaxFailures: 10, Lockout: 15 * time.Minute,
	MaxWaiting: 16, MaxWait: time.Second,
}

// bind stands for an LDAP bind: a network call of a few milliseconds.
const bind = 2 * time.Millisecond

// With the queue, the parallel logins of one client with the right
// password all go through, one after the other, where the reservation
// refused all but one.
func TestLoginLimiterQueueParallelLogins(t *testing.T) {
	l := New(queueLimits)
	var refused atomic.Int64
	for range 100 {
		simultaneously(8, func() {
			if ok, _ := l.Attempt(dn, addr); !ok {
				refused.Add(1)
				return
			}
			time.Sleep(bind)
			l.Succeeded(dn, addr)
		})
	}
	if n := refused.Load(); n != 0 {
		t.Fatalf("%d of 800 parallel right-password logins refused", n)
	}
}

// A parallel burst of wrong passwords still reaches the check once: the
// waiting attempts meet the wait that follows the first failure.
func TestLoginLimiterQueueBurst(t *testing.T) {
	l := New(queueLimits)
	var reached atomic.Int64
	simultaneously(8, func() {
		if ok, _ := l.Attempt(dn, addr); ok {
			reached.Add(1)
			time.Sleep(bind)
			l.Failed(dn, addr)
		}
	})
	if n := reached.Load(); n != 1 {
		t.Fatalf("a parallel burst of 8 wrong passwords reached the check %d times, want 1", n)
	}
}

// At most MaxWaiting attempts wait, for at most MaxWait; the others are
// refused at once, as without the queue.
func TestLoginLimiterQueueBounds(t *testing.T) {
	limits := queueLimits
	limits.MaxWaiting, limits.MaxWait = 2, time.Second
	l := New(limits)
	if ok, _ := l.Attempt(dn, addr); !ok { // in flight, never reported here
		t.Fatal("first attempt refused")
	}
	var atOnce, afterWait atomic.Int64
	simultaneously(5, func() {
		start := time.Now()
		if ok, _ := l.Attempt(dn, addr); ok {
			t.Error("an attempt went ahead while another was in flight")
			return
		}
		if time.Since(start) < limits.MaxWait/2 {
			atOnce.Add(1)
		} else {
			afterWait.Add(1)
		}
	})
	if atOnce.Load() != 3 || afterWait.Load() != 2 {
		t.Fatalf("refused at once %d, after waiting %d; want 3 and 2", atOnce.Load(), afterWait.Load())
	}
}

// An attempt that ends without a verdict counts nothing, and lets the
// waiting attempt go ahead.
func TestLoginLimiterAbandon(t *testing.T) {
	l, c := testLimiter(queueLimits)
	if fail(t, l, dn, addr) { // one failure before: Abandon must keep it
		t.Fatal("one failure started a lockout")
	}
	c.advance(queueLimits.Backoff)
	if ok, _ := l.Attempt(dn, addr); !ok {
		t.Fatal("attempt refused")
	}
	result := make(chan bool)
	go func() {
		ok, _ := l.Attempt(dn, addr)
		result <- ok
	}()
	waitForWaiting(t, l, dn, addr, 1)
	l.Abandon(dn, addr)
	if !<-result {
		t.Fatal("the waiting attempt was refused after Abandon")
	}
	l.mu.Lock()
	failures, waiting := l.state[l.key(dn, addr)].failures, len(l.waiting)
	l.mu.Unlock()
	if failures != 1 {
		t.Fatalf("%d failures after Abandon, want the 1 before it", failures)
	}
	if waiting != 0 {
		t.Fatalf("%d pairs still counted as waiting", waiting)
	}
	l.Succeeded(dn, addr)
	if n := len(l.state); n != 0 {
		t.Fatalf("%d states left after the success", n)
	}
}

// waitForWaiting waits until n attempts of the pair wait in Attempt.
func waitForWaiting(t *testing.T, l *Limiter, account, addr string, n int) {
	t.Helper()
	k := l.key(account, addr)
	for deadline := time.Now().Add(5 * time.Second); ; {
		l.mu.Lock()
		got := l.waiting[k]
		l.mu.Unlock()
		if got == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d attempts waiting, want %d", got, n)
		}
		time.Sleep(time.Millisecond)
	}
}

// An attempt woken by a success keeps its place in the queue, although the
// success deleted the state it waited on: a new attempt cannot take it.
func TestLoginLimiterQueueWokenKeepsPlace(t *testing.T) {
	limits := queueLimits
	limits.MaxWaiting, limits.MaxWait = 1, 5*time.Second
	l := New(limits)
	if ok, _ := l.Attempt(dn, addr); !ok {
		t.Fatal("first attempt refused")
	}
	result := make(chan bool)
	go func() {
		ok, _ := l.Attempt(dn, addr)
		result <- ok
	}()
	waitForWaiting(t, l, dn, addr, 1)

	// The first attempt succeeds, and another one is in flight before the
	// woken attempt gets the lock again.
	k := l.key(dn, addr)
	l.mu.Lock()
	l.succeededLocked(k)
	if ok, _, _ := l.attemptLocked(k, l.now(), true); !ok {
		l.mu.Unlock()
		t.Fatal("attempt after the success refused")
	}
	l.mu.Unlock()

	start := time.Now()
	if ok, wait := l.Attempt(dn, addr); ok || wait == 0 || time.Since(start) > limits.MaxWait/2 {
		t.Fatal("a new attempt took the place of the woken one")
	}
	l.Succeeded(dn, addr)
	if !<-result {
		t.Fatal("the woken attempt lost its place")
	}
	l.Succeeded(dn, addr)
}

// Check leaves nothing in flight, even when the password check panics.
func TestLoginLimiterCheckPanic(t *testing.T) {
	l := New(queueLimits)
	func() {
		defer func() { _ = recover() }()
		l.Check(dn, addr, func() bool { panic("check") })
	}()
	if ok, _ := l.Check(dn, addr, func() bool { return true }); !ok {
		t.Fatal("the right password refused after a check panicked")
	}
}

// The sweep wakes the attempts waiting for an attempt whose result was
// never reported, as the next try would.
func TestLoginLimiterSweepWakesWaiting(t *testing.T) {
	limits := queueLimits
	limits.MaxWait = time.Hour
	l, c := testLimiter(limits)
	if ok, _ := l.Attempt(dn, addr); !ok { // in flight, never reported
		t.Fatal("first attempt refused")
	}
	result := make(chan bool)
	go func() {
		ok, _ := l.Attempt(dn, addr)
		result <- ok
	}()
	waitForWaiting(t, l, dn, addr, 1)

	l.mu.Lock()
	c.advance(l.inFlightTimeout + limits.Lockout)
	l.nextSweep = 0
	l.sweepLocked(c.now())
	l.mu.Unlock()
	select {
	case ok := <-result:
		if !ok {
			t.Fatal("the waiting attempt was refused after the sweep")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the sweep left the attempt waiting")
	}
}

// An attempt whose result is never reported holds its pair only until the
// in-flight timeout.
func TestLoginLimiterInFlightTimeout(t *testing.T) {
	l, c := testLimiter(defaultLimits) // no queue: refused at once
	wantWait(t, l, dn, addr, 0)        // in flight, never reported
	if ok, _ := l.Attempt(dn, addr); ok {
		t.Fatal("an attempt went ahead while another was in flight")
	}
	c.advance(l.inFlightTimeout)
	wantWait(t, l, dn, addr, 0)
}
