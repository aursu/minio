# 108 — A peer's cancellation at startup is retried

Date: 2026-12-07. Follow-up of note 95, from a cross review of #139–#152.

## What

- `configRetriableErrors` (`cmd/server-main.go`) retries an
  `IncompleteBody` with any cause. Note 95 excluded a cause whose text is
  "context canceled".
- The comments there and in `toObjectErr` (`cmd/object-api-errors.go`)
  say where such a cancellation comes from.

## Why

Note 95 excluded the cancellation because "the server is stopping". That
case never reaches the check. `toObjectErr` unwraps the error and returns
this server's own `context.Canceled` as it is, before it makes an
`IncompleteBody`, and `context.Canceled` is not retried. An
`IncompleteBody` whose cause reads "context canceled" is made only from an
error with that text that is not `context.Canceled` itself: a cancellation
that came from a peer as text, a peer that stops or restarts while this
server starts. That is the situation note 95 was written for (a write to
a peer that is still starting), and the exclusion made it fatal
(`Unable to initialize backend`), as every `IncompleteBody` was before
note 95.

Note 95's concern, that the IAM and configuration loops do not check their
context and would spin while the server stops, does not depend on this
check. When this server stops, its own calls return `context.Canceled`
(not retried), and a storage call over HTTP cancelled here already becomes
`errDiskNotFound` (`isNetworkError` in `toStorageErr`), which is retried
with or without this change.

The test case `"canceled"` of `TestConfigRetriableIncompleteBody` built the
error with `toObjectErr(context.Canceled, …)`, which returns
`context.Canceled`, not an `IncompleteBody`: it never reached the exclusion
and passed without it.

## Alternatives rejected

- **Check `ctx.Err()` in each retry loop** (the review's patch for
  `newErasureServerPools`): the right way to stop the IAM and configuration
  loops on shutdown, but a separate change of upstream loops; this one only
  removes a condition that matched the wrong case.
- **Keep the exclusion and test it properly**: it would keep a peer's
  restart fatal for the starting server.

## Not changed

- The review's other point on #139: a retried `Init` does not complete
  `pool.bin` on pools other than the first, since `meta.load` reads the
  first pool only. It was so before #139 (upstream's retries of quorum and
  EOF errors, and a restart, take the same path), and it is harmless:
  starting a decommission and each of its steps save `pool.bin` to every
  pool (`erasure-server-pool-decom.go`).

## Tests

`TestConfigRetriableIncompleteBody` (`cmd/config-retriable_test.go`): this
server's cancellation, plain and wrapped, is not retried; a peer's, as
text, is. On `master` the peer's case fails ("retriable false, want true").

On media-gw: `go vet ./cmd/`, golangci-lint v2.15.0 on `./cmd/...`.
