# 197 — A replica copy of a version onto itself changes metadata only; the STS refresh keeps new sessions

Date: 2026-12-20.

## Why

Review 16 (Fable, before the aursu.19 tag) and its phase 0, measured on
`master` (`9f78e3b17`) against aursu.18, tools `tools/aursu19-phase0/s22/`
and `poc-review-16/` in the home knowledge base.

Replication sends a change of a version's retention, legal hold or tags as a
`CopyObject` of that version onto itself, marked as a replica. The target
did not change the metadata only; it wrote the data again:

- **B1 — lock changes of a multipart version stopped replicating** after the
  first (a regression of note 191). The rewrite made the target's version
  single part with a new ETag. The source then saw a different ETag, sent the
  whole version, and the target refused it over the lock: retention and hold
  on the target stayed behind for good (40 × 400 in the test).
- **N1 — SSE-KMS data was stored in plain text on the target.** The copy
  carries no encryption headers; the source version is encrypted, so the
  handler decrypted and wrote it without encryption (upstream code since
  2023). The marker of the test data was found in `xl.meta` and `part.1` on
  the target's drive, on aursu.18 too. Not when the target bucket has SSE-KMS
  as its default encryption.
- **N3 — lock changes of SSE-C versions never reached the target.** Without
  the SSE-C copy headers the handler took the source as not encrypted,
  expected the decrypted size and read the encrypted stream: 400
  `ExcessData` on every image, aursu.18 included.
- **N4 — SDK checksums and the multipart layout were lost on the target.**
  A copy computes a checksum server-side (CRC64NVME when the source has
  none, a full-object one for a multipart checksum), and a server-side
  checksum forces a rewrite: every copy of a version onto itself rewrote it.
- **B3 — a replica copy with an SSE-C key of the request** stored a locked
  version under the caller's key: nobody else could read it (on aursu.18 the
  lock was lost too).
- **N2** — review 16's fix for B1 (`PreserveETag` on the rewrite) truncated
  the ETag when the target bucket re-encrypted the copy: `a6ac91f9…-2`
  became `ac91f9…-2`. Not taken.

And in the IAM refresh (note 195):

- **B2 — a valid new STS session got 403** during the periodic IAM refresh:
  14 of 3,476,059 requests in 90 s (0 on aursu.18). The refresh removed
  every cached session not in its disk listing, also one created after the
  listing was read. Note 195 expected such a session to be read again on its
  next use; `IsAllowed` reads the cache only, so the request got
  `AccessDenied`. This was the CI failure of #265, taken for a flake.

## What

Decisions D25, D29 (a), D30, Alexander 2026-12-20.

1. **A replica copy of a version onto itself is metadata-only**
   (`CopyObjectHandler`, `replicaSelfCopy`: same object, a replication
   request, the copy source version is the version written). The data, its
   encryption, checksums, parts and ETag stay as the first replication wrote
   them; no storage-class change, compression, decryption, encryption or
   server-side checksum is applied to it. The request's metadata replaces the
   user metadata as before; the internal entries of the version (sealed key,
   compression, actual size) are kept, except the tier entries, which the
   erasure layer keeps itself. The stored ETag (sealed for SSE-KMS and SSE-C
   single part) is taken from the version, not from the reader, which gives
   the client form.
2. **Such a copy with an SSE-C key or SSE-C copy key is refused**, 400
   `InvalidEncryptionParameters`: replication sends none. A copy of a version
   onto itself that is not a replica and carries an SSE-C key no longer
   counts as a copy that keeps its data (`selfCopy`), so the lock checks
   apply to it.
3. **The IAM refresh judges only the sessions cached before it listed the
   disk** (`LoadIAMCache` takes them under the read lock first;
   `iamCache.pruneSTSAccounts`). Each of them is on disk by then
   (`SetTempUser` saves before it caches). A session created during the
   listing is not removed.

## Alternatives rejected

- **Review 16's fix for B1, `PreserveETag` on the rewrite** (D29 (b)). The
  lock state converges, but the data is still rewritten: SSE-KMS data stays
  in plain text on the target, now for good (the ETags match and the source
  never sends the version again), checksums are lost, and N2 truncates the
  ETag.
- **Send the encryption headers from the source.** The source does not have
  an SSE-C key, and re-encrypting on each lock change would still rewrite
  the data.
- **Make every copy of a version onto itself metadata-only.** A user's copy
  may change the storage class, the encryption or the checksum on purpose
  (S3 semantics, key rotation); only the replica copy has nothing to change.
- **Ignore an SSE-C key in a replica copy instead of refusing it.** It is
  never sent by replication; a request that carries one is not replication.
- **A refresh that re-reads sessions it would remove.** A second disk read
  per removed session under the cache lock, for a case the snapshot avoids.

## Limits

- **A replica copy still replaces the user metadata, content type and
  version time** (review 16 backlog item 2): a caller with the right to
  replicate can change them on a locked version. aursu.20.
- **Versions written on the target before this release** keep what earlier
  copies did to them: SSE-KMS data written in plain text stays in plain text
  until the version is replicated again in full.
- **A session cached before the listing and removed from disk behind it** is
  still removed at once, as in note 195.

## Tests

- `cmd/replica-self-copy_test.go`, `TestReplicaSelfCopyMetadataOnly`: a
  multipart version, an SSE-KMS multipart and single-part version and an
  SSE-C version under COMPLIANCE get a replica copy onto itself as
  replication sends it. ETag, size, parts and encryption entries stay, the
  data reads back, the retention and tags change. A replica copy with an
  SSE-C key is 400 and leaves the version as it was. On `master` every row
  fails.
- `cmd/iam-sts-prune_test.go`, `TestPruneSTSAccounts`: a session created
  during the listing stays, one removed from disk goes, an unreadable one
  stays, no disk listing removes nothing. With the old loop (the whole cache
  judged) the first row fails.
- Live, two TLS sites with KMS, source and target on the same image
  (`s22.sh`, `kms-atrest.sh`, review 16's `relock.sh`, `ssec.sh`): retention
  three times, tags, a hold release on SSE-KMS, SSE-C, checksum and plain
  versions. This branch: 0 of 13 versions differ after every step, no
  plain-text marker on the target's drive (with and without default
  encryption), no refused request. `master`: B1 and N1–N4 as above.
- Review 16's race test (32 workers, 90 s): 0 of 3,479,181 requests refused
  on this branch.
