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
