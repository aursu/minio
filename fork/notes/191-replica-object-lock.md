# 191 — Writes marked as replicas and Object Lock

Date: 2026-12-19.

## Why

A write marked as a replica (`X-Amz-Replication-Status: REPLICA`, allowed by
`s3:ReplicateObject` since note 134) skipped the Object Lock check of the version
it named. Measured on the published aursu.18 image and on `master` (`7cabc5179`),
with four callers:
- a user with `readwrite`, whose `s3:*` holds the replication actions;
- the target user of `docs/bucket/replication/README.md`, which has no lock rights;
- the target user of the docs site (`ReplicationRemoteUserPolicy.json`), which has
  `s3:PutObjectRetention` and `s3:PutObjectLegalHold`;
- root.

Every caller could do the following to a version under COMPLIANCE, under GOVERNANCE
or on legal hold:
- **replace its data** with `PUT ?versionId=`, with CopyObject from another object,
  with a multipart upload, or with an archive entry. The lock went with the old data;
- **drop its lock** with a CopyObject of the version onto itself that sends no lock
  headers;
- **delete it** with `DELETE ?versionId=`, also when the request is marked as a
  delete marker.

COMPLIANCE did not hold even against root. Changing a retention or a legal hold
explicitly through a replica needed the same right as the direct call; replacing,
unlocking or deleting the version needed none.

Lawful replication was affected too. With the docs-site policy, a target version
lost its retention after the source extended or shortened it. The source's
metadata copy reached the target with a retention timestamp that was not newer.
In the replica branch of CopyObject the lock was filtered out of the metadata
and put back only for a newer timestamp, so the version kept no lock.

## What

The rules apply to a write marked as a replica that names an existing version
(D16 (a+), Alexander 2026-12-19).

1. **COMPLIANCE and legal hold keep the version** (`replicaOverLock`,
   `replicaLock` in `cmd/bucket-object-lock.go`). The version keeps its data and
   cannot be deleted while it has legal hold on or COMPLIANCE retention that has
   not expired.
   - Writes with other data are refused with `ObjectLocked`: PUT, CopyObject from
     another object, CreateMultipartUpload and CompleteMultipartUpload with a
     `versionId`, archive entries.
   - A copy of the version onto itself is allowed: same bucket, key and version
     ID as source and destination, as replication's metadata copy sends it. Its
     data are the version's own.
   - That copy cannot change COMPLIANCE to another mode or shorten it.
   - It may release a legal hold only with `s3:PutObjectLegalHold`, as before.
   - The same rule covers the null version of a key ending in "/"
     (`checkDirObjectLock`, note 180) and replica deletes
     (`enforceReplicaLockForDelete`).
2. **A replica keeps the lock it does not set.**
   - `checkPutObjectLockAllowed` returns the stored retention and legal hold of
     the named version when the request sets none, instead of none.
   - CopyObject marked as a replication request copies back the stored lock of
     the version it writes when the request leaves it out, or when its source
     timestamp is not newer (`keepObjectLockMetadata`).
3. **GOVERNANCE is left to the source.** The source checked the bypass when its
   user released or deleted the version, and a replica does not carry the bypass:
   the source's `RemoveObject` in `replicateDeleteToTarget` sends no bypass header.
   A replica may still replace, re-lock or delete a GOVERNANCE version, as before.

## Alternatives rejected

- **COMPLIANCE only (D16 (a)).** The README replication user, which cannot release
  a legal hold, could still replace or delete a version on legal hold.
- **Every lock, GOVERNANCE included (D16 (b)).** A version the source deletes with
  the bypass would stay on the target for good. The purge arrives without the
  bypass, and the documented target users lack `s3:BypassGovernanceRetention`.
  This was measured as L8 in `lrepl.sh`.
- **Take the replication actions out of `s3:*`.** That is a departure from AWS. It
  breaks setups that replicate with a `readwrite` target user, and it leaves root
  and the replication users as they were.
- **Refuse every replica write that names a locked version.** Replication's metadata
  copies over locked versions are refused then: extended retention, a released legal
  hold, tags, and the resync rewrite. Encryption and a storage class header turn
  that rewrite into a copy of the data onto itself.

## Limits

- GOVERNANCE versions: as above, by design.
- A replica may release a legal hold or change GOVERNANCE retention with
  `s3:PutObjectLegalHold` or `s3:PutObjectRetention`. The direct call to change
  GOVERNANCE retention also needs the bypass.
- A Deny on `s3:ReplicateObject`, `s3:ReplicateDelete` and `s3:ReplicateTags` takes
  all of this away from a user who does not replicate. It must not be attached to
  a replication target user.
- A copy marked as a replication request that sends `x-amz-metadata-directive:
  REPLACE` loses the stored retention timestamp, so its retention is applied
  whatever its source time. Replication sends COPY. For COMPLIANCE this can only
  extend the retention.
- The null version of a non-empty key ending in "/" under COMPLIANCE cannot be
  rewritten by a replica's copy onto itself either. Note 180 treats a user's own
  copy the same way.
- An error reading the named version, other than "not found", lets the write
  through, as for a write that is not a replica (F12 in the backlog).
- Seen while testing and not changed here:
  - The target policy in `docs/bucket/replication/README.md` cannot replicate
    locked objects at all: they stay FAILED for lack of `s3:PutObjectRetention`
    and `s3:PutObjectLegalHold`.
  - A resync rewrites a multipart version on the target as a single part, with the
    same bytes and a different ETag.

## Tests

- **`TestObjectLockReplica`** (`cmd/object-lock-replica_test.go`), both backends.
  - It runs the root user and the README replication user against COMPLIANCE, legal
    hold, GOVERNANCE, expired and unlocked versions.
  - The requests are: PUT, CopyObject from another object, CreateMultipartUpload,
    archive entry, copy onto itself (COPY and REPLACE metadata directive), DELETE,
    and DELETE marked as a delete marker.
  - Lock changes by a copy onto itself: COMPLIANCE to GOVERNANCE or shortened is
    refused, root and the docs-site user included. COMPLIANCE extended is applied;
    with an older or no source time, the stored retention is kept. A legal hold is
    released only with `s3:PutObjectLegalHold`. GOVERNANCE shortened is applied.
  - A replica delete marker over a locked latest version is written.
  - On `master` every refused and kept row fails, on both backends. The lawful rows
    pass on both.
- **`TestDirObjectLock`.** The replica rows now expect COMPLIANCE and legal hold to
  refuse the root user's replica PUT and GOVERNANCE to take it. They asserted the
  overwrite before. A copy marked as a replication request over an empty locked
  marker now keeps the marker's lock and is the empty-over-empty case of note 180.
- **Live, home KB `tools/aursu19-phase0/s21/`.**
  - `s21.sh` (attack axes B1–B7) on aursu.18, `master` and the branch. On the branch
    COMPLIANCE and legal hold stay intact for every caller; GOVERNANCE behaves as
    described.
  - `lrepl.sh` (lawful replication with Object Lock, four target policies, resync)
    branch to branch and aursu.18 to the branch. Every version matches, except the
    README policy and the resync ETag, which behave as on `master`. Retention
    changes now reach the docs-site target, and a legal hold released and purged at
    once reaches it.
