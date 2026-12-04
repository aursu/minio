# 96 — login limiter tables are bounded

Date: 2026-12-03. Stacked on #137 (note 92).

## What

`internal/loginlimit/bound.go`: each table of a limiter (accounts at
addresses, addresses, accounts) holds at most `maxEntries` (50000) keys.

- A full table is swept first (expired entries go).
- Then the oldest entries that hold **no wait or lockout** go, a tenth of
  the table at once (`evictBatch`), so that refilling it does not cost a
  scan per attempt.
- Entries with a wait or lockout in force, and attempts in flight, are
  never evicted.
- When nothing can go, the new key is **not added to that table**: its
  attempt is allowed (fail open, as when sharing fails); the other tables
  still count it if they have room, and the failure is still shared. The
  table is logged at most once a minute per table, naming the limiter
  (`identity_ldap` / `identity_builtin`), by a logger set per limiter
  (`Limiter.SetOverflowLogger`) that runs in a goroutine of its own,
  never under the limiter's lock.
- A full table is not scanned again before the first of its held entries
  ends or `maxFullWait` (1 s), whichever comes first (`fullUntil`): a
  guesser filling it does not cost a scan per attempt, and an entry that
  stops holding early (an attempt in flight reports, a shared success
  clears a wait) makes room within a second.

Agreed with Alexander on 2026-12-03 ("the intermediate option"), after a
comparison with Keycloak, Vault, GitLab, SFTPGo and the granary fork.

## Why

The tables grew until the sweep removed expired entries; nothing bounded
them. Guesses from many addresses (IPv6 counts per /64) filled them, and
since #137 every server holds the failures of the whole cluster, so such a
spray grows memory on every server at once. granary (10000 keys, refusing
new keys) and SFTPGo (soft and hard limits, evicting the oldest) bound
theirs.

## The choice when full

- **Refuse new keys** (granary): a guesser who fills the table locks out
  every client the limiter has not seen yet — the protection becomes a
  denial of service.
- **Evict the oldest** (SFTPGo): a guesser can evict the record of its
  own failures with junk keys and start afresh.
- **Chosen:** evict only what holds nothing, keep every wait and lockout,
  and leave a new key untracked when the table is full of them. Evicting a
  failure count that holds no wait costs the guesser more than
  `maxEntries` addresses; a lockout is never lost.

## Measured (media-gw, golang:1.27.4)

Guesses from 200000 IPv6 /64 addresses, each against one known account,
then against nine (the most `login_max_accounts_per_address=10` lets one
address fail on):

| | entries (pairs / addresses) | heap | time |
|---|---|---|---|
| before, 100000 addresses × 1 account | 100000 / 100000 | 65 MiB | — |
| before, 100000 addresses × 9 accounts | 900000 / 100000 | 273 MiB | — |
| bound, 200000 × 1 | 50000 / 50000 | 38.9 MiB | 0.95 s |
| bound, 200000 × 9 (1.8 million attempts) | 50000 / 50000 | 75.3 MiB | 2.5 s |

A first version without `fullUntil` scanned the full table on every new
key under the limiter's lock; the same 200000-address run did not finish
in 10 minutes.

### The worst case of each table (2026-12-04)

The bound is on the keys; what a key holds is bounded by the limits. An
address holds at most `login_max_accounts_per_address` − 1 accounts and
an account at most `login_max_failures_per_account` − 1 failure times:
reaching the limit starts the lockout and empties the list (an address
already locked out that got 10000 more accounts never held more than 9).
With the defaults (10 and 100), tables full of entries one short of
their limit:

| table | entries | heap |
|---|---|---|
| addresses, 9 accounts each | 50000 × 9 | 56.6 MiB |
| accounts, 99 failures each | 50000 × 99 | 201.5 MiB |

The account table needs 50000 *known* accounts (an unknown one is not
counted) and 4.95 million failures within `login_account_window`: out of
reach for built-in accounts, possible against a large LDAP directory. It
grows in proportion to `login_max_failures_per_account` (about 41 bytes
per failure kept), which the documentation now says.

