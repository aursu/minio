# 211 — A signed header value is signed as stored

Date: 2026-12-23. aursu.20 S16a (Fable F6, pgsty `fa34cd55c`; D57 (b)).

**Withdrawn by note 237 (2026-12-24), before the aursu.20 tag:** minio-go
signs such values folded, as the server does, so the refusal refused
honest minio-go requests, the server's own replication among them.

## What

`extractSignedHeaders` (`cmd/signature-v4-utils.go`) refuses, with
`SignatureDoesNotMatch`, a request whose signed header value, taken from
the request headers:

- holds a white space character other than the ASCII space (tab, U+00A0,
  U+2003, U+3000, U+0085, anything `unicode.IsSpace` reports), anywhere in
  the value; or
- starts or ends with an ASCII space.

A run of ASCII spaces inside a value is still accepted: the AWS rule folds
it, and AWS SDKs sign it that way. Values taken from the query string (a
presigned request) are not checked: the canonical query string signs them
as sent.

## Why

Signature V4 canonicalizes a signed value with `signV4TrimAll`, which is
`strings.Join(strings.Fields(v), " ")`: it drops and folds every Unicode
white space, while the handlers store the value as sent. Phase 0 on the
published aursu.19 (home repo `workspace/minio-fork/tools/aursu20-phase0/s16/`,
`s16-aursu19.log`): a PUT signed with `x-amz-meta-note: a b` was accepted
again with U+2003 or U+00A0 at an edge or inside, and stored that value.
Whoever holds a signed request, until its date is 15 minutes old, could
change the stored metadata without the secret.

## Alternatives rejected

- **pgsty's scope, edge white space only (D57 (a)):** the substitution
  inside a value (`a`, U+2003, `b`) stays.
- **Canonicalize with ASCII spaces only, as the AWS SDKs do:** a client
  that signs with `strings.Fields` (minio-go) would fail its signature on
  any value with a tab or a non-ASCII space even when nobody changed it,
  and the error would not say why; the refusal is the same answer with a
  smaller change.
- **A dedicated error code:** a client whose canonicalization differs gets
  `SignatureDoesNotMatch` from AWS as well.

## Limits

- A client that sends a tab or a non-ASCII white space inside a signed
  header value is refused, also when nobody changed it. AWS SDKs already
  fail on such values (they fold ASCII spaces only), and non-ASCII metadata
  is normally sent encoded (RFC 2047).
- Go's HTTP server trims ASCII spaces and tabs at the edges of a header
  value before the handler sees it; the edge check matters for values with
  other white space at an edge and for callers that build requests
  directly.
- Signature V2 is not changed: its canonical form keeps the values of the
  `x-amz-*` headers as sent.

## Tests

- `cmd/signature-v4-utils_test.go`, `TestExtractSignedHeadersWhitespace`
  (pgsty's test, extended): ASCII spaces inside, an empty and a non-ASCII
  value pass; edge spaces, tab, U+00A0, U+2003, U+3000, U+0085 are
  refused; a query value keeps its white space.
- `cmd/signature-v4-whitespace_test.go`, `TestSignedHeaderWhitespaceReplay`:
  a PUT signed with `a b` and sent with `a b`, `a  b` (stored), and with
  U+2003, U+00A0 or a tab at an edge or inside (refused, nothing stored).
- On `master` (`de053a30b`) the replay stores every changed value and the
  unit test accepts every refused value.
- Mutations, each caught: the edge check only; the white space check
  only; a tab allowed.
- Live, the branch binary over the aursu.19 image (home repo
  `workspace/minio-fork/tools/aursu20-phase0/s16/s16a-branch.log`).
