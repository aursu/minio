# 178 — POST policy uploads take no option from the query or the headers

Date: 2026-12-17.

## Why

A POST policy signs the form. `PostPolicyBucketHandler` built its options
with `putOptsFromReq`, which reads the `versionId` of the URL query and the
`X-Minio-Source-*` headers. The policy covers neither.

The holder of a valid form could add `?versionId=` with the ID of an
existing version of the form's key. The upload then replaced that version in
place and dropped its retention, under COMPLIANCE mode too. The POST
handler does not look at the existing version. The headers set the stored
ETag and modification time.

Two smaller places read the wrong source too. The conditions of the
signer's IAM policy saw `versionId`, `prefix`, `delimiter` and `max-keys`
from the query. The check for two kinds of encryption read the HTTP headers,
so a form with both was not refused.

Found in the review of note 175. No CVE record for it is known to us.

## What

The handler calls `putOpts` with no version ID and no headers. A POST writes
a new version in a versioned bucket; a key that ends in "/" has only the
null version, as before.
`getConditionValues` takes no value from the query of a POST upload, and the
encryption check reads the form.

Encryption does not change: the handler takes it from the form, and
`putObject` does not read `opts.ServerSideEncryption`.

## Alternatives rejected

- **Pass the form fields instead of the headers.** Fields such as
  `x-minio-source-mtime`, ignored today, would start to work.
- **Check the lock of the named version, as PUT does.** The form's signer
  never allowed choosing a version, locked or not.

## Limits

A client that relied on `?versionId=` or on `X-Minio-Source-*` headers with
a POST upload now gets a new version with the current time. S3 documents
neither for POST.

One read of the HTTP headers stays: `crypto.S3KMS.IsRequested(r.Header)` at
the start of the handler answers 501. A header can only fail the sender's own
request there; it sets nothing.

## Tests

`TestPostPolicyIgnoresQueryAndHeaders` (`cmd/post-policy-options_test.go`),
on both backends, posts to a key with a version under COMPLIANCE, with that
version's ID in the query and both headers set. Before the change the locked
version held the posted data and no lock, and the forged ETag and time were
stored. `TestPostPolicyConditionsIgnoreQuery` and
`TestPostPolicyRefusesTwoEncryptions` cover the two smaller places; both
failed before the change. The second one sends SSE-C with SSE-S3 and SSE-C
with SSE-KMS.

`TestPostPolicyVersionIDCondition` gives a user `s3:PutObject` only when
`s3:versionid` equals one ID. A POST with that ID in the query returned 204
before the change and returns 403 now. A user without the condition is the
control. A `Deny` on the same key is not tested: it reads the same value.

`TestPostPolicyEncryptionAndChecksum` guards what must still work; it
passes without the change. The bucket's default encryption applies to a
POST and the object reads back. A CRC32 in the form is stored and returned,
and a wrong one is refused with nothing written.
`TestPostPolicyDefaultRetention` and `TestPostPolicyFanOut` cover default
retention and fan-out.
