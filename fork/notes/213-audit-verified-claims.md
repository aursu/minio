# 213 — The audit records the claims authentication verified

Date: 2026-12-23. aursu.20 S16a (Fable F14; D58 (a)).

## What

- `logger.AuditLog` (`internal/logger/audit.go`): when a handler passes no
  claims (`nil`), the entry records the claims of the session token the
  request authenticated with, from the request info's credential
  (`reqInfo.Cred.Claims`, set by `checkKeyValid`): a temporary
  credential's; none for a static key, a service account or a request that
  did not authenticate. A copy is recorded, so the filter keys never touch
  the credential. Claims a handler passes are recorded as passed: the STS
  handlers pass those of the credential they issue.
- `mustGetClaimsFromToken` (`cmd/auth-handler.go`), the claims argument of
  every S3 and admin handler's deferred `AuditLog`, returns `nil`.

## Why

`mustGetClaimsFromToken` parsed the request's `X-Amz-Security-Token` with
the server's key when the handler started, before authentication. An
expiring service account is checked against its own stored token and
ignores the one the request sends. Phase 0 on the published aursu.19
(home repo `workspace/minio-fork/tools/aursu20-phase0/s16/`,
`s16-aursu19.log`): a service account of `s16u1`, sending `s16u2`'s STS
token, was audited with `s16u2`'s `accessKey` and `parent`. On `master`, a
request with a wrong signature is audited with the claims of its token too
(the test below).

## Alternatives rejected

- **Skip the request's token only for service accounts (D58 (b)):** the
  claims would still come from a token nobody verified when the request
  fails authentication.
- **Replace the argument at the 98 call sites:** the same result with a
  diff in every handler; the name `mustGetClaimsFromToken` is kept for
  that reason and its comment says what it returns.
- **Record a service account's claims:** they come from its stored token,
  not from the request, and hold its session policy; the entries of every
  service account request would grow. They are left out, as before.

## Limits

- A request that fails authentication is audited without claims.
- Handlers that authenticate without setting the request info's credential
  (POST policy uploads) record none, as their entry's `accessKey` already
  did.

## Tests

- `internal/logger/audit_test.go`, `TestAuditLogVerifiedClaims`: a
  temporary credential's claims recorded (and filtered on a copy), none
  for a service account, a static key or no credential, passed claims kept.
- `cmd/audit-claims-verified_test.go`, `TestAuditClaimsVerified`, with an
  audit webhook: an expiring service account of `u1` with `u2`'s STS token,
  without a token, `u2`'s STS credential, and with a wrong secret.
- On `master` (`de053a30b`) the service account with `u2`'s token and the
  wrong signature are audited with `u2`'s claims.
- Mutations, each caught: a service account's claims recorded; the
  verified claims over the passed ones; no copy.
- Live, the branch binary over the aursu.19 image (home repo
  `workspace/minio-fork/tools/aursu20-phase0/s16/s16a-branch.log`).
