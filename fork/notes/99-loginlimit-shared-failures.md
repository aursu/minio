# 99 — shared failures: lockouts logged, old failures forgotten

Date: 2026-12-05. Two defects of #137 (note 92), found while checking the
review of #141 (note 97). Both behave the same before and after #141.

## What

- **M1, a lockout started by a shared failure is logged.**
  `internal/loginlimit/limiter.go`: `Apply` returns the description of a
  lockout it starts, as `Failed` does. `cmd/login-limit-share.go`,
  `applyLoginLimitBatch`, logs it as a warning: `identity_ldap login
  limits: <account> from <address> locked out for 1h0m0s after 3
  failures (failures shared by the other servers)`.
- **M2, a shared failure forgets old failures.** `countFailureLocked`
  treats a state that has expired (its wait ended at least
  `login_lockout` ago, no attempt in flight) as new: the failure is the
  first of a row.

## Why

**M1.** Before, `Apply` discarded the description, on the premise in its
comment that the server where the failure happened logs the lockout. No
server does when a load balancer spreads the guesses so that none reaches
the limit alone: with 3 servers and `login_max_failures=3`, one failure on
each locks the pair out on all three, and no line was written. This
contradicted "the start of each lockout is written to the server log"
(`docs/sts/ldap.md`, `docs/ftp/README.md`).

**M2.** A local attempt drops an expired state (`attemptLocked`); a
shared failure meets it without an attempt here, and the sweep that drops
expired states runs only from 1024 entries. So the failures of a pair
were never forgotten on the servers that only received them. With 2
servers and `login_max_failures=3`: two failures, ten hours later one
more on server 0; server 0 counted it as the first, server 1 as the third
and locked the pair out for an hour. This contradicted "failures are also
forgotten once Lockout has passed" (`Limits.Lockout`, the configuration
help). For honest users it is the worse of the two: a typo hours after
two earlier ones locks them out.

## Cost

A lockout is now logged on every server where it starts: a guesser spread
over N servers gives up to N lines per lockout, one per server, as a
guesser on each server alone did before #137. The lines are as frequent
as lockouts, which are bounded by the limits themselves.

## Alternatives rejected

- **Only the server whose failure was the last before the limit logs:**
  the servers apply the shared failures in different orders, so none of
  them knows it was the last; it would need coordination for a log line.
- **Sweeping before every shared failure:** a sweep walks all three
  tables; the check of one state is what a local attempt already does.

## Tests

`internal/loginlimit/cluster_test.go`:
- `TestApplyDescribesLockout`: 3 servers, one failure on each, the
  exchange gives three lockouts described by `Apply`, one per server.
- `TestApplyForgetsExpiredFailures`: two failures, ten hours, one more;
  both servers count 1 and the wait is 1 s. Before the fix server 1 locked
  out.

From the review of #141, pinning what was only described:
- `TestTimedOutAttemptKeepsLockout`: an attempt past `inFlightTimeout`
  lets the next one through; when the first locks out, the second's
  failure keeps the lockout (1 s before #141).
- `TestFailuresDuringLockoutCarried`: failures shared during a lockout
  are counted after it (note 97).
- `TestLockoutRestartedDuringLockout`: shared failures that reach the
  limit during a lockout start it again from now, and `Apply` describes
  it.

`queuedCluster`'s deliver returns the lockouts `Apply` described; its
comment says the queues have no lock. `TestLateFailureKeepsLockout`
checks the exact time left (59m59s).

On media-gw (golang:1.27.4): `go test ./internal/loginlimit/...`, the
login limit tests in `cmd`, vet, `make lint`.
