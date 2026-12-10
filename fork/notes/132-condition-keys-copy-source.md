# 132 — Tag keys stay inside the tag condition keys; the copy source is checked like a URL bucket

Date: 2026-12-10.

## What

1. **Tag condition keys** (`getConditionValues`, `cmd/bucket-policy.go`):
   a tag key from `X-Amz-Tagging` becomes the condition keys
   `ExistingObjectTag/<key>` and `RequestObjectTag/<key>` by concatenation,
   not `pathJoin`. A tag key is any string; path cleaning could turn it into
   another condition key.
2. **Stored tags only** (`setStoredObjectTags`): GetObject, HeadObject and
   DeleteObjectTagging replace the request's `X-Amz-Tagging` with the
   object's stored tags before authorizing, and remove it when the object
   has none. Before, the header was replaced only when the object had tags.
3. **Copy source** (`CopyObjectHandler`, `CopyObjectPartHandler`): a source
   in the meta bucket (`.minio.sys`) or the reserved bucket (`minio`) is
   refused with `AllAccessDisabled`, as a request naming them in its URL is
   refused by `setRequestValidityMiddleware`. The copy source comes from a
   header, which that check does not read.

## Tests

- `TestConditionValuesTagKeys`, `TestSetStoredObjectTags`.
- `TestConditionKeysThroughHandlers`: anonymous GET, HEAD and
  DeleteObjectTagging under a bucket policy with tag conditions and policy
  variables, with and without the header; stored tags still decide.
- `TestCopyFromReservedBuckets`: CopyObject and UploadPartCopy from both
  buckets refused, nothing written; a control copy from an ordinary bucket
  passes through the part handler.
- `cmd/test-utils_test.go`: the test router can register
  DeleteObjectTagging.
- Mutation check, 9 mutations (each part of the change undone in turn),
  all killed.

The full analysis follows with the release.
