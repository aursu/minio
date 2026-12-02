# 52 — Erasure geometry from a peer is checked before it is computed with

Date: 2026-11-29. Plan 04 phase 4 item 7, the part note 36 left out
("Malformed `FileInfo` from a peer").

## What

A version's erasure block size and part sizes are checked wherever they
enter a node, and a version that fails is treated as corrupt metadata:

- **One pair of rules** (`cmd/erasure-metadata.go`):
  - `validErasureBlockSize`: `0 < BlockSize <= blockSizeV1` (10 MiB);
  - no part size is negative.
- **Where:**
  - **decode** of stored metadata: `xlMetaV2Object.ToFileInfo` and
    `xlMetaV1Object.valid` return `errFileCorrupt`;
  - **write**: `xlMetaV2Version.Valid`, which `AddVersion` (the path of
    `WriteMetadata` and `RenameData`) and listings already call;
  - **compute with a caller's `FileInfo`**: `CheckParts`, `VerifyFile`;
  - **a peer's answer**: both branches of `storageRESTClient.ReadVersion`.
- **The read path survives a corrupt copy** (`mergedLatestVersionID` in
  `cmd/erasure-object.go`): when the merged metadata of all drives holds
  the corrupt drive's copy of the latest version, the version is named
  from its header and each drive's own copy is decoded, as before.

## Why

A holder of the internode token (every node, and anyone with the root
credentials, note 35) can send `WriteMetadata` with any `FileInfo`. It was
stored as is. Measured on master `bb5f0521b` (in-process, one process per
case) and on a live 4-node cluster of `aursu.4` with an exploit acting as
a taken-over node:

| Metadata | Effect |
|---|---|
| `BlockSize` 0 | integer divide by zero in `ShardFileSize`: **every GET** of the object, **every heal**, and one `CheckParts` call **end the process** |
| `BlockSize` `MaxInt64` | slice bounds out of range in `newParallelReader`: GET ends the process |
| negative part size | expected shard size 0: `checkPart` passes a truncated shard, heal reports "ok" |

The panics are on goroutines with no `recover`: the one
`GetObjectNInfo` starts for the read, the one `HealObject` starts, and the
one `xioutil.WithDeadline` starts for `CheckParts`. On the live cluster,
after one node wrote `BlockSize` 0 to 6 of 8 drives, one anonymous GET
through each node took down all four; `mc admin heal` three more times.
An anonymous client could repeat this for as long as the object existed.

