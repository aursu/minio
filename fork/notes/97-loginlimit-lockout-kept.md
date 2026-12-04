# 97 — a failure never shortens a lockout in force

Date: 2026-12-04. A fix of #137 (note 92), found while checking the
final review of #138 (note 96).

## What

`internal/loginlimit/limiter.go`, `countFailureLocked`: a failure that
does not start a lockout sets the pair's next allowed time only if that
is later than the one in force. Before, it always set it to now plus the
wait after the pair's failure count.

## Why

A lockout resets the pair's failure count to 0. A failure that arrives
during the lockout makes the count 1, and the wait after one failure
(1 s by default) replaced the lockout. Locally this cannot happen: an
attempt during a lockout is refused. Since #137 two ways reach it:

- **A shared failure** (`Apply`): two servers that lock a pair out within
  the same 100 ms each receive the other's failure during their own
  lockout, and both end up with a 1 s wait.
- **A late failure**: an attempt that was in flight when shared failures
  locked its pair out reports its failure afterwards.

**Measured** (media-gw, golang:1.27.4, while checking the review): with
`login_max_failures=3`, three failures give a wait of 1 h, one more
shared failure made it 1 s. A guesser with the default limits who keeps
two or more tries in flight got on one pair, in the first hour: 30 tries
on one server, 90 on three servers that share, as many as on three that
do not; 42 with this fix.

The address and account lockouts are not affected: a failure there only
adds to a list, and a new lockout starts later than the one in force.

## Alternatives rejected

- **Not counting a failure during a lockout:** the count would then
  start from 0 after the lockout although the guesser kept failing; and
  the late failure of an attempt in flight is a real failure.
- **Keeping the failure count through a lockout** (no reset): changes
  what the lockout means (the next failure after it would lock out at
  once), a wider change than the defect.

## Tests

`internal/loginlimit/cluster_test.go`: `queuedCluster` queues the events
each server publishes and delivers them later, as the batches do; the
existing `cluster` delivers inside the publisher, with the sender's lock
held, so it could not show this and would deadlock with two servers
acting at once (now said in its comment). `TestClusterLockoutKept`: two
servers lock a pair out within one interval, and both keep the hour
after the exchange. `TestLateFailureKeepsLockout`: an attempt in flight
fails after shared failures locked its pair out, and both servers keep
the lockout. Both fail without the fix (wait 1 s).
