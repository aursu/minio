# 203 — Signature V2 can be switched off

Date: 2026-12-21. aursu.20 S13b, D10, D41 (a).

## What

The `api` setting `signature_v2` (`on` by default; environment
`MINIO_API_SIGNATURE_V2`, which wins over the config key) decides
whether requests signed with Signature V2 are accepted. It is set with
`mc admin config set <alias> api signature_v2=off` and applies without a
restart.

With `off`, every V2 path answers 400 `InvalidRequest`, "The
authorization mechanism you have provided is not supported. Please use
AWS4-HMAC-SHA256." (AWS's answer):
- the `Authorization` header (`getReqAccessKeyV2`);
- presigned URLs (`doesPresignV2SignatureMatch`);
- POST forms (`doesPolicySignatureV2Match`).

Signature V4 is not affected. An invalid value is a configuration error.
The release text announces that a later release makes `off` the
default.

## Why

Notes 177, 179 and 188 closed the V2 holes measured since aursu.18, but
V2 signs less than V4 (no payload hash, fewer headers) and AWS deprecated
it. A deployment whose clients do not use V2 can now refuse it, and the
announced default prepares the others (D10).

## Alternatives rejected

- **Only an environment variable** (D41 (b)). It needs a restart and is
  not visible in `mc admin config get api`, unlike the other `api`
  settings.
- **Default `off` now.** Clients that sign V2 (`mc --api S3v2`, old SDKs)
  would fail on upgrade without warning.

## Tests

- `internal/config/api/api_test.go` `TestLookupConfigSignatureV2`:
  - the default is on;
  - the key and the variable each switch it, the variable winning;
  - an invalid value is an error.
- `cmd/s13b_test.go` `TestSignatureV2Switch`:
  - on: V2 header, presigned and POST are accepted;
  - off: each is refused with the AWS text and nothing is written;
  - V4 still works.
- **Live:** `mc admin config set api signature_v2=off` on a running
  server; V2 PUT, presigned GET and POST form give 400 `InvalidRequest`,
  V4 PUT 200.
