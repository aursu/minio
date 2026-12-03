# 83 — LDAP logins: parallel logins wait instead of being refused

Date: 2026-12-02.

For aursu.8, after #124 (note 82), whose second review found it:
parallel logins of one LDAP account from one address were refused while
another of them was being checked. Planned for aursu.9 at first, moved
into aursu.8 (Alexander, 2026-12-02) so that the release ships the login
limits without this issue.

## Why

Note 30 made `Attempt` reserve the wait that would follow a failure at
once, so that a parallel burst of guesses could not all reach the LDAP
server before the first failure counted. Until `Succeeded`, it refused the
parallel logins of an honest client just the same, with the answer to a
wrong password. A bind takes milliseconds, and SFTP clients (rclone, lftp,
sshfs) open several connections at once; so do services that call STS in
parallel.

Measured:

- `loginlimit`, 8 simultaneous logins with a 2 ms bind: 700 of 800
  refused.
- `TestLDAPParallelLogins` (STS, OpenLDAP, 8 at once): 4 to 6 of 8
  refused on #124.
- Live, SFTP, 10 rounds of 8 parallel logins of an LDAP user from one
  address: **47 of 80 refused on `aursu.7`**, 0 of 80 on this branch.

Built-in accounts were fixed in #124 with `Limiter.Check`, which runs the
comparison under the limiter's lock. A bind is a network call (up to
30 s, the LDAP request timeout in minio/pkg) and cannot run under it.

## Design (agreed with Alexander, 2026-12-02)

**A queue per account and address**, recommended over a budget of
attempts in flight:

- While an attempt of an account from an address is in flight, another
  one of the same pair **waits for its result** and tries again: after a
  success it goes ahead; after a failure it meets the wait that follows.
  The limits of note 30 stay exact: a parallel burst of guesses still
  reaches the LDAP server one at a time.
- **Bounded** (all configurable, `identity_ldap` only):
  `login_max_waiting` (16) attempts may wait, for at most
  `login_max_wait` (5s); others are refused at once, as before.
  `login_max_waiting=0` is the old behaviour.
- **An attempt must report its result.** `Failed` and `Succeeded` did;
  a bind error other than invalid credentials (a lost connection, a
  server error) reported nothing. It now calls `Abandon`: nothing counts,
  and the waiting attempts go ahead. An attempt that never reports frees
  its pair after one minute, longer than an LDAP request may take.
- Built-in accounts keep `Check` and no queue.

The budget alternative (let up to the remaining failures be in flight at
once) is simpler, but lets a burst of `login_max_failures` guesses through
at once instead of spreading them over the growing waits: about 1.6 times
the guesses a day with the defaults.

## What

1. **`internal/loginlimit/limiter.go`:**
   - `Limits.MaxWaiting`, `Limits.MaxWait`.
   - `loginState`: `inFlight`, `done` (closed when the result is
     reported), `busyUntil`, `waiting`.
   - `Attempt` waits (real time) for the attempt in flight, within the
     bounds, and tries again. A refusal while busy returns the wait that
     would follow a failure, as the reservation did, so without a queue
     the behaviour and the earlier tests are unchanged. `next` is no
     longer reserved: being in flight takes its place.
   - `Abandon`; `Failed` and `Succeeded` end the attempt in flight;
     `expired` keeps an attempt in flight from the sweep.
2. **`identity_ldap`:** keys `login_max_waiting` and `login_max_wait`
   (config, help, parsing); `bind()` calls `Abandon` on a bind error other
   than invalid credentials. Before, the reservation stayed after such an
   error, a 1 s throttle on repeated server errors; that was a side effect,
   not a limit, and is gone.
3. **Docs:** `docs/sts/ldap.md`, the two keys and "Parallel logins".
4. **Tests:** see below; `ldapLoginBody` is `ldapLoginFrom` for goroutines.

## Client-visible change (for the release notes)

- **LDAP: parallel logins of one account from one address no longer fail.**
  They wait for the login in progress, up to `login_max_waiting` (16) for
  at most `login_max_wait` (5s). aursu.7 refused them.
- New `identity_ldap` keys `login_max_waiting`, `login_max_wait`;
  `login_max_waiting=0` restores the old refusal.

## Tests (media-gw, golang:1.27.4)

