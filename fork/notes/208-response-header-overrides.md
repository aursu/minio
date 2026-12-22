# 208 — Only a signed GET or HEAD chooses its response headers

Date: 2026-12-22. aursu.20 S15a (T0, pgsty `eda8ed47f`); D51 (a).

## What

- **An anonymous GET or HEAD with a `response-*` parameter** (the six of
  `supportedHeadGetReqParams`: `-content-type`, `-content-disposition`,
  `-content-encoding`, `-content-language`, `-cache-control`, `-expires`)
  is refused with 400 `InvalidRequest`, "Request specific response headers
  cannot be used for anonymous GET requests.", as on AWS. A new error code,
  `ErrAnonymousResponseHeaders`; `checkAnonymousRespHeaders` runs right
  after authentication in the GET and HEAD handlers and their ZIP-entry
  variants (`cmd/object-handlers.go`, `cmd/s3-zip-handlers.go`).
- **The names match exactly.** `setHeadGetRespHeaders` no longer lowers the
  parameter's case, so only the names Signature V2 signs set a header.
- `cmd/apierrorcode_string.go` is regenerated with stringer from x/tools
  v0.53.0 (note 05).

## Why

Phase 0 on the published aursu.19 (home repo
`workspace/minio-fork/tools/aursu20-phase0/s15/`, `s15a-aursu19.log`), a
public `text/plain` object:

- anonymous GET and HEAD with `response-content-type=text/html&response-content-disposition=inline`
  answered `text/html`, `inline`: anyone can make user content render as
  HTML from the S3 endpoint's origin;
- a presigned V2 link plus `Response-Content-Type=text/html` answered
  `text/html`: Signature V2 signs the lower-case names only
  (`checkQueriesV2`, note 179), and the handler matched any case, so the
  link's holder changed what its signer chose.

The code is upstream's.

## Alternatives rejected

- **D51 (b), ignore the parameters on anonymous reads** (pgsty): the client
  cannot tell they did nothing; AWS refuses.
- **Refuse other-case names too:** they are not S3 parameters; like any
  unknown parameter they are ignored.

## Limits

- An anonymous client that sent `response-*` and ignored the header it got
  now receives 400.
- Presigned V4 and requests signed in the header keep the overrides: the
  signature covers the query.

## Tests

- `cmd/object-handlers-resp-headers_test.go`, `TestResponseHeaderOverrides`,
  ErasureSD and Erasure, a public bucket: anonymous GET (control), anonymous
  GET and HEAD with the parameter, the same on a ZIP entry, anonymous GET
  with another case, presigned V4 and V2 with the parameter signed,
  presigned V2 plus another case.
- On `master` (`f990eb89a`) 6 of the 9 fail on each instance.
- Mutations, each caught: the anonymous check off; any-case matching
  restored.
- Live, the branch binary over the aursu.19 image (home repo
  `workspace/minio-fork/tools/aursu20-phase0/s15/s15a-branch.log`):
  anonymous GET and HEAD with `response-content-type` get 400; presigned V2
  plus `Response-Content-Type` answers `text/plain`; presigned V4 with the
  parameter signed still answers `text/html`. aursu.19: `text/html` in all
  three attacking cases.
