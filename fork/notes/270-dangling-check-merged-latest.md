# 270 — The dangling check of a read judges the version its errors are about

Date: 2027-01-02. aursu.22 S43; leads A162 (AIStor #3264); phase 0
measurement M6.

## What

`getObjectFileInfo` (`cmd/erasure-object.go`): when the latest version is
resolved over all drives (`pickLatestQuorumFilesInfo`), the metadata it
returns for that version is kept (`latestArr`) and given to
`deleteIfDangling` together with the errors that belong to it. Before, the
check got each drive's own latest version (`metaArr`) with those errors.
Reads of a given version ID, and reads that stop before all drives
answer, are unchanged.

## Why

`pickLatestQuorumFilesInfo` merges the drives' versions with a quorum of
half the drives and rewrites `errs` in place: a drive without the merged
latest version gets `errFileVersionNotFound`. `metaArr` still holds each
drive's own latest. `isObjectDangling` takes the first valid entry of the
metadata as the version in question and counts the not-found errors
against the parity. With drive 0 among the drives without the newer
version, that first entry is the older version every drive holds, and
`deleteIfDangling` deleted it on every drive.

A versioned self-copy by version ID whose `xl.meta` write fails on more
drives than the parity leaves exactly that state: the new version on at
least half of the drives, fewer than the read quorum. Measured in phase 0
(M6, 16 drives EC:4, 5 failing): with drives 0-4 failing, the first HEAD
of the latest answered 404 and deleted the older version on all 16, the
next GET deleted the newer one, and no `xl.meta` was left. With drives
11-15 failing only the newer version went. Upstream
`RELEASE.2025-10-15T17-29-55Z` has the same lines.

The other callers of `deleteIfDangling` with a latest-version read
(`CopyObject`'s source, `PutObjectMetadata`, `PutObjectTags` through
`readAllXL`) already get the metadata and the errors from the same
`pickLatestQuorumFilesInfo` call (read from the code). This change makes
`getObjectFileInfo` judge the way they do.

## Alternatives rejected

- **Revert the failed metadata write (A162's own fix):** the revert as
  written (`writeUniqueFileInfo`, `revert=true`) deletes the whole
  `xl.meta` on the drives that succeeded, which is why the copy passes
  `false`. A real revert would have to restore each drive's previous
  `xl.meta`, and a crash in between leaves the same state anyway; the
  reader has to judge it correctly in any case.
- **Skip the dangling check when the drives disagree about the latest
  version:** the newer version, written on fewer drives than the read
  quorum, would stay forever and every read of the latest would fail.
  Deleting it is the cleanup the check exists for: the client got an
  error for that write.
- **Pass `metaArr` but rebuild its entries for the merged version:** that
  is what `pickLatestQuorumFilesInfo` returns already.

## Limits

- The first read of the latest version after such a failed write still
  answers 404 (it deletes the unfinished version and reports not found);
  the next read returns the older version. Upstream does the same when
  the failing drives are not drive 0; a re-read after the deletion would
  be a separate change.
- **Not fixed here: versions lost to reads without the lock during a
  copy** (M7, A164). The phase 0 Go test with four `NoLock` readers
  during versioned self-copies loses versions with this change too (2
  runs: 3 and 2 versions, `master`: 2). The likely cause, read from the
  code and not measured: such a reader sees a copy that is still being
  written and calls the new version dangling while the writer holds the
  lock. That is for S43b.

## Tests

- `cmd/erasure-dangling-merged-latest_test.go`,
  `TestDanglingCheckMergedLatest`: 16 drives EC:4, a versioned self-copy
  by version ID with `WriteMetadata` failing on 5 drives, then three HEAD
  and GET rounds of the latest. Cases: drives 0-4 fail, drives 11-15 fail,
  4 drives fail (control, the copy succeeds). Asserts: the original
  version on all 16 drives, the latest is the original version after a
  failed copy, and GET returns the bytes put.
- On `master` (`ebe9c8919`) the case "first-drives" fails: the original
  version on 0 of 16 drives, every read 404. The other two pass there.
  Reverting the fix is that state.
- `go test -race ./cmd/ -run 'Dangling|Heal|GetObjectInfo|Erasure'`
  passes; `go vet` clean.
- Live (home repo `workspace/minio-fork/tools/aursu22-phase0/m6/m6-live-partial-copy.sh`):
  one node, 16 drives, the state made on disk (a self-copy, then the
  previous `xl.meta` put back on 5 drives), HEADs and a GET of the
  latest. Published aursu.21, drives d1-d5: every read 404 and no
  `xl.meta` left on any drive (`m6-live-partial-copy-a21.log`). The
  branch binary in the aursu.21 image: for d1-d5 and d12-d16 alike the
  first HEAD answers 404, the next ones 200 with the original version,
  GET returns the 1 MiB, and the original version is on all 16 drives
  (`m6-live-partial-copy-s43.log`).
