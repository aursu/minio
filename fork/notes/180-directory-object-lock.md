# 180 — Object Lock: a key ending in "/" keeps its locked version

Date: 2026-12-17.

## Why

A key that ends in "/" has only the null version: `putOpts` sets
`opts.VersionID = nullVersionID` for it, so a write does not add a version,
it replaces that one in place.

**Any user with `s3:PutObject` could replace a locked object.** In a bucket
with Object Lock, a second write to such a key replaced the data and removed
the COMPLIANCE or GOVERNANCE retention and the legal hold. `PutObject`, a
streaming `PutObject`, `CopyObject`, a POST policy upload and a directory
entry of an extracted archive (`PutObjectExtractHandler`) all did it.

`checkPutObjectLockAllowed` read the existing version only when the request
named one: `getOpts` does not map such a key to the null version. Since
note 181 it takes the version the write replaces, and leaves the null
version of such a key to `checkDirObjectLock`.
`PostPolicyBucketHandler` did not read it at all. `DeleteObject` was right:
`delOpts` maps the key and `enforceRetentionBypassForDelete` refuses.

**A multipart upload did the same by the stored name.** The object `x/` is
stored as `x__XLDIR__`, and `isDirObject` is true for both names.
`IsValidObjectName` (`cmd/object-api-utils.go`) refuses `x/` for a multipart
upload, but not the literal key `x__XLDIR__`. `putOpts` gave that upload the
null version, and `CompleteMultipartUpload` replaced the locked `x/`.

**Any user with `s3:DeleteObject` could delete a locked object.**
`DeleteMultipleObjectsHandler` read the existing version before it mapped the
key to the null version, and kept what it had read in variables shared by all
entries. For an entry `x/` without a version ID,
`enforceRetentionBypassForDelete` got an empty `ObjectInfo`, or that of the
entry before, and the locked null version was deleted for good.

Found with a probe test on 2026-12-17, and the last two in the review of this
change. `putOpts` and the condition in `checkPutObjectLockAllowed` are the
same in upstream's `RELEASE.2025-10-15T17-29-55Z`; the defects were not run
there. No CVE record for them is known to us.

## What

`checkDirObjectLock` (`cmd/bucket-object-lock.go`) runs before the write in
the four handlers, after `putOpts`. It acts only when `isDirObject` is true
for the key, the write takes the null version and the bucket has Object
Lock. It reads the null version and refuses with `ObjectLocked` (400
`InvalidRequest`) when `enforceRetentionForDeletion` calls it locked: legal
hold, or COMPLIANCE or GOVERNANCE retention that has not expired.

One exception, for folder markers. Clients write an empty marker again and
again, and in a bucket with default retention the first one is locked at
once. An empty object may replace an empty one when all of this holds:

- the existing marker is not on legal hold;
- the new marker gets a retention of the same mode, or COMPLIANCE over
  GOVERNANCE;
- its retain-until date is not earlier than the existing one.

The retention of the new marker is the one the handler is about to store:
from the request headers or the bucket default for `PutObject`,
`CopyObject` and an archive entry, the bucket default for a POST. For
`CopyObject` it is read from the metadata to store. The handler first
removes the source's lock metadata (`FilterObjectLockMetadata`). For a copy
sent with `X-Minio-Source-Replication-Request` it then stores the computed
retention only when the request also has a source retention timestamp, so
such a copy can store none. The header needs a replication right
(`isUnauthorizedReplicationRequest`, note 134); a caller without one gets
403.

What the check guarantees: when it lets an empty marker replace a locked
empty marker, the stored marker has a retention of that mode or COMPLIANCE,
until that date or later.

The size of the new object is the stored one, not one the client can
misstate:

- `PutObject`: `Content-Length`, or `X-Amz-Decoded-Content-Length` for a
  streaming upload. `hash.Reader` reads no more than that: a request that
  declares 0 and sends data fails with `ExcessData`.
- `CopyObject`: the actual size of the source.
- Archive entry: the size in the tar header, which is all the tar reader
  gives.
- POST: the number of bytes of the file part, known when the handler read
  the part into memory. Whether it does depends on the length of the
  request less the form fields read so far. Otherwise the size is unknown
  and counts as not empty.

The size of the existing object is its actual size (`GetActualSize`): an
empty marker stored with SSE-S3 has size 0 too.

A read of the existing version that fails for another reason than "not
found" refuses the write with that error.

GOVERNANCE is refused like COMPLIANCE, with the bypass header and
`s3:BypassGovernanceRetention` too. A caller with that right can delete the
marker with the bypass header and then write.

Writes marked as replicas, which need the replication right, are not
checked here, as `checkPutObjectLockAllowed` does not check them either. A
POST has no such exception: its HTTP headers are not part of the form
(note 178).

`checkNewMultipartArgs` and `checkCompleteMultipartArgs`
(`cmd/object-api-input-checks.go`) refuse a name for which `isDirObject` is
true, with `ObjectNameInvalid` as for `x/`. The second one stops an upload
that was begun before the first refused it.

`DeleteMultipleObjectsHandler` maps the key to the null version before it
reads the version, and starts every entry with an empty `ObjectInfo` and no
error.

## Alternatives rejected

- **Map the key to the null version in `getOpts`.** Then
  `checkPutObjectLockAllowed` would see the version, but it knows no
  size, is not called for a POST, and `getOpts` serves the read handlers
  too.
