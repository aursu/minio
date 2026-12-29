# 248 — A multipart checksum written before 2023-04 replicates without its value

Date: 2026-12-24. aursu.21 S5, A337 (reevaluation 2026-12-17 P2 #20);
phase 0 measurement M8.

## What

`putReplicationOpts` and `replicateObjectWithMultipart`
(`cmd/bucket-replication.go`): a multipart object whose stored checksum
is not a multipart one (no `ChecksumMultipart` flag; `getCRCMeta` reports
it as not multipart) is replicated as a multipart upload without a
checksum: no algorithm or value at the create, none per part (none is
stored), none at the complete. Every other object goes as before.

## Why

Before `RELEASE.2023-04-28T18-11-17Z` (upstream `7fad0c8b4`, "add part
checksums"), MinIO stored a multipart object's checksum as one value, the
checksum of its part checksums, under the plain algorithm type, and did
not store the part checksums. Read today, it looks like a single-part
checksum (`4FS57Q==`, no `-4`). The replication therefore sent the object
as one PUT with that value, and the target, which computes the checksum
of the whole body, refused it. No retry could succeed, and no target can
verify the value: the part checksums it is made of are not kept.

Measured in phase 0 (home repo
`workspace/minio-fork/tools/m21-phase0/m8-legacy-multipart-replication.{sh,log}`):
an object written by a self-built `RELEASE.2023-03-20T20-16-18Z` with a
CRC32 checksum, then served by aursu.20 with a resync, stayed `FAILED`
("x-amz-checksum … does not match"); the same kind of object without a
checksum, and one written by aursu.20, replicated.

## Alternatives rejected

- **Recompute a checksum for the replica:** the server would read the
  object twice, or hash during the transfer and send the value at the
  complete; the replica would carry a checksum the source does not have.
  The target computes its own when a client asks for one later.
- **Keep the single PUT without the value:** a multipart object goes
  multipart, as one without a checksum (`legacy-nocs`) does; the replica
  keeps the source's part layout and ETag.

## Limits

- The replica has no checksum where the source has one; GETs with
  checksum mode get none from the replica.
- Detection is by the stored flags: a multipart object whose checksum
  lacks the multipart flag. Objects written since 2023-04 carry it.
  Superseded by note 269: `RELEASE.2023-04-20T17-56-55Z` wrote the flag
  without part checksums, so the test is now "parts without checksums".

## Tests

- `cmd/replication-multipart-checksum_test.go`,
  `TestReplicateMultipartChecksums`, case `legacy-crc32`: a composite
  CRC32 object rewritten to the old form (the composite value under the
  plain type, part checksums removed) is replicated as multipart and
  arrives without a checksum.
- On `master` (`b9e87f050`) the case fails: the object is sent as a
  single PUT.
- Mutation, caught: the value sent at the complete again (the target's
  "x-amz-checksum … does not match").
- Live (home repo `workspace/minio-fork/tools/s5-aursu21/legacy-multipart-replication.sh`,
  log `legacy-multipart-replication-branch.log`), the M8 A337 stand with
  the branch binary on the source and aursu.20 as the target: the object
  written by the 2023-03-20 binary (`3d2geA==`, 4 parts) `COMPLETED` after
  the resync and is on the target without a checksum; `legacy-nocs` and
  the fresh composite object replicated as before. On aursu.20 it stayed
  `FAILED`.
