# 227 — Events are not lost at startup; a notification GET leaves the cached rules alone

Date: 2026-12-23. aursu.20 S25 (pgsty/silo #435, their issue #432; D33 (a)).

## What

pgsty's three commits are taken as they are: `c60648f22`, `f81adc655` and
`57b6407e8`. Their production code applies to ours without a change.

- **`GetBucketNotificationHandler`** (`cmd/bucket-notification-handlers.go`)
  builds its answer from a copy of the cached configuration, with its own
  queue list. A queue whose target is not registered is left out of the
  answer only (`slices.DeleteFunc` on the copy). Until now the handler
  removed it from the cached `*event.Config`.
- **Startup admission.**
  - `BucketMetadataSys.loadingNotifications` is set before the HTTP server
    starts (`cmd/server-main.go`).
  - It is cleared when target registration finds no target, or after the
    initial bucket scan has installed every bucket's rules
    (`BucketMetadataSys.init`), before the metadata system reports itself
    initialized.
  - While it is set, the S3 routes that emit an event or manage
    notification rules see no object layer (`eventAPI` in
    `cmd/api-router.go`). They answer 503 `XMinioServerNotInitialized`, the
    answer they already give before the object layer exists, before doing
    anything. There are 22 such routes:
    - GetObject, HeadObject, GetObjectAttributes, SelectObjectContent;
    - PutObject, PutObjectExtract, CopyObject, CompleteMultipartUpload;
    - DeleteObject, DeleteMultipleObjects, PostPolicyBucket;
    - PutObjectTagging and DeleteObjectTagging;
    - Get and PutObjectRetention, Get and PutObjectLegalHold;
    - PostRestoreObject;
    - PutBucket and DeleteBucket;
    - Get and PutBucketNotification.

    Every other request is served as before: ListBuckets, HeadBucket,
    listings, bucket location.
- **`EventNotifier.InitBucketTargets`** no longer reassigns `targetList`
  (`Init` returns the same pointer). The assignment was a write to a
  field that requests read concurrently.

## Why

Phase 0 N1 (home repo `workspace/minio-fork/tools/aursu20-phase0/n1/`)
reproduced both halves on aursu.19.

- **The GET.** The cached rule is removed as soon as a target is absent.
  That happens when a target is removed from the config or not yet
  registered. `mc admin cluster bucket export` reads that cache, so the
  bucket was exported without its rule. The handler also wrote to a
  struct that other requests read.
- **Startup.** S3 requests are served from the moment the object layer
  exists. That is before the targets are registered and before the bucket
  rules are loaded. A PUT in that window finds no rule and emits no event.
  1 of 13 PUTs accepted at startup had no event; the window grows with the
  number of buckets and the speed of the drives.

The routes were checked against our code: the 20 S3 handlers that call
`sendEvent` are exactly pgsty's, each is registered once, and the
notification GET and PUT are the other two.

## Alternatives rejected

- **Hold event-producing requests until the rules are installed, instead
  of refusing them.** A request would wait for as long as the scan of every
  bucket takes, with no bound the client can see. A 503 is the answer S3
  clients already retry, and it is the one these handlers give earlier in
  startup.
- **Guard only the writes and leave GET and HEAD served.** A GET or HEAD
  emits `s3:ObjectAccessed:*` events, which would be lost the same way. As
  in pgsty: while targets exist, object reads also answer 503 until the scan
  ends. pgsty points load balancers at `/minio/health/ready`. In our code
  that endpoint does not wait for the bucket metadata. The one that does is
  `/minio/health/cluster`, which `mc ready` uses: it answers 503
  `bucket-metadata-offline` until the scan ends
  (`cmd/healthcheck-handler.go`, `checkHealth`).
- **Our own version of the fix.** pgsty's applies cleanly and comes with
  their tests. A rewrite would only add a difference to keep.

## Limits

- A server with notification targets answers 503 to object reads and
  writes for the length of the initial bucket scan. A server without
  targets clears the flag as soon as registration ends.
- The flag is set and cleared in `serverMain`. No unit test runs that; the
  live stand covers it.

## Tests

`cmd/notification-startup_test.go`: pgsty's two tests, with the helpers
they use.

- `TestGetNotificationPreservesCachedRules`. It fails on the branch with
  `master`'s handler: "GET changed cached queues: []".
- `TestNotificationStartupAdmission`:
  - the 22 routes answer 503 `XMinioServerNotInitialized` while the flag
    is set; ListBuckets, HeadBucket, a listing and the location are served;
  - the flag is still set while the scan reads the bucket's metadata;
  - after the scan, a PUT is accepted with one event.

  It fails on the branch with `master`'s router: every route answers as
  usual, and the PUT is accepted with no event.
- Mutations, each caught:
  - the GET on the cache;
  - the flag never cleared;
  - the flag cleared before the scan;
  - the guard ignored;
  - PutObject, DeleteBucket and HeadObject each left unguarded.
- Lint, `-race` on both tests, full `./cmd`.
- Live: `n1.sh` (home repo `workspace/minio-fork/tools/aursu20-phase0/n1/`).
  It runs the aursu.19 image, and the same image with the branch binary
  mounted over `/usr/bin/minio`.
  - One bucket, 10 rounds on the branch:
    - every GET during startup still answers with the rule;
    - every PUT after readiness gives its event;
    - each of the 10 PUTs sent from the first second gives its event.

    The window is shorter than one `mc` call here, so no 503 shows.
  - 300 extra buckets, so the scan lasts seconds; 5 rounds each:
    - aursu.19 accepts the early PUT about 0.3 s after the restart, and 3 of
      the 5 give no event;
    - the branch accepts it only after the scan, at 3.9–4.5 s, and all 5
      give their event.

    `mc` retries a 503 by itself, so one call spans most of the window.
