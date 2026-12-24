# 240 — A key rotation job parses its KMS context once

Date: 2026-12-24. aursu.20 S34, review 19 N1 (Fable 5.2, before the tag);
decision D61. Follows note 230.

## What

`BatchJobKeyRotateV1.Start` (`cmd/batch-rotate.go`) calls
`r.Encryption.Validate()` once for an SSE-KMS job, before its workers
start. It fills the job's `kmsContext`. `KeyRotate`, which every worker
calls for every object, no longer calls `Validate`; it only reads
`kmsContext`. A job whose `Validate` fails in `Start` returns that error,
which the job pool logs.

## Why

Note 230 gave `Validate` a pointer receiver so that the parsed context is
kept. `Validate` writes it: it makes a new map, assigns it to the job and
copies the context into it. `KeyRotate` called it per object, and the job
runs several workers on the same job, so one worker wrote the map while
another read it in `rotateKey`. Go ends a process on a concurrent map
write and iteration (`fatal error`), which `recover` does not catch.

Review 19 (home repo `workspace/minio-fork/poc-review-19/keyrotate-context-race/`):
`go test -race` on the job's own `Start` (200 objects, 8 workers) reported
the race between `Validate` and `KeyRotate`. The same statements in a
loop of 8 goroutines without `-race` ended with `fatal error: concurrent
map iteration and map write`. A job of 40,000 rotations did not crash; the
window is narrow. aursu.19 had no race: its value receiver dropped the
context (the bug note 230 fixed).

`kmsContext` is not stored with the job (`msg:"-"`), so a job resumed
after a restart must parse it again; `Start` runs for a resumed job too.

## Alternatives rejected

- **A lock around `Validate` and the read:** the context does not change
  during a job; parsing it once needs no lock.
- **A copy of the job per worker:** more change for the same effect.

## Limits

- `Validate` also makes a test key operation with the KMS. Before, that
  ran per object, so a KMS that failed made objects fail one by one and the
  job end. Now a KMS that fails when the job starts stops the job before
  any object; the job stays unfinished and is tried again on the next
  start. An object whose rotation fails later fails as before.

## Tests

- `cmd/batch-rotate-context_test.go`, `TestBatchKeyRotateSharedContext`:
  `KeyRotate` keeps the job's context map (the same map after the call);
  a job of 8 workers over 64 SSE-KMS objects seals every object with the
  job's context. Under `-race` the job reports no race.
- On `master` (`1ec29bf72`) the test fails ("KeyRotate replaced the job's
  KMS context map"), and under `-race` it reports the data race in
  `Validate`.
- Mutations, each caught: `Validate` removed from `Start` (objects sealed
  without the context); `Validate` back in `KeyRotate` (the map replaced).
- Live (home repo `workspace/minio-fork/tools/s34-review-19/keyrotate-context/`),
  the branch binary on the aursu.19 image with the built-in KMS and 8
  rotation workers: a job with a context over 200 SSE-KMS objects
  completed, all 200 answer with the job's context, and the server log has
  no fatal error.
