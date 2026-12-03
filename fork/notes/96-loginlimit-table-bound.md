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
- When nothing can go, the new key is **not tracked**: its attempt is
  allowed and counted nowhere, as when sharing fails (fail open), and the
  table is logged, at most once a minute per limiter
  (`SetOverflowLogger`, wired at startup to the server log,
  `initLoginLimitLogging`).
- Until the first of the held entries ends (`fullUntil`), a full table is
  not scanned again: a new key is refused tracking at once.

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

## Alternatives rejected

- **A configuration key for the bound:** no deployment needs to tune it;
  a constant keeps `identity_ldap`/`identity_builtin` unchanged.
- **Bounding only the address table:** the pair table grows nine times as
  fast (see the measurement).

## Tests

`internal/loginlimit/bound_test.go`: the oldest free entry is evicted;
lockouts are kept and a new key is untracked but allowed, logged once per
interval; a spray over 20000 addresses stays within the bound; shared
failures (`Apply`) are bounded too; a full table is not rescanned before
its first lockout ends, and is after. Mutations caught: no bound on the
pair table, lockouts evicted, log not throttled, no `fullUntil` guard
(200 extra scans). The package passes under `-race`; lint 0 issues.
