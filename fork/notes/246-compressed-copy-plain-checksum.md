# 246 — A copy into a compressed key stores the checksum of the plain bytes

Date: 2026-12-24. aursu.21 S4, reevaluation 2026-12-17 P2 #27; phase 0
measurement M5.

## What

`CopyObjectHandler` (`cmd/object-handlers.go`), when the destination is
compressed: a `hash.Reader` (`plainReader`) is put over the plain source
stream, before the S2 compressor. The server-side checksum hasher (a
requested `x-amz-checksum-algorithm`, the CRC64NVME a source without a
checksum gets, the full-object checksum of a multipart source) is added
to that reader when it is made, before the compressor starts reading:
`copyServerSideChecksumType` gives the type the handler's decision further
down gives, and that decision adds no second hasher for a compressed copy.
The `PutObjReader`'s raw reader, whose result the object layer stores, is
that reader. An uncompressed copy is unchanged.

## Why

The hasher was added to `srcInfo.Reader`, which wraps the already
compressed stream: the copy stored the checksum of the compressed bytes.
Measured in phase 0 (home repo
`workspace/minio-fork/tools/m21-phase0/m5-compressed-copy.{sh,log}`,
article `write-read-path/compressed-copy-checksum.md`), aursu.20 with
compression on for `.txt`: copies to `.txt` stored `mhoapA==` (CRC32),
`Hbc9pA==` (CRC32C) and `18GXFJhcp/4=` (automatic CRC64NVME) for bytes
whose checksums are `0U0Haw==`, `jTEMHQ==` and `uncqhx3potw=`; aws-cli's
GET with `--checksum-mode ENABLED` failed for all three. The data was
intact. `PutObjectHandler` puts its checksum on the plain body before it
compresses, and was right.

## Alternatives rejected

- **Compute the checksum from the source's stored one:** the source may
  have none, another algorithm, or a composite one; the server has to
  read the bytes anyway.
- **Hash after decompressing again:** a second pass over the data for a
  value the first pass can give.

- **Add the hasher where the decision is made, as for an uncompressed
  copy:** the first version of this change did that. The compressor's
  goroutine starts reading when it is made, so the hasher was set while
  bytes went through: a data race, and bytes the checksum could miss. CI's
  `-race` run caught it (`TestCopyObjectCompressedChecksum`,
  `TestAPICopyObjectHandler`). Moving the whole decision before the
  compression would also change the paths that never reach it (a copy made
  metadata-only).

## Limits

- The raw reader also gives the copy's MD5 (`MD5Current`). It was the
  plain bytes' before too (`etag.Wrap` passes the inner ETag through);
  the test and the live check show the same ETag as an uncompressed copy.
- Objects copied by earlier versions keep their wrong checksum; nothing
  rewrites them.

## Tests

- `cmd/copy-object-compressed-checksum_test.go`,
  `TestCopyObjectCompressedChecksum` (compression on for `.txt`): a copy
  to `compressed-copy.txt`, checked compressed, and one to
  `plain-copy.bin` answer the same checksum on GET with checksum mode, for
  CRC32 and CRC32C requested, for a source without a checksum
  (CRC64NVME), and for CRC32 with SSE-S3; the ETags are equal
  (unencrypted); both GETs return the source bytes.
- On `master` (`b9e87f050`) all four cases fail, the SSE-S3 one too
  (another value on each run).
- Mutations, each caught: the CRC64NVME hasher on the compressed reader
  again; the hasher on the plain reader but the stored result taken from
  the compressed one (no checksum stored).
- `-race`, three runs of it and `TestAPICopyObjectHandler`: no race (the
  first version raced, above).
- Live (home repo `workspace/minio-fork/tools/s4-aursu21/compressed-copy-checksum.sh`,
  log `compressed-copy-checksum-branch.log`), the M5 stand with the branch
  binary (run again with the race fixed): the `.txt` copies store `0U0Haw==`, `jTEMHQ==` and
  `uncqhx3potw=`, the `.bin` copies' values; aws-cli verifies every GET;
  `part.1` of the `.txt` copy is still 9,983 bytes (compressed).
