# 262 — A node counts the write quorum of a bucket delete in each pool

Date: 2026-12-26. aursu.21, review 20 B-1 (a regression of note 250).
Follows note 250.

## What

`deleteBucketLocal` (`cmd/peer-s3-server.go`), a node's part of a bucket
delete, groups the node's drives by pool (`localDrivesByPool`) and counts
the write quorum, half the drives plus one, within each pool:

- a pool that reaches the quorum has deleted the bucket;
- a pool whose drives answer by quorum that the bucket is not there never
  had it (a bucket made before the pool was added) and does not fail the
  delete;
- any other pool error is the node's answer;
- if no pool deleted the bucket, the node answers that it does not exist.

A node with one pool answers as before.

## Why

Note 250 made the read quorum of `listBucketsLocal` and
`getBucketInfoLocal` per pool, half of one pool's drives. The delete still
counted its quorum over all the node's drives. Before note 250 the two
quorums were counted over the same drives, so a delete that succeeded left
the bucket below the read quorum. After note 250 they were not.

On a node with a pool of 4 drives and a pool of 8, two drives of the small
pool that cannot write (a file system remounted read-only) leave 10 of 12
deletes, above the node's quorum of 7. The delete answered 204, and the
bucket stayed on 2 of 4 drives of the small pool, which is that pool's
read quorum. The node kept listing and finding it. At the next start the
bucket heal made it again on all 12 drives, and the objects on the small
pool could be read.

Measured on Hans's own build of `master` `981b63cff` (home repo
`workspace/minio-fork/tools/r20-aursu21/b1-deleted-bucket-returns-master.log`,
the review 20 stand `poc-review-20/b3-deleted-bucket-returns.sh`):

- a force delete answered 204 and `mc rb` of an empty bucket succeeded;
- both buckets stayed listed;
- after a restart both were on all 12 drives, and 6 of 8 objects could
  be read.

On aursu.20 (`b1-deleted-bucket-returns-aursu20.log`) both buckets were
gone for good.

A second effect of the same count, read from the code and caught by the
test: a bucket on the older pool's drives only, which note 250 lists and
finds, answered "does not exist" to a delete on that node. The 8 drives
without it outnumbered the 4 with it.

## Alternatives rejected

- **Read quorum over all the node's drives again (undo note 250):** the
  buckets made before an expansion disappear again.
- **Write quorum in every pool, the bucket required in each:** a bucket
  made before a pool was added could not be deleted until the heal made it
  on the new pool.
- **Count all drives but require the delete on more than half of each
  pool's drives that hold the bucket:** the same result, and it needs a
  stat of every drive first.

## Limits

- As before, a failed delete has already deleted the bucket on the drives
  where it went through. A failed force delete has deleted those drives'
  objects. The client gets an error, and across the cluster
  `S3PeerSys.DeleteBucket` makes the bucket again.
- Drives missing from the node's drive map (`nil`) are left out of their
  pool, on the read and on the write side alike.
- Not measured: several nodes, where only some carry drives of both pools.
  The cluster still combines the nodes' answers per pool as before.

## Tests

- `cmd/delete-bucket-pool-quorum_test.go`, `TestDeleteBucketPoolQuorum`.
  It uses an object layer with a pool of 4 drives and a pool of 8, all
  local, and two drives of the small pool that refuse `DeleteVol`
  (`errFaultyDisk`, and `errDiskAccessDenied`, an ignored error). It
  checks that:
  - the delete fails and never answers success while the bucket is still
    found;
  - a bucket on the older pool only is deleted;
  - a bucket that is nowhere is not found;
  - one refusing drive of the 8 does not fail the delete.
- On `master` (`981b63cff`) the test fails in the first three cases:
  - "answered success, but the bucket is still found", twice;
  - "deleteBucketLocal(b-old): volume not found, want success".
- Mutations, each caught:
  - the pool quorum without the `+1`;
  - a pool error that does not fail the delete;
  - success when no pool deleted;
  - "not there" counted as an error.
- `-race` with the other bucket tests; `go vet`; golangci-lint 2.15.0 on
  `./cmd/...`: 0 issues.
- Live (`b1-deleted-bucket-returns-branch.log`), the same stand with the
  branch binary:
  - the force delete answered 503 `SlowDownWrite` and `mc rb` "Resource
    requested is unwritable";
  - both buckets stayed listed on all 12 drives, the same after the
    drives came back and after a restart;
  - the objects on the 8-drive pool, which the force delete had reached,
    were gone, as on a failed force delete of aursu.20.
