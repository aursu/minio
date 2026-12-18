# 177 — Unsigned x-minio-* headers and repeated headers are refused

Date: 2026-12-18.

## Why

Note 175 refuses a V4 request with an `x-amz-*` header its signature does
not cover. Two gaps stayed.

**Client `x-minio-*` headers.** They change what a request does as much.
An unsigned `x-minio-force-delete` turned a presigned DELETE of `dir` into
the removal of everything under `dir/`, when the signer may force-delete.
An unsigned `x-minio-source-etag` or `x-minio-source-mtime` set the ETag or
the time of the object a presigned PUT stored.

**A header sent twice.** When a header repeats, the signature covers its
values joined with "," (`getCanonicalHeaders`), and the handlers read the
first value. A signed `x-amz-copy-source: /bucket/report,final.txt`, sent as
two headers `/bucket/report` and `final.txt`, kept its signature and copied
`report`. A signed `X-Amz-Meta-Minio-Snowball-Prefix: in,box` extracted
under `in/`.

Found in the review of the CVE fix on 2026-12-17. No CVE record for them is
known to us.

## What

`checkUnsignedHeaders` (`cmd/signature-v4-utils.go`) also:

- refuses an unsigned client `X-Minio-*` header (`isClientMinIOHeader`).
  `X-Minio-Internal-*` is exempt: the server sets these on the request, and
  some handlers check a request more than once (note 132).
  `containsReservedMetadata` refuses a client's headers with this prefix,
  except the five names in `validSSEReplicationHeaders`, which no handler
  reads from the request;
- refuses an `X-Amz-*` or client `X-Minio-*` header with more than one value
  (`hasSplitHeader`), signed or not, `X-Amz-Content-Sha256` included.

Three kinds of header may repeat, because the server reads all their values
(`isListHeader`):

- `X-Amz-Trailer`: one trailer name per value (`newSignV4ChunkedReader`,
  `newUnsignedV4ChunkedReader`, `hash.GetContentChecksum`). minio-go sends
  one header per trailer;
- `X-Amz-Object-Attributes`: `parseObjectAttributes` splits each value at
  ",";
- user metadata, `X-Amz-Meta-*` and `X-Minio-Meta-*`:
  `extractMetadataFromMime` joins the values. Not `X-Amz-Meta-Snowball-*`
  and `X-Amz-Meta-Minio-*`: these are settings, read by their first value.

The check runs where note 175 put it, on the presigned, the `Authorization`
header and the streaming seed path. Signature V2 is note 179.

## Alternatives rejected

- **A list of dangerous `x-minio-*` headers.** It goes stale with the next
  header.
- **Refuse repeats of signed headers only.** An unsigned repeat is already
  refused by name; the split value attack uses a signed one.

## Limits

- A client that sends an `x-minio-*` header next to a presigned URL without
  signing it, such as `x-minio-extract`, now gets 400.
- A client that sends an `X-Amz-*` header twice gets 400, unless it is one
  of the three kinds above. A split `X-Amz-Trailer` value still names two
  trailers where the signed value named one.

## Tests

- `TestCheckUnsignedHeadersMinIOAndRepeated`
  (`cmd/signature-v4-utils_test.go`): unsigned, empty and empty-first
  values, repeated headers signed and not, the headers that may repeat,
  `X-Minio-Force-Delete`, other prefixes. Two rows of note 175's
  `TestCheckUnsignedHeaders` now expect a refusal: a signed header with a
  second value, and an unsigned `X-Minio-Extract`.
- `TestUnsignedForceDelete` (`cmd/unsigned-amz-headers_test.go`): before the
  change a presigned DELETE with an added `x-minio-force-delete` returned
  204 and the key under the name was gone. A signed header still works.
- `TestUnsignedAmzHeaders`: an added `x-minio-source-etag` on a
  header-signed PUT was stored and is refused, on both backends.
- `TestSignedHeaderValueSplit`: the two split values above, with a signed
  V4 header, a presigned V4 URL and a presigned V2 URL. Before the change
  all six returned 200.
- `TestInternalSSEHeadersIgnored`, `TestStreamingSignedTrailerUpload`,
  `TestObjectLockHeadersOnTaggedObjects`, `TestObjectTaggingSignedAndPresigned`,
  `TestPresignedStreamingMarkerAdded`, `TestPresignedUnsignedSha256Header`
  and `TestSignedRequestIdentityAndHeaders` guard the exemptions and real
  clients; they pass without the change.