Every version a release writes has `BlockSize` `blockSizeV1` (10 MiB,
since at least 2016) or `blockSizeV2` (1 MiB, since 2021, minio #11721),
from `newFileInfo` or the V1 format, and no negative part size. Delete
markers and free versions carry no geometry.

## How

- **The rules are checked on the raw stored fields**, not through
  `FileInfo.IsValid`, for three reasons a review of the first design
  found:
  - `IsValid` returns true for `fi.Deleted`, and `ToFileInfo` sets
    `Deleted` on an object version that has a purge status - a metadata
    key the same `WriteMetadata` can carry;
  - with `allParts` false, `ToFileInfo` leaves `Parts` empty;
  - `IsValid` also requires `Erasure.Index`, which `newFileInfo` does
    not set, so it would refuse legitimate writes.
- **`FileInfo.erasureGeometryValid`** is the same pair of rules for a
  `FileInfo` that is not stored metadata: a caller's, or a peer's answer.
  It also requires usable data and parity counts (`DataBlocks` 0 makes
  the expected shard size 0 too). A `FileInfo` with no erasure info and
  no parts, a delete marker, has nothing to check.
- **`ReadXL` and listings** return raw `xl.meta`, which the receiving node
  decodes, so the decode check covers them there.
- **`mergedLatestVersionID`.** `pickLatestQuorumFilesInfo` merges the
  versions of all drives (`mergeXLV2Versions`, not strict) and decodes the
  merged latest version only for its version ID. The merge treats copies
  that match on version ID, type, erasure counts and mod time as one, and
  keeps whichever sorts first; that can be a corrupt copy. Its decode
  failed, and the error was set for **every** drive, so the object became
  unreadable with 12 of 16 copies sound. Now the version ID comes from the
  merged header in that case; `ToFileInfo` can fail this way only on the
  latest non-free version (it ignores decode errors of free versions).
- **`getDataDir`** calls `Valid`, so for a corrupt version it now returns
  "". When a PUT replaces such a version, its old data directory is not
  removed at once; the abandoned-data cleanup, which does not call
  `Valid`, removes it later.

## Client-visible change (for the release notes)

None for any object a release wrote. An object whose metadata has invalid
geometry on enough drives now answers GET and heal with an error instead
of ending the process. If every copy is invalid, a plain DELETE fails as
it does for any object whose `xl.meta` is corrupt on every drive; a forced
delete (`x-minio-force-delete: true`, `mc rm --force`) removes it.

## Alternatives rejected

- **pgsty/silo `ca7baa67`** (compared after the analysis, as a checklist):
  - It checks the geometry only in `CheckParts` and `VerifyFile`, in a
    wrapper around the remotely exposed `StorageAPI`. `WriteMetadata` and
    `RenameData` still store `BlockSize` 0, and stored metadata is not
    checked on read.
  - `ShardFileSize` returns 0 for `BlockSize <= 0`. That ends the
    division panic, not the `MaxInt64` one, and 0 is the value that makes
    `checkPart` pass everything (pgsty's own comment says so).
  - Taken from it as a finding, not code: the negative part size and its
    effect on `checkPart`.
- **Check only at the RPC boundary.** The same caller can write `xl.meta`
  as raw bytes (`WriteAll`, `CreateFile`) with a valid checksum; only a
  check on decode covers that.
- **Extend `FileInfo.IsValid`.** See "How": `Deleted`, `allParts` and
  `Index` each defeat or break it.
- **Allow only the two known block sizes.** A bound is enough for the
  arithmetic, and it does not depend on the block size history being
  complete.
- **`recover` on the three goroutines** (pgsty `a36fd8ff` covers only
  `WithDeadline`; our GET and heal panics are on other goroutines). It
  turns a missed check into a failed request, and hides the next one.
  A separate decision.
- **Let a plain DELETE remove an object corrupt on every drive.** That
  changes upstream's behaviour for every corrupt object, not only this
  case; the forced delete already exists.

## Tests (media-gw, golang:1.27.4, `-tags kqueue,dev`)

New, in `cmd/xl-storage-geometry_test.go`. On master each one fails;
`TestStorageRESTGeometry` and `TestErasurePoisonedGeometry` end the test
process with the divide by zero.

- **`TestXLMetaV2AddVersionGeometry`:** `AddVersion` refuses `BlockSize`
  0, -1, `blockSizeV1`+1, `MaxInt64` and a negative part size; accepts
  `blockSizeV1`, `blockSizeV2`, an empty object, `Index` 0 and a delete
  marker.
- **`TestXLMetaV2DecodeGeometry`:** the same values written into
  `xl.meta` around `AddVersion` (as a raw write would) give
  `errFileCorrupt` from `getFileInfo`, `ToFileInfo` with and without
  `allParts`, and `getFileInfoVersions`. One case adds a purge status.
- **`TestXLMetaV1Geometry`:** the V1 format.
- **`TestStorageRESTGeometry`:** `CheckParts` and `VerifyFile` with
  `BlockSize` 0 through the storage REST client return `errFileCorrupt`;
  `WriteMetadata` refuses it; a valid `FileInfo` still goes through.
- **`TestStorageRESTReadVersionGeometry`:** a peer that answers
  `ReadVersion` with `BlockSize` 0: `errFileCorrupt` on the receiving
  node; a delete marker passes.
- **`TestErasurePoisonedGeometry`:** 16 drives, `xl.meta` rewritten raw
  - on all 16 (`BlockSize` 0, `MaxInt64`): GET and heal return an error,
    the process lives, a forced delete removes the object;
  - on 4: GET returns the object, heal rewrites the 4 with `blockSizeV2`.
- **`TestMergedLatestVersionID`:** the merged copy corrupt, for a version
  ID and for the null version; a sound copy as before.

- **Full unit suite** (uid 65534, no `/.dockerenv`, as
  `fork/test/bin/unit-tests.sh`): `go test ./...` exit 0, 49 packages ok,
  none failed. golangci-lint v2.15.0: 0 issues.
- **Live** (`fork/test/exploits/fileinfo-blocksize/`, 4 nodes x 2 drives):
  against `aursu.4` one anonymous GET through each node crashes all four,
  heal crashes, `CheckParts` crashes its target; against this branch
  every `WriteMetadata` is refused, every GET returns 200, `CheckParts`
  answers `file is corrupted`, no node restarts.

## Not in this change

- Allocations sized from peer-declared lengths in the storage RPC
  handlers (`AppendFile`, `DeleteVersions`, `ReadFile`; pgsty
  `b6f70ab0`): a separate defect class. **Fixed in note 85 (2026-12-02).**
- `recover` on unprotected goroutines (above).
- Plan 04 phase 4 said "cherry-pick the best public fix"; corrected in
  this PR (since 2026-11-24 the forks are a checklist).
