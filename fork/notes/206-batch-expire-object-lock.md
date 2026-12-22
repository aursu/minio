# 206 — Batch expire leaves versions under Object Lock

Date: 2026-12-22. aursu.20 S30, review 17b C1 (P1); decisions D43 (a)
(GOVERNANCE is left too), D48 (a) (a locked version is a skip, not a
failure) and D49 (a) (with `retainVersions: 0` a key with a locked
version is left whole).

## What

On a bucket with Object Lock a batch expire job deletes only what S3
DELETE would delete. On a bucket without it nothing changes.

- **The lock is read once**, when the job starts
  (`globalBucketObjectLockSys.Get`); Object Lock can be set only when a
  bucket is created. An error reading it stops the job.
- **Every version goes through `DeleteObject`** with its version id and an
  `EvalRetentionBypassFn` that refuses with `ObjectLocked` when
  `enforceRetentionForDeletion` says the version is locked: legal hold on,
  or COMPLIANCE or GOVERNANCE until a future date (the ILM check). The
  object layer runs it after reading the version under the object's write
  lock, as for S3 DELETE (`BatchJobExpire.Expire`). Bulk `DeleteObjects`
  and the "all versions" prefix delete are not used on such a bucket.
- **`retainVersions: 0`** collects the key's versions as the walk passes
  them (newest first) and, when the key ends, queues each of them for the
  per-version delete; if one of them is locked, none (`flushKey` in
  `BatchJobExpire.Start`).
- **A skip** (a locked version refused at the delete, or a key left whole)
  is published in the batch trace with the `ObjectLocked` error ("Object
  is WORM protected …"). It counts neither as expired nor as failed and is
  not retried; the job ends `complete`. The job record is unchanged (no
  msgp field).
- A version already gone when its delete runs (a retry, a resumed job) is
  not an error, as with `DeleteObjects`.
- **A data race at the job's end is closed** (all buckets). `Start` set
  `ri.Complete` and `ri.Failed` without `ri.mu` and serialised `ri` for the
  notification right after telling the saver goroutine to quit, while
  that goroutine's last `updateAfter` still wrote `ri.LastUpdate` under
  `ri.mu`. Now the two fields are set under `ri.mu`, and `Start` waits for
  the saver goroutine to exit (`saverDoneCh`) before it serialises `ri`.
  The last save still runs after `Complete` is set, so the stored record
  is as before.

## Why

No delete path of the job looked at a lock: versions went through bulk
`DeleteObjects`, which neither the pool nor the erasure layer checks, and
"all versions" through `DeleteObject` with `DeletePrefix`, which removes
the key with whatever versions it has at that moment. Measured on the
published aursu.19 (home repo, `workspace/minio-fork/tools/aursu20-phase0/s30/`,
phase 0 of S30): 9 of 9 locked versions deleted, with `retainVersions: 1`
and `0`, COMPLIANCE and GOVERNANCE +30 d, legal hold, on the latest
version and under a delete marker; the jobs reported success. The root
user's S3 DELETE of the same version is refused. Anyone allowed
`admin:StartBatchJob` could destroy COMPLIANCE data for good.

The prefix delete has a second problem on such a bucket: it also removes
a version written after the walk, which a default retention locks.
Per-version deletes touch only the versions the walk saw.

The code is upstream's.

The race is upstream's too (the saver goroutine came with the job type in
2023). No test ran `Start` before this one; under `go test -race` the new
test fails on it, and CI runs the race suite. Its effect in production is
small: a torn `lastUpdate` in the notification body. It is fixed here,
not hidden from the race run (Alexander, 2026-12-22).

## Alternatives rejected

- **Filter the locked versions during the walk only.** A lock set between
  the walk and the delete (a legal hold placed while the job runs) would
  not hold; the check under the write lock costs one metadata read the
  delete does anyway.
- **Keep the prefix delete for "all versions" and check the latest
  version first** (as ILM's re-check, note 156): sees one version, not the
  noncurrent ones, and takes versions written after the walk.
- **Do nothing on a lock bucket for `retainVersions: 0`**, as ILM does for
  its "all versions" actions: keys without any lock would never be
  expired; the walk already knows every version, so the job can decide
  per key.
- **D49 (b), delete the unlocked noncurrent versions of a key and keep the
  latest; D49 (c), delete every unlocked version:** (c) makes an older
  locked version the latest, so a deleted object comes back or old content
  replaces new; Alexander chose to leave the key whole.
- **D48 (b), count a skip as a failure:** the job would retry locked
  versions three times and end failed although it did what it may.
- **A lock check inside bulk `DeleteObjects`:** a change of the object
  layer's bulk path for one caller; per-version deletes reuse the S3
  DELETE path as it is.
- **For the race, a save of the final state in `Start` itself**, as
  key rotation does with no saver goroutine: two writers of the same
  record at the end. **Running the new test outside the race run:** hides
  a real race. **A separate PR first:** S30 would wait for it, and the race
  shows only through S30's test.

## Limits

- On a lock bucket the job deletes one version per call instead of up to
  1,000 per bulk call: slower on large buckets; the same per-version path
  ILM uses for noncurrent versions.
- `retainVersions: 0`: if a lock is set on an older version after the walk
  passed the key, that version stays and the others go; it may become the
  latest. The locked data is kept, which is what the lock promises.
- The skip shows only in the batch expire trace (`mc admin trace`), not
  in the job status: D48 keeps the status record as it is.
- Buckets without Object Lock take the old paths unchanged, including the
  prefix delete and its cross-pool lock (note 170).

## Tests

- `cmd/batch-expire-lock_test.go`, `TestBatchExpireObjectLock`: a real
  erasure layer (16 drives), the job's `Start` with `retainVersions: 1`
  and `0` over nine keys (COMPLIANCE, GOVERNANCE, legal hold on v1; the
  same passed or released; none; a hold on the latest; COMPLIANCE under a
  delete marker), then the versions left and the job record (complete,
  nothing failed); a bucket without lock as the control.
- `cmd/batch-expire-lock-delete_test.go`, `TestBatchExpireLockCheckedAtDelete`:
  `Expire` on a version locked after the walk is refused with
  `ObjectLocked` and kept; a free version is deleted; deleting it again is
  not an error.
- **On `master` (`3f21ecec9`)** `TestBatchExpireObjectLock` fails on the
  nine locked cases, as the live stand on aursu.19.
- **Mutations**, each caught: no check at the delete; a locked key not
  skipped; the lock not read; a skip counted as a failure.
- **Race:** both tests pass under `go test -race` (three runs); with the
  branch's code minus the race fix, `TestBatchExpireObjectLock` fails with
  two `DATA RACE` reports (`batch-expire.go` serialising `ri` against
  `updateAfter` in `batch-handlers.go`).
- **Live**, the branch binary mounted over `/usr/bin/minio` of the aursu.19
  image (home repo, `workspace/minio-fork/tools/aursu20-phase0/s30/`,
  `s30-branch.log`): 0 of 18 checks wrong. `retainVersions: 1`: four locked
  versions kept, five free ones deleted; `retainVersions: 0`: five keys
  with a locked version left whole, four free keys (eight versions)
  deleted. Both jobs `complete`, not failed; the trace has nine "WORM
  protected" entries (four per version, five per key); the bucket without
  lock is emptied. The same stand on aursu.19 deletes 9 of 9 locked
  versions with no skip in the trace.
