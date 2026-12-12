# 145 — the zip index of an encrypted archive is never stored in clear

Date: 2026-12-12.

## What

1. **`updateObjectMetadataWithZipInfo`** (`cmd/s3-zip-handlers.go`), which
   every path calls to store an archive's index, now encrypts the index
   itself when the archive is encrypted and the caller passed no
   `EncryptFn`.
   - SSE-S3 and SSE-KMS: it uses the object key unsealed through the KMS
     (`metadataEncryptFn`, as GET and HEAD already did).
   - Without a key it can use (SSE-C with no customer key): it returns the
     index without storing it, and removes a clear index left by an older
     release (`dropArchiveInfo`).
2. **`ObjectInfo.ArchiveInfo`** (`cmd/object-api-datatypes.go`) reports no
   index when the stored one is clear and the object is encrypted. The
   caller then builds an encrypted index in its place. This replaces a
   clear index that an older release stored.

## Why

Lead A325 of the AIStor release notes, rechecked on aursu.14. The s3zip
index lists entry names, sizes and offsets, and is stored in the
archive's `xl.meta` on every drive. GET and HEAD encrypted it for SSE-S3
and SSE-KMS archives. Three paths passed no `EncryptFn` and stored it in
clear:

- the listing inside an archive (`listObjectsV2InArchive`);
- PutObject with `x-minio-extract`;
- CompleteMultipartUpload with `x-minio-extract`.

GET trusted such a clear index from then on. Measured: one listing of an
SSE-S3 archive put both entry names in clear on all four drives. The
content is encrypted; its table of contents was not, and stayed so until
the object was rewritten.

## Alternatives rejected

- **Pass an `EncryptFn` at each of the three call sites.** That is the
  same fix in three places, and the next caller would have to remember it.
  The function that stores the index is the one place that sees every
  index.
- **Refuse s3zip for encrypted archives.** GET and HEAD of SSE-S3 archives
  work and are used; only the storage of the index was wrong.
- **Rewrite clear indexes in a background pass.** The first access does it
  (item 2), and an archive nobody opens leaks nothing more by waiting.

## Tests

- `TestZipIndexOfEncryptedArchive`: erasure object layer, static KMS, SSE-S3
  archives. Three cases:
  - a listing builds the index: it must be stored as `zip-enc` with no entry
    name in clear, and still list both entries;
  - the extract-at-upload call does the same;
  - a clear index stored by hand, naming an entry that does not exist, must
    be replaced by an encrypted index of the real entries.

  It passes here. With master's code all three cases fail: type `zip`,
  names in clear, the stale index listed.
- Live: `fork/test/exploits/zip-index-encryption/` (README has the table).
  aursu.14 puts 8 names in clear on the drives after a listing, keeps them
  through a GET, and puts 8 more for an upload with `x-minio-extract`;
  this change puts none. Listing and GET inside SSE-S3 archives work in
  both. SSE-C archives are refused by s3zip in both releases, as before.
