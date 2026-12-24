# 239 — Policy bodies are checked against their signature over HTTP/2 too

Date: 2026-12-24. aursu.20 S34, review 19 B3 (Fable 5.2, before the tag);
decision D61. Corrects note 205.

## What

`PutBucketPolicyHandler` (`cmd/bucket-policy-handlers.go`) and
`AddCannedPolicy` (`cmd/admin-handlers-users.go`, `mc admin policy create`)
read the policy with `readRequestBody(r, maxBucketPolicySize)` instead of
`io.ReadAll(io.LimitReader(r.Body, r.ContentLength))`. The size checks
before the read are unchanged.

## Why

Authentication puts readers over the body that compare the signed payload
hash (and a `Content-MD5`) when the body reaches `io.EOF`. A read of
exactly `Content-Length` bytes through `io.LimitReader` stops when its
count is spent and never asks the body for the `io.EOF`. Over HTTP/1.1,
Go's server returns `io.EOF` with the last bytes, so the sums were
compared anyway. Over HTTP/2 it returns `io.EOF` in a separate read that
never came, and a body other than the signed one was stored.

Review 19 ran it over TLS with HTTP/2
(home repo `workspace/minio-fork/poc-review-19/h2-body-hash/`):
`PutBucketPolicy` signed for a policy that allows `s3:GetBucketLocation`
stored one that allows anonymous `s3:GetObject`. `add-canned-policy`
signed for `s3:GetBucketLocation` stored `admin:*` and `s3:*`. Over
HTTP/1.1 both were refused. Whoever holds such a signed request, until its
date is 15 minutes old, could store another policy without the secret.

Note 205 said the bucket policy was "already read to the end". It was
read to its `Content-Length`, which is the end only over HTTP/1.1.
`readRequestBody` reads past the count to `io.EOF`, so both protocols
compare.

## Alternatives rejected

- **Make the hash readers compare when the declared length is reached,
  before `io.EOF`:** it changes `internal/hash`, which every object upload
  goes through, to close two handlers.

## Limits

- The admin handlers that read with
  `madmin.DecryptData(…, io.LimitReader(r.Body, r.ContentLength))` still
  stop at `Content-Length`, so their payload hash is not compared over
  HTTP/2 either. Their body is sealed with the caller's secret key
  (authenticated encryption), so it cannot be replaced without that
  secret; they are unchanged.

## Tests

- `cmd/policy-body-hash_test.go`: `TestPutBucketPolicyBodyHash` and
  `TestAddCannedPolicyBodyHash`. The test body returns its last bytes and
  `io.EOF` in separate reads, as an HTTP/2 body does. A policy other than
  the signed one is refused and nothing is stored; the signed policy is
  stored.
- On `master` (`1ec29bf72`) both store the other policy (204 and 200).
- `cmd/bucket-policy-handlers_test.go`, `TestPutBucketPolicyHandler`: the
  V2 request of each case reused the reader the V4 request had read to its
  end, so it signed the `Content-MD5` of an empty body and sent the
  policy. Test 1 now failed on that mismatch; the reader is rewound before
  the V2 request.
- Mutations, each caught: either handler back on `io.LimitReader`.
- Live (home repo `workspace/minio-fork/tools/s34-review-19/h2-body-hash/`),
  the branch binary on the aursu.19 image over TLS: with HTTP/1.1, with
  HTTP/2 offered and with HTTP/2 only, a policy other than the signed one
  is refused (400, `XAmzContentSHA256Mismatch` for `add-canned-policy`)
  and nothing is stored; the signed policy is stored. On aursu.19 and
  `master` HTTP/2 stored the other policy (review 19).
