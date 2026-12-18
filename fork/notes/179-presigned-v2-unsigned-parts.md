# 179 — Presigned Signature V2: the request is what the signature covers

Date: 2026-12-17.

## Why

`doesPresignV2SignatureMatch` parses the query itself: it unescapes each
parameter, then takes the last of a repeated name. The handlers use
`r.Form.Get`, which parses first and takes the first. The two can disagree.

**Any user could act as root.** The signature was checked with the last
`AWSAccessKeyId`, and `getReqAccessKeyV2` took the identity from the first.
A user without any policy signed a URL with their own key, put root's access
key in front, and listed a bucket. Only the name of root's key is needed,
not its secret. The same works for any other user's key.

**The holder of a URL could change what it allows.**

- A URL for one `versionId` read another version: the name repeated, or the
  signed one hidden in a value (`x=1%26versionId%3D...`) or in a name
  (`versionId%3D...`). `uploadId`, `partNumber` and the rest of
  `resourceList` behaved the same.
- `X-Amz-Meta-*`, `X-Amz-Tagging`, `X-Amz-Storage-Class`, `X-Minio-Meta-*`
  and `Content-Type` in the query of a PUT were stored, and V2 signs none
  of them there.
- V2 does not sign `x-minio-*` headers. An added `x-minio-force-delete`
  removed everything under the name of the object.
- A parameter that selects another API was not signed when it is missing in
  `resourceList`. `&replication=` turned the deletion of a bucket into that
  of its replication configuration, when the signer may do both.
- V2 signs the first `Content-Type` value only (`getStringToSignV2`), and
  `extractMetadataFromMime` stores all values joined with ",". A second
  header added to a PUT URL signed for `text/plain` stored
  `text/plain,text/html`. With no type signed, an empty first value and
  `text/html` stored `,text/html`. The `Authorization` header had the same
  gap.

Found in the review of note 175. The code is the same in upstream's
`RELEASE.2025-10-15T17-29-55Z`. No CVE record for it is known to us.

## What

After the signature matches, `doesPresignV2SignatureMatch` refuses:

- a query whose `AWSAccessKeyId`, `Signature` or `Expires`, as the handlers
  parse it, is not the one value that was checked;
- a query whose `resourceList` parameters differ between the two ways of
  reading it (`checkQueriesV2`). `doesSignV2Match` does this too;
- an `x-minio-*` header other than the server's `X-Minio-Internal-*`;
- an `x-amz-*`, `x-minio-*` or `Content-Type` query parameter, unless the
  request has the same header with the same value, which is signed. As we
  know botocore, it repeats signed headers in the query this way; its source
  was not read. `X-Amz-Security-Token` passes: only the token of the access
  key is valid;
- a parameter in `unsignedSubresources`, which selects another API;
- more than one `Content-Type` header value, with `ErrUnsignedHeaders`.
  `doesSignV2Match` does this too;
- more than one value of an `x-amz-*` header, in both verifiers
  (`hasSplitHeader`, note 177). `canonicalizedAmzHeadersV2` signs the
  values joined with ",", and the handlers read the first.

`Content-MD5` is signed by its first value too, and needs no rule: its
readers take the first value (`etag.FromContentMD5`,
`validateLengthAndChecksum`) or only ask whether the header is there
(`etag.ContentMD5Requested`).

`resourceList` now has `replication`, as minio-go's list does. A minio-go V2
request for it failed with `SignatureDoesNotMatch` before.

## Alternatives rejected

- **Refuse repeated names only.** It misses the escaped forms.
- **Return the checked key to the handlers.** It fixes the identity and
  leaves `versionId` and the rest open.
- **Remove Signature V2.** Clients still use it.

## Limits

- `Cache-Control`, `Content-Disposition`, `Content-Encoding`,
  `Content-Language` and `Expires` are not signed by V2, as headers or as
  query parameters, and `extractMetadataFromReq` takes them from both. The
  holder of a PUT URL can still set them, except `Expires` in the query,
  which is the expiry of the URL. This was read in the code, not run.
  `If-Match` and `If-None-Match` are not signed by V2 either. The listing
  parameters (`prefix`, `max-keys`, `list-type`, `metadata`) are not
  signed. V4 signs the whole query.
- A presigned V2 URL for an API in `unsignedSubresources`, such as object
  lambda (`lambdaArn`), is refused. V4 is needed.
- A V2 client that sends `?replication` without signing it now gets
  `SignatureDoesNotMatch`.
- Signature V2 in the `Authorization` header still accepted `x-minio-*`
  headers and unsigned query parameters: "such a client holds the key
  itself". Wrong for a captured request, which anyone can replay within the
  15-minute `Date` skew; note 188 applies the same refusals there.
- `x-minio-extract` cannot be used with a presigned V2 URL. V4 is needed.
- A V2 request with two `Content-Type` header values is refused, presigned
  or not. So is one with two values of an `x-amz-*` header, except user
  metadata, `X-Amz-Trailer` and `X-Amz-Object-Attributes`.

## Tests

`cmd/signature-v2-unsigned_test.go`. `TestPresignedV2RepeatedAccessKey`
runs a full server; before the change both forms of the request returned
root's listing. `TestPresignedV2UnsignedParts` covers the rest on both
backends, with unchanged URLs and repeated signed headers as controls.
`TestV2UnsignedSubresource` (named `TestPresignedV2UnsignedSubresource` until note 188) walks the router, so a new route whose
parameter is neither signed nor refused fails it. It lets three kinds of
parameter pass unsigned: those of routes that answer 501, `list-type` and
`metadata`.

`TestPresignedV2UnsignedParts` also runs the `versionId` cases and the
`Content-Type` cases with an `Authorization` header signed by minio-go.
Before the change the two added `Content-Type` values were stored as
above, with both kinds of signature. Without the `checkQueriesV2` call in
`doesSignV2Match` the repeated and the hidden `versionId` returned another
version. `TestSignedV2ReplicationResource` signs `?replication` with
minio-go's `SignV2` and `PreSignV2`; without `replication` in
`resourceList` both fail with `SignatureDoesNotMatch`.

`TestPresignedV2RepeatedAccessKey` has two guards. They were not run
without the change; the code they cover is not part of it
(`getRequestAuthType` fills `r.Form` from the query, `hasMultipleAuth`).
A user without a policy names root's key in a form body of a
presigned PUT and gets 403: the handlers read the query only. A presigned
URL with a V2 or a V4 `Authorization` header is refused as a request with
two kinds of authentication. That request needs a `Date` header, or the
date check refuses it first.
