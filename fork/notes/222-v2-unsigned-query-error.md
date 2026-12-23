# 222 — Signature V2 refusals of unsigned query parameters say so

Date: 2026-12-23. aursu.20 S23 (review 16 backlog item 6).

## What

- `checkUnsignedPartsV2` (`cmd/signature-v2.go`, notes 179, 188) refuses a
  subresource or an `x-amz-*`, `x-minio-*` or `Content-Type` query parameter
  that Signature V2 does not sign with a new code, `ErrUnsignedQueryParamsV2`:
  400 `AccessDenied`, "There were query parameters present in the request
  which Signature Version 2 does not sign; use Signature Version 4." Other
  malformed V2 query strings keep `AuthorizationQueryParametersError`.
- `GetBucketPolicyStatusHandler` answers its authorization and
  initialization errors with a body (`writeErrorResponse`), as a GET does.

## Why

The refusal came as `AuthorizationQueryParametersError`, "Query-string
authentication version 4 requires the X-Amz-Algorithm, ...", for a request
signed with V2 in its header: the client was told about a V4 presigned URL
it never sent. `GET ?policyStatus` answered its errors with headers only, so
the client saw neither code nor message.

## Alternatives rejected

- **Reuse `ErrUnsignedHeaders`:** its text names headers, not the query.

## Limits

- The status stays 400, as for `ErrUnsignedHeaders` and the code it
  replaces; only the code and the text change.

## Tests

- `cmd/signature-v2-unsigned-error_test.go`,
  `TestSignatureV2UnsignedQueryError`: V2-signed `GET ?policyStatus`,
  `GET ?attributes` and an unsigned `x-amz-meta-a` query parameter get the
  new code and text; an anonymous `GET ?policyStatus` gets 403 with an
  `AccessDenied` body.
- `TestV2UnsignedSubresource` expects the new code where it expected
  `ErrInvalidQueryParams` for these parameters.
- On `master` (`e42e2e7dc`): the V4 text, and empty bodies for
  `?policyStatus`.
- Mutations, each caught: the old code for a subresource; for an `x-amz-*`
  parameter; the headers-only error of `?policyStatus`.
