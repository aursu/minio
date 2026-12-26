# 267 — A full drive raises the parity of a new object as an offline one does

Date: 2026-12-26. aursu.21, review 20 M-1 (new with note 249).
Follows note 249.

## What

`putObject` (`cmd/erasure-object.go`) and `newMultipartUpload`
(`cmd/erasure-multipart.go`), with the availability-optimized storage
class (the default), raise an object's parity by one for every drive that
answers but has no room for its share. They already did this for every
offline drive. The cap stays at half the set.

The rule "no room" moves out of `hasSpaceFor` into `driveWithoutRoom`
(`cmd/object-api-utils.go`), so the pool's space check and the parity
count use the same rule. `drivesWithoutRoom` applies it to a set:

- free inodes below `diskMinInodes`, or free bytes not above the drive's
  share (twice the size over the drives that answer, as `hasSpaceFor`
  counts it);
- for a multipart upload, whose size is not known, only drives without
  any free bytes or inodes count.

## Why

Note 249 lets a set write while the drives with room reach its write
quorum. A full drive is then left out of the write like an offline one,
but an offline drive raises the object's parity and a full one did not.
With as many full drives as the set's parity, a new object was written on
exactly its data drives, with no redundancy, until the drives had room.
Heal could not add the missing parts to full drives.

Measured by review 20 on `master` `981b63cff` (home repo
`workspace/minio-fork/poc-review-20/b2-full-drives-no-redundancy-head.log`):
6 drives with EC:2, two of them filled. A 1 MiB PUT succeeded on 4
drives. After its part on one more drive was removed, the GET answered
"Object does not exist". aursu.20 refused that PUT with 507.

## Alternatives rejected

- **Refuse the write again when a drive is full** (aursu.20): note 249
  exists because one full drive stopped every write to its set.
- **Refuse it only when the full drives would leave no redundancy:** the
  set can write the object with a higher parity, as it does when drives
  are offline.
- **Note it in the release text only:** the release would store objects
  without redundancy without saying so in any response.

## Limits

- Each PUT and each new multipart upload asks its set's drives for
  `DiskInfo`. The answer is cached for a second per drive, locally and
  over the network. The pool's space check already asks the same drives
  on every PUT. This was read from the code; the throughput cost was not
  measured.
- A multipart upload counts only drives with no free bytes or inodes; a
  drive with some room that its parts later fill is not counted.
- A storage class with `optimize=capacity` raises no parity, for offline
  drives as for full ones (unchanged).

## Tests

- `cmd/full-drive-parity_test.go`, `TestFullDriveRaisesParity`: 16
  drives with EC:4 (write quorum 12), and note 249's `fullDisk` wrapper
  by bytes and by inodes. With 4 full drives, a 1 MiB PUT and a one-part
  multipart upload are stored with parity 8; with none, with parity 4.
- On `master` (`981b63cff`) the test fails: parity 4 with 4 full drives,
  for the PUT and for the multipart upload, by bytes and by inodes.
- Mutations, each caught:
  - the PUT without the raise;
  - the multipart upload without the raise;
  - the inode rule dropped from `driveWithoutRoom` (this also fails
    `TestFullDriveWriteQuorum`).
- `-race` with `TestFullDriveWriteQuorum`; `go vet`; golangci-lint
  2.15.0 on `./cmd/...`: 0 issues.
- Live (home repo `workspace/minio-fork/tools/r20-aursu21/m1-full-drives-branch.log`),
  review 20's stand with the branch binary: the 1 MiB PUT with two full
  drives is again on 4 drives. After its part on one more drive was
  removed, the GET returns all 1 048 576 bytes (on `master`: "Object does
  not exist").
