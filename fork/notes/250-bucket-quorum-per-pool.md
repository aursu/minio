# 250 — A node counts the quorum of its buckets in each pool

Date: 2026-12-24. aursu.21 S7, A227 (reevaluation 2026-12-17 P1 #6);
phase 0 measurement M10.

## What

`listBucketsLocal` and `getBucketInfoLocal` (`cmd/peer-s3-server.go`), a
node's answer to the bucket list and to a bucket lookup, group the node's
drives by pool (`localDrivesByPool`, by `Endpoint().PoolIdx`). The read
quorum, half the drives as before, is counted within each pool. A bucket
with quorum on the drives of any pool is listed and found. A pool whose
drives cannot list is left out; the node fails only when no pool lists,
or (lookup) with the error of all its drives as before. A node with one
pool answers as before.

## Why

The quorum was half of all the node's drives, of every pool. A bucket made
before a second pool was added is on the older pool's drives only. On a
node with 4 drives of the old pool and 8 of the new one, 4 is below 6, so
the bucket was neither listed nor found: every request to it answered
"does not exist". The startup heal of buckets (`BucketMetadataSys.Init`
heals every listed bucket) and `mc admin heal -r` heal listed buckets
only, so nothing ever made it on the new pool.

Measured in phase 0 (home repo
`workspace/minio-fork/tools/m21-phase0/m10-multipool-buckets.{sh,log}`,
article `startup-quorum/multi-pool-node-bucket-quorum.md`), aursu.20,
one server: after the restart with the 8-drive pool, `b-old1` and
`b-old2` were missing from the list, `mc stat` and GET failed, and
neither 60 s, a heal nor a restart brought them back.

## Alternatives rejected

- **Make the buckets on a new pool when it is added:** the node would
  first have to find them, which is what failed; the existing startup heal
  does it once the list is right.
- **Require quorum in every pool:** an old bucket would stay hidden until
  made on the new pool, which nothing does.
- **Half of the drives that hold any bucket:** depends on which buckets
  exist; per pool follows how buckets are made (on every drive of every
  pool at once).

## Limits

- A pool with one drive on a node has a quorum of zero on that node, as a
  node with one drive already had: a directory on that drive is listed.
- Only the local view changes; the cluster still combines the nodes'
  answers as before.
- Not measured: several nodes, where only some carry drives of both pools.

## Tests

- `cmd/multi-pool-node-buckets_test.go`, `TestMultiPoolNodeBuckets`: an
  object layer of a pool of 4 drives and a pool of 8, all local; `b-old`
  made on the 4 drives of the older pool only is listed and found;
  `b-stray` on one of them is neither.
- On `master` (`b9e87f050`) the test fails: "listed [], want b-old",
  "getBucketInfoLocal(b-old): … volume not found".
- Mutations, each caught: the quorum over all the node's drives again; a
  quorum of zero per pool (`b-stray` listed); the lookup without the
  per-pool count.
- Live (home repo `workspace/minio-fork/tools/s7-aursu21/a227-multipool-buckets.sh`,
  log `a227-multipool-buckets-branch.log`), the M10 stand, the buckets made
  by aursu.20 and the expansion started with the branch binary: right after
  that start `b-old1` and `b-old2` were on all 8 drives of the new pool
  (made by the startup heal, as the code reads; not traced); both are listed, `mc stat` and GET work, and a PUT into
  `b-old1` succeeds; unchanged after 60 s, a heal and a restart.
