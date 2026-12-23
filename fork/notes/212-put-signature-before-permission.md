# 212 — A PUT verifies its signature before its permission

Date: 2026-12-23. aursu.20 S16a (Fable F7).

## What

`PutObjectHandler`, `PutObjectExtractHandler` (`cmd/object-handlers.go`)
and `PutObjectPartHandler` (`cmd/object-multipart-handlers.go`) check
`s3:PutObject` with `isPutActionAllowed` after the signature is verified
(`newSignV4ChunkedReader`, `newUnsignedV4ChunkedReader`,
`isReqAuthenticatedV2`, `reqSignatureV4Verify`), not before. The checks
themselves are unchanged.

## Why

These three handlers verify the signature themselves (streaming bodies)
and checked the permission of the claimed access key first. Phase 0 on the
published aursu.19 (home repo `workspace/minio-fork/tools/aursu20-phase0/s16/`,
`s16-aursu19.log`): with a wrong secret, a key with `s3:PutObject` got
`SignatureDoesNotMatch`, a key without it `AccessDenied`. Anyone who knows
an access key learned, per bucket and key name, whether that key may
write there. The other S3 and admin handlers authenticate before they
authorize (`authenticateRequest`, `validateAdminSignature`).

The code is upstream's.

## Alternatives rejected

- **Verify the signature inside `isPutActionAllowed`:** the streaming
  readers verify the seed signature when they are created, so the handlers
  would verify twice or lose their reader.
- **Answer `AccessDenied` for both:** the answer to a wrong secret would
  differ from every other handler's.

## Limits

- Requests refused by both checks now answer `SignatureDoesNotMatch`
  where they answered `AccessDenied`.
- The request info's credential (the audit's `accessKey`) is set by
  `isPutActionAllowed`, so a PUT refused for its signature is audited
  without it, as in the other handlers.

## Tests

- `cmd/put-signature-first_test.go`, `TestPutSignatureBeforePermission`:
  PutObject, PutObjectPart and PutObjectExtract, each signed with V4, V4
  streaming (not the extract) and V2, for `writer` (`s3:PutObject`) and
  `reader` (`s3:GetObject`): a wrong secret answers `SignatureDoesNotMatch`
  for both; the right one `AccessDenied` for `reader`, success for
  `writer`.
- On `master` (`de053a30b`) every `reader, wrong secret` case answers
  `AccessDenied`, in all three handlers and with every signature.
- Mutation, caught: the check before the signature in PutObjectPart.
- Live, the branch binary over the aursu.19 image (home repo
  `workspace/minio-fork/tools/aursu20-phase0/s16/s16a-branch.log`).