## Alternatives rejected

- **A configuration key for the bound:** no deployment needs to tune it;
  a constant keeps `identity_ldap`/`identity_builtin` unchanged.
- **Bounding only the address table:** the pair table grows nine times as
  fast (see the measurement).

## Tests

`internal/loginlimit/bound_test.go`: the oldest free entry is evicted;
lockouts are kept and a new key is untracked but allowed, logged once per
interval; a spray over 20000 addresses stays within the bound; shared
failures (`Apply`) are bounded too; a full table is not rescanned within
`maxFullWait`, is after it, and makes room once a lockout ends; an
attempt in flight that reports makes room within `maxFullWait`; a logger
that blocks does not hold the limiter. Mutations caught: no bound on the
pair table, lockouts evicted, log not throttled, no `fullUntil` guard
(200 extra scans), no 1 s cap, logger called under the lock. The package
passes under `-race`; lint 0 issues.

Added 2026-12-04: the address table and the account table each evict
their oldest entry that is not locked out, keep every lockout, and leave
a new key untracked when only lockouts are left
(`TestBoundAddressTable`, `TestBoundAccountTable`); a failure that finds
all three tables full sweeps once (`TestBoundSweepsOncePerCall`).

## Review (2026-12-03)

A review of the #137 + #138 series. Changed here:

- **`fullUntil` could outlive the hold** (an attempt in flight held its
  slot for the in-flight timeout, a minute, even after it reported): now
  at most `maxFullWait` (1 s) ahead. `TestBoundFullRecheckedSoon`.
- **One log time for all tables** hid a second table filling within the
  minute: per table now (`tableBound`, an array instead of a map).
- **The logger ran under the limiter's lock** (`logger.LogIf` may write
  to the network): it runs in a goroutine now.
  `TestBoundLoggerOutsideLock`.
- **A package-wide logger** could not say which limiter overflowed: a
  method per limiter, wired to `identity_builtin` at startup and to
  `identity_ldap` where IAM loads it.
- The comment said an untracked key is "counted nowhere": the other
  tables still count it. `candidates` is preallocated.

Not changed: a second forced sweep when two tables are full in one call
(it runs only while a batch is evicted; then 5000 inserts pass without
one — 1.8 million attempts took 2.5 s), and the test-only `fullScans`
field. The #137 points of that review are in note 92.

## Review (2026-12-04)

A third review of the series. Each point was checked against the code
and, where it was about cost or memory, measured.

**Changed:**

- **A sweep per full table in one call** (left as it was on 2026-12-03):
  a failure that found all three tables full of lockouts swept all three
  tables three times, then scanned each for entries to evict. A sweep is
  skipped now when one already ran at the same `now` (`sweptAt`), which
  within one call has left nothing to drop.
- **`candidates` sized to the table** (added on 2026-12-03): a table
  full of lockouts has no candidates, and the 2.8 MB were allocated for
  nothing at every scan. It grows by `append` now.

  Measured, 50000 lockouts in each of the three tables, one new key
  after `maxFullWait` (the work done under the lock, at most once a
  second):

  | | median |
  |---|---|
  | before | 17 ms |
  | one sweep per call | 9.7 ms |
  | and no preallocation | 7.5 ms |

  The runs of the table above: 200000 × 1 took 0.83 s before and 0.59 s
  after, 200000 × 9 2.38 s and 1.72 s. With 10 ms between addresses, so
  that waits end and batches are evicted (380 scans in 1.8 million
  attempts): 14.5 s before, 14.7–15.0 s after — the price of growing
  `candidates` when most of a table can go.

**Not changed:**

- **"The lists inside an address or an account grow without bound, also
  during a lockout":** they are emptied each time they reach their limit
  (see the worst case above). Not adding to them during a lockout would
  change nothing.
- **Empty address entries after a success** stay until the next sweep,
  which drops them, and are the first to be evicted.
- The points on sharing (the order of events, the queue, IPv6) are in
  note 92.
