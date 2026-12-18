# 188 — Signature V2 in the Authorization header: the same refusals as presigned

Date: 2026-12-18.

## Why

Note 179 refuses, after a presigned V2 signature has matched, what V2 does not sign and the handlers act on:
- client `x-minio-*` headers;
- a subresource that selects another API but is not in `resourceList` (`unsignedSubresources`);
- `x-amz-*`, `x-minio-*` and `Content-Type` query parameters without the same signed header.

It left a request signed in its `Authorization` header alone: "such a client holds the key itself". That is wrong for a captured request. Whoever sees it (a proxy log, plain HTTP, a debugging dump) can replay it until its `Date` is 15 minutes old and add any of these parts.

Measured on the published aursu.18 image (register #18, raised to P1):
- A user with `readwrite` creates a bucket with Object Lock, `PUT /lockbkt` with `x-amz-bucket-object-lock-enabled`, signed with V2 in the header.
- The same headers, replayed on `PUT /lockbkt?object-lock` with another body, set the bucket's default retention to **COMPLIANCE for 100 years**: 200, and root sees it.
- A subresource that is signed (`?versioning`) gets `SignatureDoesNotMatch`.

On `master` the new tests show the rest:
- a replayed `PUT` with `X-Amz-Meta-*`, `X-Amz-Tagging`, `X-Amz-Storage-Class`, `X-Minio-Meta-*` or `Content-Type` in the query stores them;
- a replayed `DELETE dir` with an added `x-minio-force-delete` removes everything under `dir/`.

No CVE record for it is known to us. The code is upstream's.

## What

`checkUnsignedPartsV2` (`cmd/signature-v2.go`) holds note 179's checks after the signature, and both verifiers call it: `doesPresignV2SignatureMatch` and `doesSignV2Match`. It refuses:
- client `x-minio-*` headers (`ErrUnsignedHeaders`);
- a repeated `x-amz-*` header and a second `Content-Type` value (`ErrUnsignedHeaders`), as before for both;
- `unsignedSubresources` in the query (`ErrInvalidQueryParams`);
- `x-amz-*`, `x-minio-*` and `Content-Type` query parameters unless the request has the same signed header with the same value (`ErrInvalidQueryParams`). `X-Amz-Security-Token` passes.

## Alternatives rejected

- **Sign the subresources: add them to `resourceList`.** minio-go does not sign them, so every minio-go V2 request on them would fail with `SignatureDoesNotMatch`, and they would still be open to replay with another body (V2 does not sign the body).
- **Refuse Signature V2 altogether.** That is D10, a switch in aursu.20. This fix closes the gap for those who keep V2 on.
- **Shorter `Date` skew for V2.** It narrows the window, it does not close it.

## Limits

- A V2 client that sends an `x-minio-*` header (for example `x-minio-extract`) or calls an API in `unsignedSubresources` with the `Authorization` header now gets 400. Such a client needs Signature V4, as presigned V2 already does since note 179.
- V2 still does not sign the body: a captured `PUT` can be replayed with other data to the same key within the skew. Only Signature V4 with a payload hash, or TLS, prevents that.

## Tests

- `TestPresignedV2UnsignedParts` (`cmd/signature-v2-unsigned_test.go`) runs the query-parameter and `x-minio-force-delete` cases with both signers, presigned and header. On `master` every header case fails: the PUT stores the parameter (200), and the DELETE removes `dir/child` (204).
- `TestV2UnsignedSubresource`, renamed from `TestPresignedV2UnsignedSubresource`, walks the router with both signers. On `master` the header signer accepts every subresource in `unsignedSubresources`.
- Live: the replay above (home KB `tools/aursu19-phase0/r1/`), on the aursu.18 image and on this branch's image.
