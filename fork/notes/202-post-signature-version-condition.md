# 202 — s3:signatureversion of a POST is the version its form was signed with

Date: 2026-12-21. aursu.20 S13b, pgsty `465358a50`.

## What

`getConditionValues` (`cmd/bucket-policy.go`) sets `s3:signatureversion`
of a POST policy upload from the form it verified (`postFormFieldsKey`):
- a form with a `Signature` field is V2 (`AWS`), the rule
  `doesPolicySignatureMatch` uses to choose the check;
- any other form is V4.

## Why

Every POST counted as `AWS4-HMAC-SHA256`. A `Deny` on
`s3:signatureversion` = `AWS`, the condition AWS documents for refusing
Signature V2, did not stop a V2 form. Measured on aursu.19 (aursu/minio
workspace, S13b phase 0): a user denied `s3:PutObject` with that
condition stored an object through a V2 form (204), while a V2
header-signed PUT was refused (403).

## Tests

- `cmd/s13b_test.go` `TestPostPolicySignatureVersionCondition`: a V2
  form gives `AWS`, a V4 form `AWS4-HMAC-SHA256`.
- **Live:** the V2 form is refused (403), as the header-signed PUT is.
