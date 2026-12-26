# 261 — A bucket whose metadata the startup scan could not read gets its rules when it enters the cache

Date: 2026-12-26. aursu.21, found by the pre-tag watch of the other forks
(lesson 3): pgsty/silo issue #434 (their fix #443 and follow-ups
`0664108f4`, `6076e1679`, `409a4bbbd`). Follows note 227.

## What

`BucketMetadataSys.GetConfig` (`cmd/bucket-metadata-sys.go`), when it
loads a bucket's metadata on a cache miss, now installs the bucket's
notification rules (`globalEventNotifier.set`) and replication targets
(`globalBucketTargetSys.set`) with it, as `concurrentLoad` and the
metadata refresh already did. It stores the loaded metadata only if the
cache has no entry for the bucket, or an older one (the refresh's rule);
otherwise it keeps and returns the newer entry, and installs nothing.

## Why

The startup scan (`concurrentLoad`) leaves out a bucket whose
`loadBucketMetadata` fails: no cache entry, no rules, no targets ("Unable
to load bucket metadata, will be retried"). The first request that reads
the bucket's configuration (`GetConfig`: nearly every PUT reads the
versioning, object lock or replication configuration) then loaded the
metadata and cached it, without the rules and targets. The refresh, every
15 minutes, installs them only when the disk's metadata is newer than the
cached one, which it no longer was. The bucket therefore stayed without
its notification rules, and without its replication targets, until a
restart or a new configuration of that kind; `mc event ls` and
`GetBucketNotification` showed the rules all the time.

Measured on aursu.20 (home repo
`workspace/minio-fork/tools/minio-r21-release-check/lesson3/notify-failed-startup-read.sh`;
article `startup-quorum/bucket-rules-after-failed-startup-read.md`): one
server of four drives, a webhook, buckets `bkt-a` and `bkt-c` with put
events; `bkt-a`'s metadata unreadable on three drives for one restart
("Unable to load bucket metadata, will be retried: Prefix access is
denied"), then readable again: `mc event ls` shows the rule on both, and
three PUTs per bucket gave 0 events for `bkt-a` and 3 for `bkt-c`.
Sixteen minutes later, past the 15-minute refresh, one more PUT per
bucket: again 0 events for `bkt-a`, 1 for `bkt-c`
(`notify-failed-startup-read-aursu20-{short,long}.log`).

The replication targets were read from the code and shown by the unit
test below, not measured live: a replicated bucket in the same state
would have no target client, the path of A092 (aursu.21 phase 0, M4,
which did not reproduce it by a restart alone).

## Alternatives rejected

- **silo's fix (#443):** notification rules published under the metadata
  lock with every cache entry, and a per-bucket admission that answers 503
  until a failed bucket's rules are loaded. It also covers a write while
  storage is still failing, but it is about 600 lines with its tests, and
  silo needed three follow-ups for it (a deleted bucket's name kept 503,
  waiters of a cancelled load). The defect here is the missing install;
  this closes it in the one place that lacked it.
- **Reload failed buckets in the refresh:** the refresh runs every 15
  minutes; events and replications of that time would still be lost.
- **Fail the startup until every bucket loads:** one bad bucket would
  keep the whole server down.

## Limits

- While the bucket's metadata still cannot be read, requests that need it
  fail or go on without it as before; a write that succeeds then emits no
  event. silo's admission check refuses such writes; this change does not.
- A load and a concurrent configuration change can still interleave
  between the load's read and its store; the newer entry is kept when it
  is already stored, as the refresh does.

## Tests

- `cmd/notification-failed-startup-read_test.go`:
  - `TestNotificationRulesAfterFailedStartupRead`: the startup scan's
    read of the bucket metadata fails once; then three PUTs, first or
    after a `GET ?notification`, give three events (ErasureSD and
    Erasure);
  - `TestReplicationTargetsAfterFailedStartupRead`: the same with a
    replication target: after the first `GetConfig` the target and its
    client are loaded;
  - `TestBucketMetadataLoadKeepsNewerEntry`: a newer entry without the
    rule, stored while `GetConfig` reads the disk, is kept and returned,
    and the removed rule is not installed again.
- On `master` (`7c26d6356`) all three fail: "0 events for 3 PUTs after a
  failed startup read", "replication target not loaded … 0 targets", "the
  older metadata replaced the newer cache entry".
- Mutations, each caught: no notification install (0 events); no target
  install (0 targets); the newer entry overwritten (the removed rule
  installed again).
- `-race` on the notification, bucket metadata, replication and startup
  tests of `cmd`; golangci-lint 2.15.0 on `./cmd/...`: 0 issues.
- Live, the branch binary over the aursu.20 image, the same stand (log
  `notify-failed-startup-read-branch.log`): the same startup error for
  `bkt-a`, then 3 events of 3 for `bkt-a` and 3 of 3 for `bkt-c`.
