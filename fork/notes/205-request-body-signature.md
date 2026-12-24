# 205 — Request bodies are checked against their signature before use

Date: 2026-12-21. aursu.20 S29, review 17b H1 (P1); decision D45 (a): the
class is closed in one change.

## What

Every handler that parses a request body reads it whole, within its
limit, before it parses it, through `readRequestBody`
(`cmd/request-body.go`). Reading to the end lets the payload hash and
`Content-MD5` readers that authentication put over the body compare
their sums, so a body its signature does not cover is refused before the
handler acts. A body over the limit is refused (`EntityTooLarge`), not
cut.

- **Handlers:** DeleteObjects, PutObjectTagging, PutBucketTagging,
  PutObjectRetention, PutObjectLegalHold, PutObjectLockConfiguration,
  PutBucketVersioning, PutBucketLifecycle, PutBucketEncryption,
  PutBucketNotification, PutBucketReplication, PutBucketACL,
  PutObjectACL, SelectObjectContent, PostRestoreObject,
  CompleteMultipartUpload, the CreateBucket location constraint
  (`authenticateRequest`) and the admin heal options.
- **Order:** DeleteObjects authenticates before it reads the body (the
  check moved up from after the decoding; its result is still ignored
  there, as before, so the per-object checks decide). PutObjectTagging
  authenticates first and authorizes after the tags are parsed, as the
  permission needs them (`s3:RequestObjectTag`, note 132); retention and
  legal hold already did this. PostRestoreObject reads the body before it
  looks the object up.
- **V2:** `authenticateRequest` puts a `Content-MD5` check over the body of
  a V2-signed request (`checkContentMD5V2`), as `isReqAuthenticated` does
  for V4.
- **Limits:** the parsers' own limits where the handler had one
  (DeleteObjects `maxBodySize`, object tags 1 MiB, SSE and versioning
  1 MiB, restore 2 MiB, location constraint 3 MiB);
  `maxRequestDocumentSize` (4 MiB) for the documents that had none or a
  smaller one in their parser (lock configuration, retention and legal
  hold 4 KiB, replication 2 MiB, lifecycle, notification, bucket tags,
  ACL, Select, heal); `maxCompleteMultipartUploadSize` (10,000 parts of
  2 KiB, about 20 MiB) for CompleteMultipartUpload.
- After the read, the request body is the verified bytes again. A handler
  that authenticates once more later (DeleteObjects, for every object)
  would otherwise wrap a hash reader that has been read, which
  `hash.NewReader` refuses.

## Why

`hash.Reader` (`internal/hash/reader.go:279`) and `hash.Checker`
(`internal/hash/checker.go:50`) compare their sums only when their source
returns `io.EOF`. Most handlers parsed the body with an XML or JSON
decoder, which stops at the end of its document and never reads to the
end; `ParseObjectLegalHold` read up to a limit and stopped there on a
longer body. Two handlers (DeleteObjects, PutObjectTagging) read the body
before they authenticated at all. And V2 never compared a signed
`Content-MD5` with the body unless a handler asked.

Measured on the published aursu.19 (home repo,
`workspace/minio-fork/tools/aursu20-phase0/s29/`, phase 0 of S29): a
captured header-signed request, replayed with another body of the same
length or with another document followed by 16 KiB of whitespace, was
accepted by every decoder-reading handler: GOVERNANCE signed, COMPLIANCE
stored; a lifecycle rule that expires everything after one day; another
key deleted; another multipart composition. The same held for V2 and
presigned V4 with a signed `Content-MD5`, and a V2 bucket policy replay
stored a wider policy. Review 17b named the two body-first handlers; the
measured class is every handler that does not read to the end, so
reordering alone would have left retention, lifecycle and the others open.

The code is upstream's.

## Alternatives rejected

- **Buffer and check every signed body in the authentication layer**
  (D45 (b)). New handlers would be covered by default, but the layer
  would need one limit for all (DeleteObjects allows about 195 MiB), would
  load the body before authorization, and would have to know which routes
  stream object data.
- **Only the two handlers of the review** (D45 (c)): leaves the class open.
- **Check on `Close`.** `hash.Checker.Close` compares too, but after the
  handler has acted.
- **Make each parser read to the end.** The parsers live in several
  packages (lifecycle, versioning, lock, replication, event, tags in
  minio-go) and some are shared with other callers; one helper at the
  handler is one rule in one place.

## Limits

- A body over a limit, which a parser used to cut and accept when the
  document fitted, is now refused. The limits are those of the parsers or
  wider, far above any document a client sends.
- Presigned V4 URLs carry `UNSIGNED-PAYLOAD`; only a `Content-MD5` the
  client signs covers their body. A presigned URL without it never covered
  the body and still does not.
- Admin bodies read with `io.ReadAll` or `madmin.DecryptData`, bucket
  policy, STS forms and object data were already read to the end and are
  unchanged. Corrected by note 239: the bucket policy and
  `add-canned-policy` were read to their `Content-Length`, which is the
  end only over HTTP/1.1; they now use `readRequestBody`.

## Tests

- `cmd/request-body_test.go`: `TestReadRequestBody` (at the limit, one
  byte over, no body, a payload hash mismatch on a body a decoder would
  stop in, the body readable again after the read);
  `TestCheckContentMD5V2` (no header, malformed header, signed body,
  another body of the same length).
- `cmd/request-body-signature_test.go`: `TestRequestBodySignature`, through
  a real HTTP server, ErasureSD and Erasure: 17 handlers × V4, V2 and
  presigned V4 with `Content-MD5` × a same-length and a padded body. Each
  replay must be refused with a body error and must not take effect; then
  the signed body must succeed (and, for DeleteObjects and
  CompleteMultipartUpload, take effect). V2 is left out for the object-lock
  configuration and restore: minio-go's V2 signer, which the tests use,
  does not sign those subresources. `TestHealRequestBodySignature`: the
  same for the admin heal options.
- **On `master` (`49b703451`)** the same test file fails: 198 replays not
  refused, 98 of them took effect.
- **Mutations**, each caught: the V2 check off; retention parsing the raw
  body again; an over-limit body cut instead of refused.
- **Live**, the phase 0 stand (home repo `s29-live.sh`, 72 cases) on the
  published aursu.19 and on this branch's binary mounted over
  `/usr/bin/minio` of that image:

  | | aursu.19 | branch |
  |---|---|---|
  | replays accepted | 39 of 48 | 0 |
  | replays refused by the body check | 5 (legal hold as `MalformedXML`, "Bad digest") | 44 |
  | refused otherwise (quota, STS; as before) | 4 | 4 |
  | signed bodies succeeding | 24 of 24 | 24 of 24 |

  A first branch build returned `InternalError` for every key of an
  honest DeleteObjects: the per-object authentication tried to wrap the
  hash reader the helper had already read. The live stand found it; the
  Go test then checked only the status, which is 200 for DeleteObjects
  even when every key fails. Fixed by putting the verified bytes back as
  the body; the test now checks the signed body's effect too.
