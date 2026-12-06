# 104 — Login limits: a shared batch stays out of the pool; a slow attempt keeps the failures before it

Date: 2026-12-06. Follow-up of notes 92 and 99, from a review of
#139–#149.

## What

- `cmd/login-limit-share.go`: `loginLimitEventsRPC` is built with
  `.AllowCallRequestPool(false)`.
- `internal/loginlimit/limiter.go`, `failedLocked`: the failure is
  counted (`countFailureLocked`) before the attempt in flight is released.
  Before, it was released first.

## Why

**The pool.** `NewSingleHandler` sets `callReuseReq` for any request type
that is a `grid.Recycler`, and `*grid.JSON[T]` is one. `Call` then does
`defer h.recycleReq(req)`, and `JSON.Recycle` puts the value into the
`JSONPool`. `loginLimitShare.send` hands the same `&batch` to one `Call`
per peer, in parallel:

- the first `Call` to return put the batch into `loginLimitBatchPool`
  while the others could still be marshalling it;
- an incoming `HandlerLoginLimitEvents` takes from that pool: it zeroes
  the value and decodes another server's events into it. That is a data
  race on the batch being sent, and it could send the wrong events to a
  peer;
- the same pointer went into the pool once per peer.

Note 92 refused this claim from an earlier review: it said that neither
`Call` nor `MarshalMsg` puts the value back. That was wrong, because it
missed `callReuseReq`. Measured on `master` (`9b5700bfd`) with the test
below: after one `Call` over a test grid, the next value taken from the
pool is the batch that was sent.

**The order.** `expired` keeps a state's failures while an attempt is in
flight (`st.inFlight && now.Before(st.busyUntil)`). `failedLocked`
released the attempt first, so the check never saw it in flight. An
attempt that ended more than `Lockout` after the state's `next` made its
own failure the first of a new row. With `Lockout` shorter than the LDAP
bind time, the pair limit could never lock out. With the defaults (15
minutes against a 30 s bind timeout), only an attempt that started in the
last seconds of the window was affected. Measured on `master` with the
test below: `Lockout` 10 s, attempts of 11 s, three failures, no lockout.

## Alternatives rejected

- **Marshalling the batch once and sending the bytes to every peer:**
  `SingleHandler.Call` takes a request value, not bytes; it would need a
  raw handler for one RPC. Not recycling is what the other `JSON`
  requests do when they are shared.
- **A copy of the batch per peer:** N-1 copies per 100 ms for no gain
  over not recycling.

## Not covered

The review also reported more lockout log lines than "one per server"
(note 99) when a burst on a cluster of more than `MaxFailures` servers
crosses the threshold within one sharing interval. Each server then
reaches the limit again from the shared failures and logs again. These
are log lines, not refused or allowed logins; not changed.

## Tests

- `TestLoginLimitCallKeepsBatch` (`cmd/login-limit-share_test.go`): over
  a test grid of two managers, 20 `Call`s of one batch. The batch is
  never handed out by the pool afterwards and stays unchanged. Fails on
  `master`.
- `TestLoginLimitShareSendConcurrent`: the real `send` over a test grid of
  three managers, to two peers, 200 times, while both peers send their own
  batches back and they are decoded from the same pool. Every batch must
  arrive as sent, and the batch being sent must not change. On `master`,
  with `-race`: two data races reported, and the batch being sent was
  replaced mid-send.
- `TestLoginLimiterSlowAttemptKeepsFailures`
  (`internal/loginlimit/limiter_test.go`): `Lockout` 10 s, `MaxFailures`
  3, each attempt lasting 11 s; the third failure locks out. Fails on
  `master`.

On media-gw (`golang:1.27.4`): the login limit tests in `cmd` and
`internal/loginlimit`, also with `-race`; vet; golangci-lint 0 issues.
