# 132 — Policy condition values from the request, stored tags, copy and batch source buckets

Date: 2026-12-10.

## What

1. **Condition values from the request** (`getConditionValues`,
   `cmd/bucket-policy.go`): a request contributes condition values only from
   where the server takes the value it acts on:
   - `X-Amz-*` headers; the object-lock ones under lower-case trimmed names
     (`object-lock-mode`, …), so that the values a handler takes from the
     request body replace them;
   - the query parameters `prefix`, `delimiter` and `max-keys`;
   - values the handler itself passes in server-only headers (below).

   Only the first value of a repeated header or parameter counts: that is
   the one the server acts on. Other headers and query parameters are no
   longer condition values. The policy engine looks a key up in its header
   spelling first, so such a header or parameter could add to or replace a
   value the server sets.
   - ListBuckets, AccountInfo and the speedtest access check set the prefix
     and delimiter they check a whole bucket with in server-only headers
     (`setListConditionValues`). `r.Form` is rebuilt from the URL on every
     authorization, so it cannot carry them. (For the speedtest check this
     changes nothing a policy can express: `s3:prefix` and `s3:delimiter`
     are refused for `s3:GetObject` and `s3:PutObject`.)
2. **Server-only headers.** A client cannot send `X-Minio-Internal-*`:
   such requests are refused in `setRequestLimitMiddleware`. Handlers set
   them after that, and never change the client's own `X-Amz-*` headers,
   which may be signed:
   - `Stored-Object-Tagging`: the object's stored tags
     (`setStoredObjectTags`, `loadStoredObjectTags`);
   - `Request-Tagging`, `Request-Storage-Class`: the tags and the class the
     request stores (`setUploadSettings`, PutObjectTagging, CopyObject,
     PutObjectExtract);
   - `Request-Version-Id`: a copy source's version (`checkCopySourceAuth`);
   - `Request-Legal-Hold`: the status from a PutObjectLegalHold body;
   - `Signature-Age`, `List-Prefix`, `List-Delimiter`.
3. **Tags and storage class an upload stores.** PutObject and
   CreateMultipartUpload take each from the header when the header is
   present, even empty, and otherwise from the query parameter in any
   spelling (`extractMetadataFromReq`). `setUploadSettings` passes that
   value to the check; the check no longer reads the query itself. A
   setting given more than once (a repeated header or parameter, a
   parameter in two spellings) is refused with `InvalidArgument`: the
   upload and the check could each take another one. The value is
   validated whatever its source.
   - CopyObject: the class as above; request tags are the header's only
     with tagging directive `REPLACE`, which is when the copy stores them.
     With metadata directive `REPLACE` the copy no longer stores the
     request's tagging metadata under tagging directive `COPY`.
   - PutObjectExtract: each entry is checked with the tags and class of
     its PAX records (`minio.metadata.*`), the ones it is stored with, on a
     copy of the request (entries are checked from parallel goroutines that
     read the request's headers). PAX tags and class are validated.
4. **Existing tags.** `ExistingObjectTag/<key>` comes only from the
   object's stored tags. GetObject, HeadObject, GetObjectTagging and
   DeleteObjectTagging pass them as before. Select, GetObjectAttributes,
   the source of CopyObject and UploadPartCopy, GET and HEAD inside a zip
   (the archive's tags), listing with `metadata=true` (each object's or
   version's tags), PutObjectTagging and GetObjectLambda now load them
   before their checks. An object that cannot be read gives none; the
   handler's own read reports the error after its checks, as before. A
   key is joined by concatenation, not `pathJoin`, so it stays inside its
   prefix.
5. **Object lock.** PutObjectRetention already set mode and date from the
   body; with the header values under the same names, the body's win.
   PutObjectLegalHold checks the signature first and the permission after
   reading the body, with the status it sets.
6. **Signature age.** The age of a presigned signature reaches
   `s3:signatureAge` through the server-only header set by the signature
   check. The upload handlers check the policy before they verify the
   signature; for a presigned request the age is then taken from its
   `X-Amz-Date`, which the signature covers.
7. **POST policy.** The upload's `x-amz-*` condition values are its form
   fields (passed in the request context), not the HTTP headers of the
   POST; request tags are the form's `tagging` field.
8. **Copy source.** CopyObject and UploadPartCopy refuse the meta bucket
   (`.minio.sys`) and the reserved bucket (`minio`) as a source with
   `AllAccessDisabled`. The source is checked with its own version and
   tags; the destination's `versionId` no longer stands in for the source's.
9. **Batch jobs.** Replicate (local side), expire and key rotation refuse a
   reserved or invalid bucket name (`isReservedOrInvalidBucket`). This
   covers `.minio.sys/config`, which the object layer would take as inside
   the meta bucket.

## Tests

- `TestConditionValuesTagKeys`, `TestConditionValuesServerKeys`,
  `TestSetStoredObjectTags`, `TestBatchJobsRefuseReservedBuckets` (also
  names that only the bucket name check refuses).
- `TestConditionKeysThroughHandlers`: anonymous GET, HEAD and
  DeleteObjectTagging under a bucket policy (test router).
- `TestCopyFromReservedBuckets`: CopyObject and UploadPartCopy, both
  buckets, plus a control copy through the part handler.
- `TestConditionValuesFromRequest`: a full test server with IAM users;
  controls, legitimate uses of request and existing tags, the request
  inputs of item 1, whole-bucket listing checks under `s3:prefix` and
  `s3:delimiter` conditions. It starts the batch job pool without the
  background goroutine `newBatchJobPool` starts, which outlived the test.
- `TestUploadSettingsConditionValues`: item 3; every request also checks
  what was stored.
- `TestConditionValuesFromStoredStateAndBody`: items 4–8.
- `cmd/test-utils_test.go`: the test router can register
  DeleteObjectTagging.
- Mutation check of the changes: see the PR.

The full analysis follows with the release.
