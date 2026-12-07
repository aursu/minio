# 95 — a server no longer exits when a peer starts while it saves pool.bin

Date: 2026-12-03.

## What

- `cmd/erasure-object.go`, `putObject`: when the rename of the written
  temporary files finds none in quorum (`errFileNotFound`), the returned
  `IncompleteBody` carries that cause.
- `cmd/object-api-errors.go`, `toObjectErr`: the `IncompleteBody` it makes
  of `io.ErrUnexpectedEOF`, `io.ErrShortWrite`, a deadline or a
  cancellation carries the error as its cause (`Err`).
- `cmd/server-main.go`, `configRetriableErrors`: an `IncompleteBody` with
  a cause other than a cancellation is retried, as `io.ErrUnexpectedEOF`
  already was. A short client body has no cause and is not retried; a
  cancellation means the server is stopping. The cause is compared by its
  text, as `toObjectErr` does: errors from peers arrive as text.
  *Correction (2026-12-07, note 108):* this server's own cancellation never
  becomes an `IncompleteBody` (`toObjectErr` returns `context.Canceled`
  first), so the exclusion only made a peer's cancellation, which arrives
  as text, fatal. Note 108 retries it.

For S3 clients nothing changes: the API error is chosen by the type
`IncompleteBody`, and its message does not show the cause.

## Why

Two CI hangs (`make verify`, "Distributed Erasure expanded setup": #103
and #133) and a `decom.sh` hang (#74) had one cause, found on 2026-12-03
with the logs #135 (note 91) prints and a targeted reproduction:

1. A server saves `pool.bin` to every pool at startup
   (`poolMeta.save`, `erasureServerPools.Init`).
2. A server of the other pool is starting at the same time; each time it
   sets up a drive it moves the drive's `.minio.sys/tmp` away
   (`bgFormatErasureCleanupTmp`, from `newXLStorage`).
3. The temporary files written there vanish; the rename finds none in
   quorum; `putObject` returns `IncompleteBody`, reading it as a client
   that closed its stream.
4. `configRetriableErrors` did not retry it, and the startup loop called
   `logger.Fatal("Unable to initialize backend")`. Nothing listened on
   the port afterwards: `mc ready` waited until the job's timeout.

Measured with a loop that starts the two pool servers of that phase on
fresh drives (`-race`, 4 CPUs) and records ready or FATAL:

| binary | runs | FATAL `pool.bin has incomplete body` |
|---|---|---|
| master `36b7cc5b1` | 300 | 4 |
| upstream `7aac2a2c5` (the fork point) | 300 | 5 |
| a first fix (cause kept by `toObjectErr` only) | 300 | 2, no retry |
| debug build tagging each `IncompleteBody` site | 600 | 0; retries: 3 × the rename site, 2 × write quorum |
| this change | 300 | **0**; 5 retries (3 incomplete body, 2 write quorum), all became ready |

So the defect is upstream's, not a regression of the fork; the 20-run and
150-run `verify-build.sh` series on media-gw showed it on the code before
#103 as well.

## Alternatives rejected

- **Retry every `IncompleteBody` at startup:** a cancellation would make
  the IAM and configuration loops, which do not check their context, spin
  while the server stops. *Correction (note 108):* such a cancellation is
  not an `IncompleteBody`; note 108 does this.
- **Stop the tmp cleanup while peers may write:** the cleanup runs each
  time a drive is set up; changing it touches every startup path, for a
  case the retry already covers.
- **Wrap the cause with `Unwrap`:** `errors.Is(err, context.Canceled)` on
  an `IncompleteBody` would then change how request handlers answer
  clients.

## Tests

- `TestConfigRetriableIncompleteBody`: unexpected EOF (also as text from a
  peer), short write, deadline, wrapped, the rename's `errFileNotFound`
  → retried; a cancellation and a causeless short body → not. Without the
  change it fails on the retriable cases.
- `TestObjectAPIPutObject*` (compares `IncompleteBody` with `==`),
  `TestAPIErrCode*` pass; lint 0 issues.
- The reproduction table above.