- **Unit (`loginlimit`):** `TestLoginLimiterQueueParallelLogins` (0 of
  800 refused; 700 without the queue), `QueueBurst` (a burst of 8 wrong
  passwords reaches the check once), `QueueBounds` (with 2 places and
  200 ms: 3 refused at once, 2 after waiting), `Abandon`,
  `InFlightTimeout`; the earlier tests unchanged. Three runs under
  `-race`. Two mutations fail their tests: no queue, and an `Abandon`
  that does not release.
- **`identity_ldap`:** `TestLookupLoginQueue` (defaults, no queue,
  invalid values).
- **Integration:** `TestLDAPParallelLogins` in
  `TestIAMWithLDAPServerSuite` (CI's LDAP job runs it): 8 parallel STS
  logins of `dillon` from one address, none refused; on #124 the same test
  fails with 4–6 of 8 refused. The LDAP suites, `TestIAMBuiltinLoginLimits`
  and `TestSFTPAuthentication` pass with OpenLDAP, plain and `-race`.
- **Lint:** golangci-lint v2.15.0, 0 issues.
- **Live:** `aursu.7` and the branch binary over the same image, OpenLDAP,
  `curl` SFTP as `dillon=ldap` from one address, 10 rounds of 8 parallel
  logins: aursu.7 47 of 80 refused, the branch 0 of 80.

## Reviews (2026-12-03)

Two independent reviews of #129. Each point was checked against the code.

**Changed:**

- **A woken attempt could lose its place.** The count of waiting attempts
  was kept on the `loginState`, and a success deletes the state: the
  attempts it woke were counted on the deleted state, the next state
  started at 0, and a new attempt could take a place before them, so a
  woken attempt that had waited could be refused at once. The count is
  now per pair (`Limiter.waiting`); an attempt takes a place once, when
  it starts to wait, and gives it up when it leaves `Attempt`.
  `TestLoginLimiterQueueWokenKeepsPlace` fails when the count is lost
  with the state.
- **`Check` put its attempt in flight**, which nothing can see, since it
  holds the lock until the result; a `verify` that panicked left the pair
  in flight for a minute, and every `Check` allocated a channel. `Check`
  no longer puts it in flight (`attemptLocked(…, hold)`).
  `TestLoginLimiterCheckPanic`.
- **The sweep deleted a lost attempt without waking its waiters**; with a
  `login_max_wait` above the in-flight timeout they waited it out. It
  releases the attempt first. `TestLoginLimiterSweepWakesWaiting`.
- **Tests:** `TestLoginLimiterAbandon` waits until the attempt is really
  waiting instead of sleeping 10 ms (it could pass without testing the
  wake-up), and checks that `Abandon` keeps the failures before it;
  `TestLoginLimiterQueueBounds` uses a 1 s wait, so that its "refused at
  once" margin is 500 ms, not 100 ms, under `-race`; a nil limiter's
  `Abandon`. `TestLDAPParallelLogins` gives dillon a policy and requires
  credentials in every answer, so that any failure, not only the refusal,
  fails it.
- **Help and docs:** `login_max_wait=0s` refuses at once, as
  `login_max_waiting=0` does.

**Not changed:**

- **A result reported after the in-flight timeout ends the next attempt**
  (both reviews: a token per attempt). Between `Attempt` and its result
  `bind()` makes one request, `conn.Bind`, and minio/pkg sets a 30 s
  timeout on every request (`SetTimeout`); the in-flight timeout is a
  minute. A token would change the API for a case the only caller cannot
  reach; the contract is stated at `inFlightTimeout`.
- **Wake one waiter, FIFO, instead of all** (thundering herd on the
  lock). With the default 16 places a success wakes at most 16 attempts,
  each takes the lock once and waits again: microseconds. Order among
  waiters is not promised; the bound is.
- **`context.Context` in `Attempt`; the LDAP connection stays open while
  waiting.** `Bind` takes no context; a client that went away holds a
  place and a connection for at most `login_max_wait` (5 s), up to
  `login_max_waiting` per account and address.
- **Logins of one pair run one after another**, N binds in a row: the
  price of exact limits, chosen over the budget (see Design).
- **`Abandon` dropped the 1 s throttle on LDAP server errors:** it was per
  account and address, so a client changing account was never throttled;
  attempts of a pair still run one at a time.
- **No test that `bind()` calls `Abandon` on a server error:** it needs an
  LDAP server that fails a bind with something other than invalid
  credentials. The other side, `Failed` on invalid credentials, is
  covered by the lockout tests.
- Cosmetic: delete an empty state on `Abandon` (the sweep does),
  `value(LoginMaxWaiting)` read twice in the error path.
