# 134 — Permission checks: retention bypass, replication marker, lookups, archives, POST fan-out

Date: 2026-12-10. Stacked on note 132 (PR of `fix/condition-keys-copy-source`).

## What

1. **GOVERNANCE retention** (`isPutRetentionAllowed`, `cmd/auth-handler.go`;
   `enforceRetentionBypassForPut`, `cmd/bucket-object-lock.go`).
   `s3:PutObjectRetention` is always required. A change that releases an
   active GOVERNANCE retention (removes it, changes its mode, shortens it)
   also needs the bypass header and `s3:BypassGovernanceRetention`. Which
   changes release it is decided from the stored retention, not from the new
   one. Before, either permission alone allowed the change, and the bypass
   permission was only looked at when the new mode was GOVERNANCE.
2. **Replication request marker.** `X-Minio-Source-Replication-Request`
   tells handlers and object options "a peer replicates this": the write is
   not replicated onwards, SSE-C is not applied to a part, a delete is not
   replicated. `s3APIMiddleware` refuses a request that carries it when the
   caller holds none of `s3:ReplicateObject`, `s3:ReplicateDelete`,
   `s3:ReplicateTags` on its bucket or object
   (`isUnauthorizedReplicationRequest`). The request is refused, not
   stripped: the marker may be a signed header. The replica status
   (`X-Amz-Replication-Status: REPLICA`, which keeps an object from being
   replicated) is the server's to set: it is no longer one of the
   `supportedHeaders` a request's headers, query or an archive entry's PAX
   records put into the metadata; PutObject, CreateMultipartUpload,
   CopyObject and PutObjectExtract set it after checking
   `s3:ReplicateObject`. PAX records named `X-Minio-Source-*` are ignored.
3. **Lookups before the permission check.** GetObjectTagging, HEAD (proxy
   errors) and DeleteObjectTagging read the object, or ask the replication
   target, before they check the caller's permission. A caller who may
   neither do the action without regard to the object's tags nor list the
   bucket now gets `AccessDenied` for a missing key or version
   (`mayLearnObjectAbsence`), as GetObject decides; so does
   PutObjectRetention for a missing bucket, a bucket without object lock
   and a missing key. GetObjectTagging adds `X-Minio-Tagging-Proxied` only
   to an answer the caller may see. DeleteObjectTagging
   checks the signature first, and before it proxies the request to a
   replication target it checks the permission with the target's tags.
4. **Archives.** Listing inside a zip (`X-Minio-Extract`) needs
   `s3:GetObject` on the archive, with its stored tags, as GET inside it
   does. PutObjectExtract checks `s3:PutObjectRetention` and
   `s3:PutObjectLegalHold` for each entry under the entry's key, not once
   for the archive's key.
5. **PutBucketTagging** checks the caller before it looks the bucket up.
6. **POST policy.** A fan-out list (`x-minio-fanout-list`) is a form field
   like any other: the signed policy must name it, and every entry's key
   must meet the policy's `$key` conditions (`checkPostPolicyKey`).
   `checkPostPolicy` checks every condition of the policy, not only the
   known keys and `x-amz-*` (`x-minio-meta-*`, `content-language` were not
   compared). `docs/extensions/fan-out/README.md` describes the policy a
   fan-out form needs.

## Why not the obvious alternative

- Retention: keeping "either permission" and only fixing the empty
  `<Retention/>` case leaves a user with `s3:PutObjectRetention` able to
  shorten any GOVERNANCE retention with one header.
- Replication marker: stripping it for an unauthorized caller breaks the
  request's signature when the client signed it (seen in
  `TestAPIPutObjectSSEReplicationHeaders`); checking it in each of the
  dozen places that read it leaves the next reader unchecked.
- POST fan-out: refusing a list only when `$key` is pinned with `eq` does
  not tell an application's form from `minio-go`'s own, which also pins its
  generated key. Requiring the list in the policy is the rule every other
  form field follows. It changes the contract: `minio-go`'s
  `PutObjectFanOut` does not name the list and is refused.

## Tests

- `TestS3PermissionChecks` (full test server, IAM users): retention E1–E9,
  replication marker W0–W6, lookups C1–C5, archive listing G3, extract
  retention G4b, replica status W7, W8, W10, PutObjectRetention C6, C7.
  Fails on the code before this note in every probe it names (W7–C7 were
  added after an independent review found the replica status open by
  other inputs).
- `TestPostPolicyFanOutSignedList`: list not named, entries outside the
  pinned or prefixed key, entries inside it; conditions on
  `x-minio-meta-*` and `content-language`.
- Updated: the fan-out, quota and retention POST tests sign the list
  (`fanOutPolicyDoc`); the replication header tests expect 403 for a
  regular user who sends the marker.

The full analysis follows with the release.
