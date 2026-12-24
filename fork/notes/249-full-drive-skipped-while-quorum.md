# 249 — A full drive is left out like an offline one while write quorum holds

Date: 2026-12-24. aursu.21 S7, A239 (reevaluation 2026-12-17 P1 #7);
phase 0 measurement M9 (aursu.16 M2 re-run).

## What

`hasSpaceFor` (`cmd/object-api-utils.go`) takes the set's write quorum.
A drive without room for its share of the object (free bytes not above
the share, or fewer than `diskMinInodes` free inodes) is left out, as an
offline drive already was; the free space it would add, and its size, are
left out of the totals too. The set is refused only when fewer drives
with room than the write quorum remain. Both callers pass the set's
default write quorum (`erasureObjects.defaultWQuorum`):
`getServerPoolsAvailableSpace` and `poolHasSpaceFor`
(`cmd/erasure-server-pool.go`).

## Why

`hasSpaceFor` returned false when any online drive was without room. One
full drive (other data on its file system, a smaller drive, inodes used
up) therefore refused every write to its set with 507 `XMinioStorageFull`,
although the set had write quorum without it, and an offline drive in its
place would not have refused anything. It did not heal by itself.

Measured in aursu.16 phase 0 (M2) and again on aursu.20 in aursu.21
phase 0 (M9; home repo `workspace/minio-fork/tools/m21-phase0/m9-full-drive-{space,inodes}.log`,
article `write-read-path/one-full-drive-refuses-writes.md`): four drives
EC:2, d4 filled with bytes or out of inodes, all four online: PUTs
refused "Storage backend has reached its minimum free drive threshold".

## Alternatives rejected

- **Count drives with room against half the set** (the rule for offline
  drives above): in sets whose write quorum is more than half plus one
  (16 drives EC:4 need 12), the check would pass and the write would then
  fail on quorum with 503 instead of 507.
- **Take the object's storage class parity:** `hasSpaceFor` runs before
  the object options reach the set; an object of another class whose
  quorum the drives with room do not meet fails at the write with the
  quorum error, as an offline drive makes it fail today.

## Limits

- The object is not on the full drive: as with an offline drive, heal
  writes it there once the drive has room (not measured here).
- With several pools, a pool whose set has a full drive still counts that
  drive's use in `MaxUsedPct`, so other pools are preferred while one is
  below the limit (unchanged).

## Tests

- `cmd/full-drive-write-quorum_test.go`, `TestFullDriveWriteQuorum`: four
  drives EC:2 (write quorum 3), a drive wrapped to report no free bytes,
  then no free inodes, and to refuse to create files: one full drive, a
  1 MiB PUT succeeds and reads back; two full drives, the PUT is refused
  with `StorageFull`.
- On `master` (`b9e87f050`) the one-drive cases fail: "Storage reached its
  minimum free drive threshold".
- Mutations, each caught: the quorum check dropped (two full drives pass
  the check, and the write fails on quorum instead of `StorageFull`); a
  drive out of inodes refusing the set again.
- Live (home repo `workspace/minio-fork/tools/s7-aursu21/a239-full-drive.sh`,
  logs `a239-full-drive-{space,inodes}-branch.log`), the M2 stand with the
  branch binary: with d4 full, by bytes or by inodes, the 1 MiB and the
  6-byte streaming PUT succeed at once and 5 s later; GET and DELETE as
  before.
