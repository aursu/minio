# 215 — An S3 key holding "__XLDIR__" is refused

Date: 2026-12-23. aursu.20 S16b (Fable F9; D56 (a)).

## What

`containsDirSuffix` (`cmd/utils.go`) reports a key that holds
`globalDirSuffix`. Such a key gets 400 `XMinioInvalidObjectName`
("Object name contains unsupported characters.") wherever the S3 API takes
a key:

- the path of every S3 request (`s3APIMiddleware`, `cmd/api-router.go`):
  reads, writes, deletes, tagging, retention, multipart, select, restore;
- the copy source of `CopyObject` and `UploadPartCopy` (a header);
- a `DeleteObjects` entry (the body): that entry fails, the others are
  deleted;
- the key of a POST form, after `${filename}`, and the key of a fan-out
  entry (`parseFanOutList`);
- an entry of an extracted archive (`PutObjectExtract`), which fails the
  upload as other entry errors do;
- the `Prefix` of a SELECT restore's `OutputLocation`, which starts the
  keys of its output.

The path check runs in the middleware, before authentication, like the
other checks of a name there: it depends on the name alone and tells
nothing about what is stored. The other checks run where the handler has
authenticated the request.

## Why

A directory object `p/` is stored as `p__XLDIR__` (`encodeDirObject`), and
a client could name that stored name. The object layer acted on `p/`; the
policy was matched against `p__XLDIR__`, which a statement on `p/*` does not
match. Phase 0 on the published aursu.19 (home repo
`workspace/minio-fork/tools/aursu20-phase0/s16/`, `s16-aursu19.log`): with a
Deny of `s3:PutObject` on `p/*`, PUT `p__XLDIR__` was written and listed as
`p/`. On `master` (`bb76a5cd1`) the test below also shows, through the
alias and past a Deny on `p/*`: HEAD reads the marker, GET `?tagging` reads
its tags, DELETE and a `DeleteObjects` entry delete it, `CopyObject` copies
it, a POST form, a fan-out entry and an archive entry write it.

A multipart upload to such a name was already refused (note 180), and so
was a part copy from it, late, by `checkNewMultipartArgs` in the object
layer; that check reads the suffix alone.

## Alternatives rejected

- **Evaluate policies on the decoded name (D56 (b)):** every place that
  matches a policy against a key would have to decode it; one missed place
  is the same hole.
- **Refuse writes only:** the alias also reads the marker's metadata and
  tags, deletes it, and sets its retention and legal hold.
- **Refuse in the object layer (`IsValidObjectName`,
  `checkPutObjectArgs`):** decommissioning, rebalancing and replication
  write through it the objects already stored, by their names.
- **The suffix alone, not anywhere in the key:** `a__XLDIR__/b` is stored in
  the directory that holds the marker of `a/`; the rule of D56 is any key
  that holds it.

## Limits

- An object stored before with `__XLDIR__` inside its name (`a__XLDIR__b`)
  can no longer be read, overwritten or deleted through the S3 API; the
  listing still shows it.
- The listing prefix is not checked: names are listed decoded, and listing
  is a bucket permission.
- Admin and batch APIs that take prefixes are not S3 keys and are not
  checked.

## Tests

- `cmd/dir-suffix-key_test.go`, `TestDirSuffixKeyRefused`: a user allowed
  `s3:*` with a Deny on `p/*`; each case starts from a marker `p/` with
  metadata and a tag. PUT, HEAD, GET `?tagging`, DELETE of `p__XLDIR__`; PUT
  of `a__XLDIR__b`; a `DeleteObjects` entry; a `CopyObject` source; a part
  copy from the alias and from a stored `c__XLDIR__d`; a POST form key; a
  fan-out entry key; an archive entry; a restore output prefix. Controls:
  PUT and HEAD of `p/` are refused (403), PUT `ok/x` succeeds.
- `cmd/dir-object-lock_test.go`, `TestDirObjectLock`: the case "by the
  stored name" now expects `XMinioInvalidObjectName` from each writer and
  the locked version unchanged; on `master` it expected `ObjectLocked`, and
  the fan-out entry was written as a new version.
- On `master` every case of the new test fails (32 failures; the part copy
  from the alias is refused there too, by the object layer).
- Mutations, each caught: the check removed from the path, the copy
  source, the part copy source, `DeleteObjects`, the POST key, the fan-out
  key, the archive entry, the restore prefix; the suffix checked at the end
  of the key only.
- Live, the branch binary over the aursu.19 image (home repo
  `workspace/minio-fork/tools/aursu20-phase0/s16/s16b-branch.log`).
