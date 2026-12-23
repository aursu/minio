# 219 — A replica copy of a version onto itself keeps its metadata and time

Date: 2026-12-23. aursu.20 S23 (review 16 backlog item 2; D32 (a)).

## What

`CopyObjectHandler`, for `replicaSelfCopy` (note 197: the same object, a
replication request, the copy source version is the version written):

- the version's metadata is kept as it is: content type, content encoding
  and the other entity headers, user metadata, storage class and the
  internal entries. The metadata the request sends is not used;
- the version's time is kept (`dstOpts.MTime` from the stored version, not
  `X-Minio-Source-Mtime`);
- what such a copy is for still applies: tags (tagging directive and source
  tagging timestamp), retention and legal hold (`checkPutObjectLockAllowed`,
  `replicaOverLock`, note 191), and the replica status.

## Why

Replication sends a change of a version's retention, legal hold or tags as
a `CopyObject` of the version onto itself. The target replaced the version's
content type, user metadata and time with those of the request: a principal
with the replication right could change a locked version's metadata, and a
newer time made an older version the latest (review 16, X2 and X3). R8 in
phase 0 (home repo `workspace/minio-fork/tools/aursu20-phase0/r8/`,
`r8-aursu19.log`) showed that a lawful source never changes an existing
version's content type or user metadata: a metadata-only `CopyObject` on the
source makes a new version, and replication sends it as one. So D32 (a)
applies to every version, locked or not.

## Alternatives rejected

- **Only versions under a lock (D32 (b)):** no lawful replication changes
  an unlocked version's metadata in such a copy either; one rule is simpler.
- **Take the request's metadata and refuse a change:** a source of an older
  release may send different header case or defaults for the same
  metadata; keeping the stored metadata needs no comparison.

## Limits

- A version whose metadata differs between source and target stays as the
  target has it after such a copy; a new version replicates as before.

## Tests

- `cmd/replica-self-copy-keeps-version_test.go`,
  `TestReplicaSelfCopyKeepsVersion`, a locked and an unlocked version with a
  newer version above them: a replica copy with another content type and
  user metadata, an added key and a newer source time keeps all three and
  the latest version; tags and the extended retention apply.
- On `master` (`e42e2e7dc`) the copy stores `text/html`, `blue` and the
  added key, a new time, and the older version becomes the latest.
- `TestReplicaSelfCopyMetadataOnly` (note 197) and the object-lock replica
  tests still pass.
- Mutations, each caught: the request's metadata used again; the source
  time used.
