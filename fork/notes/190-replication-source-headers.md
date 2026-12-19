# 190 — Replication source headers: a replication right, and past times only

Date: 2026-12-19.

## Why

A replicating peer hands over the identity of the version it copies in six headers:
- `x-minio-source-mtime`, `x-minio-source-etag`;
- `x-minio-source-deletemarker`;
- `X-Minio-Source-Replication-{Tagging,Retention,LegalHold}-Timestamp`.

Object options store them as given (`delOpts`, `putOptsFromHeaders`, `completeMultipartOpts`, `getOpts` in `cmd/object-api-options.go`). Note 134 checks only the replication marker, so any signed writer could send these headers.

The latest version of a key is the one with the newest time. Measured on the published aursu.18 image, user with `readwrite`, versioned bucket:
- a PUT with `x-minio-source-mtime: 2099-01-01T00:00:00Z` stays the latest version. Root writes the key later, and GET still returns the attacker's bytes. Every later write by anyone is hidden;
- the same with DELETE (a delete marker dated 2099) and CompleteMultipartUpload;
- `1514-06-14T00:25:26.290448384Z` is stored as 2099-01-01. A version stores `UnixNano`, which wraps for years before 1678 and after 2262;
- an archive entry (PutObjectExtract) dated 2099, or with PAX seconds `9223371985585452387`, does the same with `s3:PutObject` alone. Those seconds overflow `time.Time`: `After(now)` is false, `UnixNano` wraps to 2099;
- a CopyObject with the marker and a tagging timestamp of 2099 is accepted. The three timestamps decide "newest wins" for tags, retention and legal hold.

Public: relvo-labs/granary #129 (PR #145) and #151 (PR #156). They honour the headers only for `s3:ReplicateObject`. That does not stop `readwrite`: `s3:*` includes `s3:ReplicateObject`.

## What

1. **A replication right** (`cmd/handler-utils.go`, `hasReplicationOnlyHeader`). `s3APIMiddleware` refuses a request that carries any of the six headers with 403, as it does the marker since note 134, when its caller holds none of `s3:ReplicateObject`, `s3:ReplicateDelete`, `s3:ReplicateTags` on the bucket or object. A POST form upload has no such caller and is refused when it sends them.
2. **Past times only, for every caller, root included** (`hasFutureReplicationSourceTime`, `isPastTime`). `s3APIMiddleware` refuses with 400 `InvalidArgument` a request whose `x-minio-source-mtime` or any of the three timestamps is not after the Unix epoch, or is later than the server's clock plus `globalMaxSkewTime` (15 minutes). The same applies to a value that is not a time. Every value of a repeated header is checked.
3. **Archive entries** (`PutObjectExtractHandler`). An entry whose time `isPastTime` refuses against "now" is stored with the server's time. A past time is kept.

`isPastTime` compares whole Unix seconds first. `Unix()` is exact for every `time.Time`, while `After` and `UnixNano` are not. So a time it accepts is stored as it is.

## Alternatives rejected

- **Right only (granary).** `readwrite`, `consoleAdmin` and every custom `s3:*` policy hold the replication actions: the measured attack runs unchanged.
- **A stricter "who".** The candidates were:
  - the right granted by name, not by `s3:*`;
  - root and `site-replicator-0` only;
  - a list of source credentials on the target;
  - a new action.

  None stops a real peer's credential from dating a version 2099. Each one breaks setups that work:
  - a target user with `readwrite` stops replicating;
  - `site-replicator-0` inherits the policies of whoever ran `mc admin replicate add` (`cmd/site-replication.go`);
  - a one-way target knows nothing about its sources.
- **Ignore the headers, or replace a future time with the server's.** The replica then differs from its source for good. The source compares mtime and ETag and sends the object again on every pass. Refused, the version shows as FAILED at the source, with the reason.
- **`After(now + skew)`.** The `UnixNano` wrap goes through it.
- **Every write becomes the latest** (`max(now, latest + 1 ns)`). It would also repair versions planted earlier. But the false date would spread to every later version, and every write would need a metadata read first.

The 15 minutes are not a new tolerance. A source whose clock is further ahead cannot sign requests at all (`cmd/auth-handler.go`, `cmd/signature-v4.go`).

## Limits

- A holder of a replication right, `s3:*` included, can still date a version up to 15 minutes ahead, date it in the past, or choose its ETag. That is what `s3:ReplicateObject` grants in MinIO. A Deny on the three replication actions takes it away from a given user: it is measured, and it must not be attached to a replication target user.
- Versions dated in the future before this change are not repaired. They still hide later writes of their key until they are deleted by version ID. Find them with `mc ls --versions --recursive --json` and a filter on `lastModified`. They no longer replicate to an upgraded target: their status is FAILED.
- Batch replication of small objects goes through an archive. A source version dated later than the target's clock arrives with the import time.
- Internal paths (batch pull, decommission, rebalance, heal) do not pass `s3APIMiddleware` and keep the times they read.
- A write marked as a replica still skips the Object Lock check of the version it names (note 181). That is a separate fix.

## Tests

- `TestReplicationSourceHeaders` (`cmd/replication-source-headers_test.go`), full test server with IAM users:
  - H1–H5: a writer without a replication right sends each header on PUT, copy, CompleteMultipartUpload, DELETE and GET;
  - F1–F4: future, wrapped and unparsable times, as a user with the actions named and as a user with `s3:*`;
  - F7: a second header value;
  - A0–A3: archive entries dated 2099, 2300 and the overflowing seconds;
  - controls: H6, F5, F6 (a peer 10 minutes ahead, a past time stored as given), A2;
  - F8 and A3: a later write is the one GET returns.

  On `master` every probe fails.
- `TestIsPastTime`: 18 edge values. For every accepted time, the stored `UnixNano` gives it back.
- `TestPostPolicyIgnoresQueryAndHeaders`: the form with the source headers is now refused (403). Without them it still writes a new version, and the locked one is untouched.
- Live, on the aursu.18 image and on this branch's image:
  - the version-pinning exploit and ten variants (home KB `tools/aursu19-phase0/mtime/`, `tools/aursu19-phase0/s20/`);
  - a two-site replication test. It covers bucket replication with the documented policy and with `readwrite`, active-active, batch, site replication, multipart, delete markers and tags. Every version must be identical on both sides.
