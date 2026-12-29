# 268 — A copy that writes no data keeps the compression state of the stored bytes

Date: 2026-12-29. aursu.22 S39, review 20 H-2; phase 0 measurement M1.

## What

`CopyObjectHandler` (`cmd/object-handlers.go`) reads the source's
`X-Minio-Internal-compression` and `X-Minio-Internal-actual-size` before it
decides anything. After the last decision on whether the copy rewrites the
data (`metadataOnly`, after the server-side checksum check), a copy that
writes no data stores exactly those two keys, or neither if the source had
none. The compression decision for new data (`isDstCompressed`, from the
request's `Content-Type` and the destination key) now applies only to a
copy that rewrites the data. A replica's own self-copy is left as it was:
it already keeps the version's metadata (notes 197, 219).

## Why

A copy of an object onto itself (the same key, or a version by
`versionId` in a versioned bucket) is metadata-only: the bytes on disk stay.
The handler still made the compression decision from the request, then
added the compression keys (decision "compressed") or deleted them
(decision "not compressed") and stored that metadata over the old bytes.
The keys then described bytes that were not there. Measured on the
published aursu.21, compression on for `text/*`:

- a compressed `text/plain` object after a tags-only copy, after a
  `REPLACE` with user metadata and no `Content-Type` (the AWS CLI sends
  none), after a `REPLACE` to `application/x-custom`, or after a versioned
  self-copy: HEAD showed the compressed size (9 951 of 374 893 bytes), and
  a GET without checksum validation answered **200 with the S2 stream**;
- a plain object copied onto itself as `text/plain`: GET 500
  `s2: corrupt input`;
- another copy "back" stored `actual-size` 9 951: the object then read as
  the first 9 951 bytes, 200.

aursu.20 and upstream `RELEASE.2025-10-15T17-29-55Z` do the same. Note 246
removed one case (a source without a checksum, whose copy now computes one
and so rewrites the data); the rest stayed.

The same path serves an SSE-C key rotation (`keyRotation`, also
metadata-only); a compressed SSE-C object (with
`compression allow_encryption=on`) lost its compression keys there too,
because an SSE request is never "compressible" without that setting. Read
from the code, not measured: the fix covers it in the same place.

## Alternatives rejected

- **Rewrite the data when the decision differs from the source's state.**
  A tags-only or user-metadata copy carries no `Content-Type`, so the
  decision is "not compressed" for every MIME-type rule: every such copy of
  a `text/*` object would decompress and rewrite it. The cost is a full
  read and write for a metadata change, and the result depends on headers
  the client did not mean to change.
- **Decide from the stored `Content-Type` for a COPY directive.** It fixes
  the tags-only case only; a `REPLACE` that changes the type still
  mismatches the bytes.
- **Keep the keys only when they are missing from the new metadata.** A
  `REPLACE` to a compressible type would still add keys to plain bytes.

## Limits

- An object damaged by an earlier release keeps its wrong metadata: the
  copy now keeps whatever the source has. Its bytes are intact; a client
  that reads them without checksum validation gets the S2 stream (for the
  "compressed bytes, no keys" case) and can decompress it.
- A plain object copied onto itself with a compressible type stays plain;
  compression applies when data is written.
- `actual-size` is kept as the source has it, also for an uncompressed
  multipart object (CompleteMultipartUpload writes it for every object);
  before, such a copy dropped it, and `GetActualSize` fell back to the
  size, which is the same number for those objects.
- Not changed: a copy to another key with the COPY directive still decides
  from the request, which has no `Content-Type`, so a compressible object
  copied that way is stored uncompressed (the data is correct; read from
  the code, not measured).

## Tests

- `cmd/copy-object-self-compression_test.go`,
  `TestCopyObjectSelfCompressionState`, compression on for `text/*`, both
  backends: a compressed `text/plain` source with a `REPLACE` to
  `application/x-custom`, a `REPLACE` with user metadata and no
  `Content-Type`, a tags-only copy, and a plain source with a `REPLACE` to
  `text/plain`. Each source has a CRC32 checksum, so the copy writes no
  data. After the copy: the compression state and both internal keys equal
  the source's, GET returns the bytes put, the checksum is the source's.
  On `master` `f27787eda` all four cases fail on both backends (GET
  answers 200 with 20 058 bytes, or 500).
- Mutations: without the restore of `actual-size` the new test fails (the
  key empty after the copy); with the restore for every copy, not only
  metadata-only ones, `TestCopyObjectCompressedChecksum` fails (a
  compressed copy to another key loses its keys). Without the change (=
  `master`) the new test fails as above.
- `go test -race ./cmd/ -run 'Copy|Compress|Replica'`: ok.
- **Live**, the phase 0 stand
  (`m1-copy-compression.sh`, home KB `tools/aursu22-phase0/m1/`) on the
  published aursu.21 image with this branch's binary: all eleven cases,
  the versioned self-copy by `versionId` included, read back the 374 893
  bytes put; on disk the compressed sources stay 9 983 bytes and the
  plain ones 374 925. On aursu.21 itself five cases fail as described
  above.
