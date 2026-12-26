# 264 — A bucket that does not exist does not enter the bucket metadata cache

Date: 2026-12-26. aursu.21, review 20 H-1. The defect is upstream code
and is also in aursu.20. Follows note 261.

## What

`BucketMetadataSys.GetConfig` (`cmd/bucket-metadata-sys.go`) checks, on a
cache miss where no metadata was found (`Created` is zero), whether the
bucket exists (`GetBucketInfo`). A bucket that does not exist, or whose
existence cannot be confirmed, is answered with the default metadata as
before, but is not cached and gets no notification rules or replication
targets installed. A bucket that exists enters the cache as before, also
one without a metadata file.

## Why

Every request that names a bucket goes through `GetConfig`; for an
anonymous one the bucket policy check does it (`PolicySys.IsAllowed` →
`GetPolicyConfig`). For a bucket that does not exist, the metadata read
answers `errConfigNotFound`. The loader turns that into the default
metadata without an error, and `GetConfig` cached it under the requested
name. On a single node nothing removes such entries
(`refreshBucketsMetadataLoop` runs only on a distributed deployment). In a
distributed one, the refresh every 15 minutes does.

So any client, without credentials, could grow a node's memory without
bound by naming new buckets.

Measured by review 20 on aursu.20 and `master` `981b63cff` (home repo
`workspace/minio-fork/poc-review-20/g-anonymous-bucket-names-memory-*.log`),
on one server with one drive, curl with 64 parallel requests:

- RSS went from about 0.38 GB to 2.39 GB after 600 000 names, and to
  4.30 GB after 1 200 000;
- with a 2 GiB container limit the server was killed by the OOM killer
  after about 1.4 million requests, 3 min 45 s from its start.

The results were the same on both versions.

## Alternatives rejected

- **Check that the bucket exists before every load:** an extra
  `GetBucketInfo` for every bucket that enters the cache. The check after
  the load costs it only when no metadata was found.
- **Return `BucketNotFound` from `GetConfig`:** every caller would answer
  differently (a policy check, a replication lookup). This change keeps
  the answers and changes only what is cached.
- **A bounded cache of names known not to exist:** more code, and a size
  to choose; a name that is not cached costs a metadata read and a bucket
  lookup per request, which is what a request to a missing bucket already
  costs elsewhere in the handler.

## Limits

- Each request naming a bucket that does not exist now reads for the
  metadata and looks up the bucket every time, instead of once per name.
  Measured on the stand below: 600 000 such anonymous requests took 73 s
  instead of 44 s. Requests to buckets that exist are not affected (cache
  hit, unchanged path; read from the code, not measured).
- On a distributed deployment the lookup asks every node
  (`S3PeerSys.GetBucketInfo`) for each such request (read from the code,
  not measured). `GetBucketInfo` reads the metadata cache only
  (`BucketMetadataSys.Get`), so it does not come back to `GetConfig`.
- A bucket made between the metadata read and the lookup is cached with
  the defaults, as before.
- The legacy-config lookup of the loader (`getAllLegacyConfigs`) still
  runs for every such request, as before.

## Tests

- `cmd/bucket-metadata-missing-bucket_test.go`,
  `TestBucketMetadataMissingBucketNotCached` (both test backends):
  - 64 anonymous GETs naming buckets that do not exist answer 403, as
    before, and leave no cache entry;
  - a bucket that exists enters the cache on its first request;
  - so does a bucket that exists without a metadata file.
- On `master` (`981b63cff`) the test fails: "64 of 64 buckets that do not
  exist are in the metadata cache" (the answers were 403, as on the
  branch).
- Mutations, each caught:
  - the check removed (a failed lookup still cached);
  - the condition inverted;
  - never caching a bucket without a metadata file.
- `-race` with the bucket metadata and policy tests, including note 261's;
  `go vet`; golangci-lint 2.15.0 on `./cmd/...`: 0 issues.
- Live (home repo `workspace/minio-fork/tools/r20-aursu21/h1-anonymous-bucket-names-memory-branch*.log`),
  review 20's stand with the branch binary:
  - RSS was 0.45 GB after 1 000 names, 0.42 GB after 600 000 and after
    1 200 000, and 0.41 GB 20 s later;
  - every answer was 403, as before;
  - with the 2 GiB limit (`…-branch-2g-5m.log`), 2 500 000 new names
    twice and the same 2 500 000 again, 7.5 million requests in about
    16 minutes: RSS 0.40, 0.42 and 0.35 GB; the server was still running.
    `master` was killed by the OOM killer after about 1.4 million.
