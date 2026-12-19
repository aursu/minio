# 181 — Object Lock: a write that names a version honours its lock

Date: 2026-12-18.

## Why

A write can name the version it replaces in place: the `versionId` query of
`PutObject`, `CopyObject` and `CreateMultipartUpload`, or the
`minio.versionId` PAX record of an entry in an extracted archive
(`PutObjectExtractHandler`). `putOpts` takes that ID, and the write replaces
the data and the lock of that version.

**GOVERNANCE did not protect a named version.** `checkPutObjectLockAllowed`
refused only COMPLIANCE and legal hold. Any user with `s3:PutObject` could
replace a version under GOVERNANCE retention, without the bypass header and
without `s3:BypassGovernanceRetention`, which a delete of that version needs.

**An archive entry bypassed every lock.** `checkPutObjectLockAllowed` read
the version ID from the request query with `getOpts`, not from the entry. An
entry with a `minio.versionId` record replaced a version under COMPLIANCE,
GOVERNANCE or legal hold, and the new data had no lock.

Found in the review of note 180 on 2026-12-17. The same code is in
upstream's `RELEASE.2025-10-15T17-29-55Z`; it was not run there. No CVE
record for it is known to us.

## What

- `checkPutObjectLockAllowed` (`cmd/bucket-object-lock.go`) takes the
  version ID the write replaces from its caller instead of calling
  `getOpts`: `opts.VersionID` from `putOpts` for `PutObject`, `CopyObject`
  and an archive entry, the query for the two multipart handlers.
- A named version under GOVERNANCE that has not expired is refused with
  `ObjectLocked` unless the request has the bypass header. With the header,
  the caller needs `s3:BypassGovernanceRetention` (403 otherwise), checked
  with `isPutActionAllowed`, or for an archive entry with `entryCheck` on
  the entry's key and metadata (note 134). The replaced version keeps its
  lock, as before for an expired one.
- The null version of a key ending in "/" stays with `checkDirObjectLock`
  (note 180), which does not accept the bypass header.

## Alternatives rejected

- **Refuse every write that names a version, unless it is replication.**
  AWS S3 has no such parameter, and one fork does this. It also changes
  writes to unlocked versions and needs a trusted replication path, a larger
  change than this fix.
- **Reuse `enforceRetentionBypassForDelete`.** It authenticates the
  request again with `checkRequestAuthType`, which refuses streaming uploads
  and does not fit the entries of an archive (note 180).

## Limits

`CompleteMultipartUpload` refuses the bypass header, so a complete request
with a `versionId` query over GOVERNANCE is refused; the version an upload
writes is set when it starts. Writes marked as replicas were not checked; note
191 decides them.

## Tests

`TestObjectLockVersionedWrite` (`cmd/object-lock-version-put_test.go`), on
both backends, writes over a named version that is not the latest, with
`PutObject`, `CopyObject`, `CreateMultipartUpload` and an archive entry. It
covers COMPLIANCE, legal hold, GOVERNANCE with and without the header and
the right, expired GOVERNANCE and an unlocked version. Before the change the
GOVERNANCE rows were written by all four, `CreateMultipartUpload` started
over COMPLIANCE and legal hold, and the archive entry replaced every locked
version.
