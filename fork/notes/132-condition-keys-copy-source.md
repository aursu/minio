# 132 — Policy condition values from the request, stored tags, copy and batch source buckets

Date: 2026-12-10.

## What

1. **Condition values from the request** (`getConditionValues`,
   `cmd/bucket-policy.go`): a request contributes condition values only from
   where the server takes the value it acts on:
   - `X-Amz-*` headers, the object-lock ones under their trimmed names as
     before;
   - the query parameters `prefix`, `delimiter` and `max-keys`;
   - the storage class and the tags from the query as well, the header
     taking precedence, as `extractMetadataFromReq` reads them.

   Only the first value of a repeated header or parameter counts: that is
   the one the server acts on. Other headers and query parameters are no
   longer condition values. The policy engine looks a key up in its header
   spelling first, so such a header or parameter could add to or replace a
   value the server sets.
   - ListBuckets, AccountInfo and the speedtest access check set the prefix
     and delimiter they check a whole bucket with in server-only headers
     (`setListConditionValues`). `r.Form` is rebuilt from the URL on every
     authorization, so it cannot carry them.
2. **Tag keys.** Request tags (`RequestObjectTag/<key>`,
   `RequestObjectTagKeys`) come from `X-Amz-Tagging`. Existing tags
   (`ExistingObjectTag/<key>`) come only from the object's stored tags,
   which a handler passes with `setStoredObjectTags` in the internal header
   `X-Minio-Internal-Stored-Object-Tagging`. A client cannot send that
   header: requests carrying `X-Minio-Internal-*` are refused in
   `setRequestLimitMiddleware`. GetObject, HeadObject, GetObjectTagging and
   DeleteObjectTagging pass the stored tags. Handlers that do not load them
   see no existing tags. A key is joined by concatenation, not `pathJoin`,
   so it stays inside its prefix.
3. **Signature age.** The age of a presigned signature reaches
   `s3:signatureAge` in the internal header
   `X-Minio-Internal-Signature-Age`, set by the signature check, instead of
   `x-amz-signature-age`.
4. **POST policy.** Conditions on request tags see the form's `tagging`
   field, which is what the upload stores, not an HTTP header.
5. **Copy source.** CopyObject and UploadPartCopy refuse the meta bucket
   (`.minio.sys`) and the reserved bucket (`minio`) as a source with
   `AllAccessDisabled`, as a request naming them in its URL is refused.
6. **Batch jobs.** Replicate (local side), expire and key rotation refuse a
   reserved or invalid bucket name (`isReservedOrInvalidBucket`). This
   covers `.minio.sys/config`, which the object layer would take as inside
   the meta bucket.

## Tests

- `TestConditionValuesTagKeys`, `TestConditionValuesServerKeys`,
  `TestSetStoredObjectTags`, `TestBatchJobsRefuseReservedBuckets`.
- `TestConditionKeysThroughHandlers`: anonymous GET, HEAD and
  DeleteObjectTagging under a bucket policy (test router).
- `TestCopyFromReservedBuckets`: CopyObject and UploadPartCopy, both
  buckets, plus a control copy through the part handler.
- `TestConditionValuesFromRequest`: a full test server with IAM users. It
  sends requests under user and bucket policies: controls, legitimate uses
  of request and existing tags (keys with `/`, CopyObject, multipart, POST
  policy), and the request inputs listed above. Every answer must match
  the policy.
- `cmd/test-utils_test.go`: the test router can register
  DeleteObjectTagging.
- Mutation check, 22 mutations, one part of the change undone in each,
  all killed.

The full analysis follows with the release.
