# 237 — Signed header values with any white space are accepted again

Date: 2026-12-24. aursu.20 S34, review 19 B1 (Fable 5.2, before the tag);
decision D61. Withdraws note 211.

## What

`extractSignedHeaders` (`cmd/signature-v4-utils.go`) no longer refuses a
signed header value that holds a tab or a non-ASCII white space, or that
starts or ends with white space. `signV4ValueKept` is removed. A signed
value is canonicalized by `signV4TrimAll` as before note 211: every
Unicode white space is dropped at the edges and folded to one space
inside. This is the behaviour of aursu.19.

## Why

minio-go signs a header value with the same rule as the server:
`signV4TrimAll` in minio-go v7.4.1 is also
`strings.Join(strings.Fields(v), " ")`. Every request minio-go signs with a
tab or a non-ASCII space in a header value was therefore refused by note
211, though nobody had changed it. minio-go is the client of
the server's own replication, of batch jobs, of `mc` and of the console.

Review 19 ran it (home repo `workspace/minio-fork/poc-review-19/repl-whitespace/`):
a source aursu.19 accepted an upload with `x-amz-meta-note: a<TAB>b` or
`a<U+3000>b`. Its replication to a target running the release candidate
was refused with `SignatureDoesNotMatch`, and the version stayed `FAILED`.
The same holds for any minio-go client that sends such a value: `mc cp
--attr` (run live, see Tests), batch replication to a remote target, and
any signed header, not only user metadata (`Content-Disposition` with a
full-width space, U+3000, which Japanese file names hold).

Note 211 said such values are normally sent encoded and that AWS SDKs
already fail on them. Both are true, but neither covers minio-go, which
sends them raw and signs them folded.

## Alternatives rejected

- **Exempt replication requests only** (review 19's proposal): `mc cp
  --attr`, batch jobs and console uploads stay refused.
- **Exempt `x-amz-meta-*` only:** `Content-Disposition` with a full-width
  space is still refused.
- **Canonicalize with ASCII spaces only, as AWS SDKs do:** every minio-go
  client fails on such a value, the same breakage in another place.

## Limits

- The case note 211 closed is open again, as in aursu.19: whoever holds a
  signed request, until its date is 15 minutes old, can replay it with the
  white space inside a signed header value changed (an ASCII space for a
  U+2003, a tab added at an edge). The value stored changes only in its
  white space. The object, the action and the caller stay those signed. No
  check can close this without refusing minio-go's own requests.
- AWS SDKs fold ASCII spaces only, so a value with a tab or a non-ASCII
  space they sign still fails its signature, as in aursu.19 and upstream.

## Tests

- `cmd/signature-v4-minio-go_test.go`, `TestSignedHeaderWhitespaceMinioGo`
  (replaces note 211's replay test): PUTs signed by minio-go's own
  `signer.SignV4` with `a b`, `a  b`, a tab, U+00A0, U+2003 and U+3000 at
  the edges and inside are accepted and store the value as sent.
- `cmd/signature-v4-utils_test.go`, `TestExtractSignedHeadersWhitespace`:
  every value note 211 refused is taken as sent; a query value keeps its
  white space.
- On `master` (`1ec29bf72`) both tests fail: every value with a tab or a
  non-ASCII space answers 403 `SignatureDoesNotMatch`.
- Mutations, each caught: a tab refused again; U+3000 refused again.
- Live (home repo `workspace/minio-fork/tools/s34-review-19/repl-whitespace/`),
  source aursu.19, objects with `x-amz-meta-note` `a b`, `a<U+3000>b` and
  `a<TAB>b`, replicated to three targets, and the last two also sent by
  `mc cp --attr` straight to the target: aursu.19 and the branch replicate
  all three (`COMPLETED`, `REPLICA` on the target) and take both direct
  uploads; `master` (`1ec29bf72`) leaves two `FAILED`, refuses both direct
  uploads, and its trace counts 28 `SignatureDoesNotMatch`.
