# 247 — A multipart object with a full-object CRC32/CRC32C checksum replicates

Date: 2026-12-24. aursu.21 S5, A213/A144 (reevaluation 2026-12-17 P1
#10); phase 0 measurement M8.

## What

`replicateObjectWithMultipart` (`cmd/bucket-replication.go`): when the
source is a multipart object whose checksum is of type `FULL_OBJECT`, the
upload on the target is created with `x-amz-checksum-type: FULL_OBJECT`
(beside the algorithm, which it already carried), and the complete sends
the type with the value. A composite checksum, an object without a
checksum and an SSE-C object go as before.

## Why

The target's upload was created without a type, so the target computed
a checksum of the part checksums and refused the full-object value at
the complete: "The provided 'x-amz-checksum' header does not match what
was computed". The version stayed `FAILED`, and every retry sent the same
requests. CRC64NVME was not affected (it has only the full-object type).

Measured in phase 0 (home repo `workspace/minio-fork/tools/m21-phase0/m8-multipart-checksum-replication.{sh,log}`,
`m8-ftp-upload-replication.{sh,log}`; article
`write-read-path/multipart-full-object-checksum-replication.md`), two
aursu.20 servers: a 4-part CRC32 FULL_OBJECT upload and two FTP uploads
(1 and 40 MiB) were `FAILED`. The FTP and SFTP servers write every file
with `minio.ChecksumFullObjectCRC32C` and an unknown size, so as a
multipart upload: no file uploaded by FTP or SFTP to a replicated bucket
ever reached the target.

## Alternatives rejected

- **Send no checksum for such objects:** the replica would lose a
  checksum the target can verify.
- **Replicate them as one PUT:** the value would likely match (it is of
  the whole body; not measured), but the replica would lose the source's part layout and
  multipart ETag, which replication keeps.
- **Change the FTP/SFTP servers to write composite checksums:** fixes new
  files only; the objects already written, and S3 clients that ask for
  `FULL_OBJECT`, would still fail.

## Limits

- Both requests need the type: without it at the create, the complete is
  refused as before; without it at the complete, the target answers
  "checksum type mismatch" (mutations below).
- An SSE-C object's checksum is not read by the replication (it carries
  it encrypted, in its own header); unchanged.
- A target older than the full-object type (before upstream's support
  for `x-amz-checksum-type`) is not covered; not measured.

## Tests

- `cmd/replication-multipart-checksum_test.go`,
  `TestReplicateMultipartChecksums`: objects of three parts uploaded with
  minio-go to the test server, then replicated with `putReplicationOpts`
  and `replicateObjectWithMultipart` to another bucket of the same server
  (a MinIO target): CRC32 and CRC32C `FULL_OBJECT` arrive with the
  source's value and type; a composite CRC32 too.
- On `master` (`b9e87f050`) the two full-object cases fail with the
  target's "The provided 'x-amz-checksum' header does not match what was
  computed", as in M8.
- Mutations, each caught: the type left out at the create (the same
  refusal); the type left out at the complete ("checksum type mismatch").
- Live (home repo `workspace/minio-fork/tools/s5-aursu21/`), the M8
  stands with the branch binary on the source and aursu.20 as the target:
  - `multipart-checksum-replication.sh`: the 4-part CRC32 `FULL_OBJECT`
    object `COMPLETED`, on the target with the same `v15Pcw==` and type;
    the composite, CRC64NVME and checksum-less objects as before
    (`multipart-checksum-replication-branch.log`);
  - `ftp-upload-replication.sh`: the 1 MiB and 40 MiB FTP uploads
    `COMPLETED`, full size on the target
    (`ftp-upload-replication-branch.log`). On aursu.20 all were `FAILED`.
