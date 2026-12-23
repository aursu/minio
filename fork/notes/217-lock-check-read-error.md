# 217 — A read error in the lock check refuses the write

Date: 2026-12-23. aursu.20 S16b (Fable F12).

## What

`checkPutObjectLockAllowed` (`cmd/bucket-object-lock.go`) reads the version
a write replaces in place, for a replica and for any other write.
`lockReadErr` decides by the error of that read:

- no error: the lock of the version applies, as before;
- `ObjectNotFound`, `VersionNotFound`, or `MethodNotAllowed` for a delete
  marker: no version holds a lock; the write goes on, as before;
- any other error: the write is refused with the error's code
  (`toAPIErrorCode`), for example `SlowDownRead` when read quorum is lost.

## Why

Both reads went on with the write on any error: a version under
COMPLIANCE, GOVERNANCE or legal hold was replaced when it could not be read
at that moment, for example with read quorum lost on a set that still had
write quorum. `enforceRetentionBypassForDelete` and `checkDirObjectLock`
already refused on such an error. Read in phase 0 (home repo
`workspace/minio-fork/tools/aursu20-phase0/s16/README.md`); such an error
cannot be caused from outside on demand.

## Alternatives rejected

- **Answer `ObjectLocked` for any read error:** it says the version is
  locked when that is unknown; the read's own code says what failed and
  that a retry may succeed.
- **Retry the read:** the handler's caller retries; the check stays one
  read.

## Limits

- A write that replaces a version fails while that version cannot be read,
  in a bucket with Object Lock. Writes that add a version read nothing and
  are not affected.

## Tests

- `cmd/object-lock-read-error_test.go`, `TestPutObjectLockReadError`, with
  a read function that returns the error, for a plain write and a replica:
  read quorum lost, a disk error, a cancelled context and `MethodNotAllowed`
  for a version that is not a delete marker are refused; no object, no
  version, a delete marker and a read without error are not.
- On `master` (`bb76a5cd1`) the four refused cases pass for both kinds of
  write (16 failures).
- Mutations, each caught: every error taken for no version; a delete
  marker refused; the check removed for a replica; removed for a plain
  write.
- Not run live: a read error with write quorum kept cannot be produced on
  demand from outside.
