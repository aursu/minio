# 234 — A bucket sub-resource request never creates or deletes the bucket

Date: 2026-12-24. aursu.20 S33 (pre-tag watch of the forks: pgsty/silo
#438–#440, `0a3dd90a7`, `99640e754`; Alexander: "Исправляй").

## What

`cmd/api-router.go`:

- **`bucketSubresources`** lists the query keys that name a sub-resource of
  a bucket: those of S3 (`acl`, `analytics`, `cors`, `inventory`,
  `lifecycle`, `metrics`, `object-lock`, `publicAccessBlock`, `versioning`
  and the others) and those of MinIO's own bucket APIs (`events`,
  `replication-check`, `replication-metrics`, `replication-reset`,
  `replication-reset-status`).
- **`namesBucketSubresource`** reports whether a request's query names one
  of them, whatever its value. A query that does not parse counts as naming
  one.
- **The generic `PutBucket` and `DeleteBucket` routes** match only a request
  that names none (`plainBucketRequest`).
- **After the rejected bucket APIs**, a PUT or DELETE that names a
  sub-resource and that no route above served gets 501 `NotImplemented`
  (`collectAPIStats("bucket-subresource", …)`).

The routes of the sub-resources the server serves are unchanged, and so is
their order: `PUT ?acl` and `?cors` keep their dummy handlers, `HEAD ?acl`
stays HeadBucket. Unknown parameters that are not sub-resources still reach
CreateBucket and DeleteBucket, as before.

## Why

The generic routes had no query condition and came before the rejected
bucket APIs. Every PUT or DELETE of a bucket that no route above them
matched reached CreateBucket or DeleteBucket:

- the sub-resources S3 has and MinIO does not (`publicAccessBlock`,
  `ownershipControls`, `metrics`, `analytics`, `inventory`, `logging`,
  `accelerate`, `requestPayment`, `intelligent-tiering`), whose rejected
  routes therefore never ran for PUT and DELETE;
- the sub-resources MinIO serves without a DELETE (`versioning`,
  `object-lock`, `notification`, `location`, `policyStatus`) or `acl`;
- any value a sub-resource route does not match: `Queries("lifecycle", "")`
  is the pattern `.*`, which fails on a decoded newline.

Measured on the published aursu.19 (home repo
`workspace/minio-fork/tools/aursu20-phase0/t3/route.sh`, `route-aursu19.log`,
2026-12-23), root credentials, empty buckets:

- `aws s3api delete-public-access-block` and
  `delete-bucket-ownership-controls` (aws-cli 2.44.5) exit 0 and the bucket
  is gone, with its policy, versioning and other configuration;
- of 24 signed DELETE requests naming a sub-resource, one per form above (also
  `?inventory=id1`, `?lifecycle=%0A`, `?versioning=x`), 23 answer 204 and
  delete the bucket; only `?cors` (its dummy handler) answers 501.
  `?unknownparam=1`, not a sub-resource, deletes it too, as on S3;
- `PUT ?metrics`, `?logging`, `?publicAccessBlock`, `?lifecycle=%0A` on a
  free name answer 200 and create the bucket.

A bucket with objects is not deleted (BucketNotEmpty), and DeleteBucket
still checks `s3:DeleteBucket`: no permission is bypassed. What is lost is
an empty bucket and its configuration, from a call the client meant for a
sub-resource, Terraform's `aws_s3_bucket_public_access_block` destroy for
one.

The code is upstream's. pgsty/silo fixed the rejected APIs (#438, #440)
by moving them before the bucket routes.

## Alternatives rejected

- **pgsty's change only: register the rejected APIs before the bucket
  routes, with values matched by `(?s).*`.** It leaves the served
  sub-resources without a DELETE (`versioning`, `object-lock`,
  `notification`) and the values the served routes do not match
  (`DELETE ?lifecycle=%0A`); the generic routes would still take them.
- **The generic routes accept only signature parameters.** It closes
  unknown parameters as well, but AWS ignores parameters it does not know,
  and a client that adds one (a cache buster, `x-id`) would fail to create
  or delete a bucket.

## Limits

- A sub-resource S3 adds later and not yet listed reaches the generic
  routes, as all did before. `TestBucketRouteQueriesAreSubresources`
  catches every key the server itself routes; S3's own new names must be
  added by hand.
- An unknown parameter that is not a sub-resource still reaches
  CreateBucket and DeleteBucket, as on S3.

## Tests

- `cmd/bucket-subresource-routes_test.go`:
  - `TestBucketSubresourceRoutes`, ErasureSD and Erasure, through the full
    router:
    - 25 signed DELETE requests naming a sub-resource (the rejected APIs, the
      served ones without a DELETE, `?inventory=id1`, `?metrics&id=m1`,
      values the routes do not match such as `?lifecycle=%0A`, and
      `?unknownparam=1&metrics`) answer 501 and keep the bucket;
    - six PUTs on a free name answer 501 and create none;
    - a DELETE with a query Go does not parse (`?metrics;x=1`) keeps the
      bucket;
    - controls: `DELETE ?lifecycle` and `?cors` keep their handlers;
      plain, presigned V4 and `?unknownparam=1` requests create and delete
      as before.
  - `TestBucketRouteQueriesAreSubresources`: walks the router; every query
    key of a bucket route is in `bucketSubresources`. Its first run found
    `metadata` (the `ListObjectsV2M` option), now listed.
- **On `master`'s `cmd/api-router.go`** (`d8919d348`): 62 wrong answers,
  50 buckets deleted and 12 created, the 25 DELETE and 6 PUT forms on both
  instances; the controls pass.
- **Mutations**, each caught: DeleteBucket without the condition (100
  failures); PutBucket without it (24); no 501 route after the rejected
  APIs (26); `versioning` dropped from the list (14).
- **One mutation survives, equivalent in practice:** a query that does not
  parse counted as naming no sub-resource. `getRequestAuthType`
  (`cmd/auth-handler.go`) parses the same query, returns `authTypeUnknown`
  on that error, and the request is refused with 400 before any handler,
  with or without the mutation. The check stays as a second guard.
- **Live**, the branch binary mounted over `/usr/bin/minio` of the aursu.19
  image (home repo `workspace/minio-fork/tools/aursu20-phase0/t3/`,
  `route-s33-branch.log`): the three `aws s3api delete-*` calls fail and the
  buckets stay; the 24 DELETE requests naming a sub-resource answer 501 and the
  buckets stay; the PUTs answer 501 and create nothing; `?unknownparam=1`
  and plain requests delete and create as before.
- `golangci-lint` 2.15.0: 0 issues; the new tests under `-race`; the full
  `./cmd` suite passes.
