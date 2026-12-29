# 269 — Copies of full-object multipart objects and 2023-04-20 checksums replicate

Date: 2026-12-29. aursu.22 S40; review 20 H-3 and M-3; phase 0
measurements M2 and M3.

## What

Two changes in `cmd/bucket-replication.go`, both about which checksum the
replication sends.

1. `putReplicationOpts` reads the checksum type from the object's own
   checksums (`decryptChecksums`), not from `getCRCMeta`. A single-part
   object whose checksum is a full-object one with the multipart flag (a
   CopyObject copy of a `FULL_OBJECT` multipart object) now goes as one
   PUT with its value, as the existing check meant.
2. The legacy test of note 248 becomes "a multipart object whose parts
   carry no checksums" (`partChecksumsMissing`), in both places that use
   it: the options of the upload and the checksum sent at the complete.
   Such an object replicates as a multipart upload without a checksum.

## Why

**Copies (H-3).** CopyObject writes one part (a 32-character ETag) and
keeps the source's checksum with its multipart flag and type
`FULL_OBJECT`. `putReplicationOpts` set `isMP` from that flag; the check
meant to send a full-object copy as one PUT read `x-amz-checksum-type`
from `getCRCMeta`, which drops that key, so it was never true (upstream's
check is the same). The copy went through `replicateObjectWithMultipart`
with one part and no part checksum, the target refused it ("Invalid
arguments provided"), and the version stayed `FAILED` for good. Measured
in phase 0 on aursu.21 (M2): the copies of a CRC64NVME object uploaded by
`aws s3 cp`, of a CRC32 full-object one, of a 40 MiB FTP upload and of an
SSE-S3 full-object one never replicated; 13 of 17 objects `COMPLETED`.
So a copy of anything current AWS tools, FTP or SFTP upload never reached
the target.

**2023-04-20 checksums (M-3).** `RELEASE.2023-04-20T17-56-55Z` stored the
multipart flag and the part count with the object's checksum, but no part
checksums; `RELEASE.2023-04-28T18-11-17Z` added them. Note 248 detected
the older form by the missing multipart flag, so this one passed as a
current object: the upload declared CRC32, the parts went without one,
and the target refused the first part ("checksum missing, want "CRC32"").
Measured in phase 0 (M3): an object written by that release, built from
its tag, stayed `FAILED` on aursu.21. What both forms share, and what
makes the value unverifiable, is the missing part checksums, so the test
now looks for that.

## Alternatives rejected

- **Make `getCRCMeta` keep the type key:** its callers copy the map into
  request headers and part headers; the type would go out with every
  part and every single PUT. The type is needed in one place, so it is
  read there.
- **Read the `ChecksumIncludesMultipart` flag from the stored bytes:** it
  needs the decrypted checksum, which `ToObjectInfo` already decodes into
  the parts' `Checksums`; a second decoder in `internal/hash` for one
  bit adds code that can drift from `ReadPartCheckSums`.
- **Treat every single-part copy with a multipart checksum as a single
  PUT:** a composite value is a checksum of part checksums, which the
  target of a single PUT cannot reproduce. Only a full-object value is
  the checksum of the body. (Seen with both clients tried, aws-cli in
  the M2 stand and minio-go in the test: CopyObject gives a copy of a
  composite object a fresh full-object checksum, so the copies made there
  never carried a composite value.)

## Limits

- The replica of a 2023-04-20 object has no checksum where the source
  has one, as for note 248.
- `partChecksumsMissing` depends on `ToObjectInfo` having decoded the
  part checksums. An SSE-C object's are not decoded without the key; its
  checksum goes in the SSE-C header and is untouched here. An SSE-S3 or
  SSE-KMS object whose checksum cannot be decrypted (KMS unreachable)
  would replicate without a checksum, but its data cannot be read either.
- Objects that already show `FAILED` need a resync (`mc replicate resync
  start`) or a new write to be retried; this change does not queue them.

## Tests

- `cmd/replication-multipart-checksum_test.go`:
  - `TestReplicateCopyChecksums` (new): copies of CRC32 and CRC32C
    full-object and CRC64NVME multipart objects go as one PUT and arrive
    with the source's value and type; a copy of a composite object
    (control) too.
  - `TestReplicateMultipartChecksums`, new case `legacy-0420-crc32`: an
    object rewritten to the 2023-04-20 form (multipart flag, part count,
    no part checksums) replicates as multipart and arrives without a
    checksum.
- On `master` (`8ac32d645`) both fail on both backends: the three
  full-object copies are sent as multipart, the 2023-04-20 object fails
  with "checksum missing, want "CRC32"".
- Mutations, both caught: the type read from `getCRCMeta` again (the
  copy test); the checksum sent at the complete without the new test
  (the 2023-04-20 case: "x-amz-checksum … does not match").
- `go test -race ./cmd/ -run 'Replicat|Checksum|Copy'` passes; `go vet`
  clean.
- Live (home repo `workspace/minio-fork/tools/aursu22-phase0/`), the
  branch binary in the aursu.21 image on the source, the published
  aursu.21 as the target:
  - M2 matrix (`m2/m2-replication-matrix-s40.log`): 17 of 17
    `COMPLETED`, every copy with the source's checksum and type on the
    target (aursu.21: 13 of 17).
  - M3 stand (`m3/m3-legacy-0420-replication-s40.log`; its stage labels
    say "aursu.21" whatever the image): the object written by the
    2023-04-20 binary (`HswbtQ==-4`) `COMPLETED` after the resync and is
    on the target without a checksum; the control without a checksum and
    a fresh composite object replicated as before.