- **Reuse `enforceRetentionBypassForDelete` to allow the governance
  bypass.** It authenticates the request again with `checkRequestAuthType`,
  which refuses streaming uploads and does not fit a POST form or the
  entries of an archive.
- **Refuse every write over a locked marker.** A client that creates the
  same folder twice in a bucket with default retention would fail.
- **Allow an empty marker over an empty locked one without looking at the
  new lock.** The first version of this change did. An empty write without
  retention headers then left an unlocked marker, and the next write put
  data there.
- **Give such keys real versions.** It changes the storage format of
  directory objects.

## Limits

- A marker that is locked longer than the bucket default, or locked in a
  bucket without default retention, cannot be written again without
  retention headers that keep its lock. A client that only re-creates
  folders gets 400 there. The same holds after the default retention of a
  bucket was shortened.
- The default retention is computed from the clock of the node that
  serves the request (`UTCNowNTP`, the local clock when no NTP server is
  set). A marker written through one node and written again through a node
  whose clock is behind gets an earlier date and is refused with 400. It
  fails closed.
- A POST that is not read into memory is refused over a locked empty
  marker even when its file is empty: a form with a large body around an
  empty file. Not run through the router.
- A POST fan-out entry does not take the null version. In a versioned
  bucket it adds a version to such a key, and the locked null version
  stays. A bucket with Object Lock cannot exclude prefixes or folders from
  versioning (`PutBucketVersioningHandler`). Nothing was changed there.
- With `X-Amz-Meta-Minio-Snowball-Ignore-Errors` an archive entry refused
  for a lock is skipped and the request answers 200, as for an entry that
  `checkPutObjectLockAllowed` refuses. Read in the code, not run.
- A literal key `x__XLDIR__` cannot be used for a multipart upload. The
  other writes to it reach the object `x/`, as before, and are checked like
  writes to `x/`.
- For a null version that is a delete marker `getObjectInfo` returns
  `MethodNotAllowed`, and `checkDirObjectLock` would refuse the write with
  it. Read in the code, not run. We found no way to create one
  in a bucket with Object Lock: a plain delete of such a key, a replica
  delete-marker request for it and `ObjectLayer.DeleteObject` with
  `DeleteMarker` and the null ID left none.
- Restore, decommission and rebalance move existing versions. FTP and SFTP
  write through the S3 API. Read in the code, not run.

## Tests

`cmd/dir-object-lock_test.go`, through the router on both backends.

`TestDirObjectLock`. For `PutObject`, streaming `PutObject`, `CopyObject`,
POST form and extract: data or an empty object over data under COMPLIANCE,
GOVERNANCE and legal hold, data over an empty locked marker, and an empty
marker over one on legal hold are refused, and the version keeps its ID,
ETag, time, data and lock. Before the change all of these returned success
and replaced the version. An archive writes a key ending in "/" only as an
empty directory entry, so its cases are the ones with an empty new object.
The same write by the stored name `...__XLDIR__` is refused by
`checkDirObjectLock`; that does not depend on the multipart check.

The exception: an empty marker over an empty COMPLIANCE marker is refused
without a new lock, with an earlier date, with GOVERNANCE, with legal hold
only, and as a copy of the marker onto itself; data sent after each of
these is refused. With the first version of the check all of these
returned 200: without a new lock the marker was left unlocked and the data
was stored, in the other cases the retention was replaced with a weaker
one or with a legal hold alone.
It is written with a later COMPLIANCE date, with the same date, with
COMPLIANCE over GOVERNANCE, and in a bucket with default retention, and is
locked afterwards. The same-date case fails when the comparison is "later"
and not "not earlier". A copy of an empty object sent as a replication
request, in a bucket with default retention, is refused for the root user;
when the check took the computed retention it returned 200, left the marker
unlocked, and the data was stored. A user with `s3:PutObject` only gets 403
for the header.

Controls that passed before and after: expired retention, an unlocked
directory object, a locked normal key (a second version is added, the first
is unchanged), and a bucket without Object Lock. The fan-out cases state
that an entry adds a version and leaves the locked one.

Also: a PUT with the bypass header by the root user is refused; a copy of a
locked key with data onto itself with `REPLACE` is refused; a streaming PUT
that declares a length of 0 and sends data gets 400 `ExcessData` and leaves
the marker; a PUT marked as a replica behaves as before the change, and
that case fails when the replica condition is taken out of
`checkDirObjectLock`.
`checkDirObjectLock` with a reader that fails returns that error, nil for
"not found", and `ObjectLocked` for an unknown size over an empty locked
marker.

`TestDirObjectLockEncryptedMarker`: with SSE-S3 as bucket default and
default retention, an empty marker is written twice and data is refused. It
passed before `GetActualSize` was used as well.

`TestDirObjectLockDeleteObjects`: `DeleteObjects` with a locked `x/` alone,
and after an entry that names an unlocked version, keeps it and reports the
lock; before the change both deleted it. GOVERNANCE without the bypass
header was deleted too and is kept; with the header it is kept for a user
without `s3:BypassGovernanceRetention` and deleted for the root user. An
unlocked directory object is deleted.

`TestDirObjectLockMultipartStoredName`: `CreateMultipartUpload` for
`upload__XLDIR__` gets 400 `XMinioInvalidObjectName` and the locked
`upload/` is unchanged; before the change the upload completed and replaced
it. Both argument checks return `ObjectNameInvalid` for the name, after the
errors for a bad bucket name and a malformed upload ID.
