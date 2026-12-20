# 196 — An OpenID session is authorized by the policy it was issued with

Date: 2026-12-20.

## Why

Register #4, AIStor A154. Measured on `master` `c15664acd` with Keycloak
26.8.2, claim-based OpenID, one user whose policy claim changed between logins
(`tools/aursu19-phase0/s2/` in the home knowledge base):

- a session issued with `readonly` wrote (PUT 200) once the same user had
  logged in again with `readwrite`;
- a session issued with `readwrite` could no longer write (403) once the user
  had logged in again with `readonly`;
- `TemporaryAccountInfo` and `InfoAccessKey` showed the latest login's policy
  for both sessions.

The server writes the policies it resolved into each session's signed claims
(`claims[iamPolicyClaimNameOpenID()] = policyName` in `assumeRoleWithSSO`) and
also stores them as the mapping of the parent user (`SetTempUser`). The
parent of an OpenID session is a hash of `sub` and `iss`, the same for every
session of a user, so each login overwrites that mapping. `IsAllowedSTS` read
the mapping first and the session's own claim only when there was none.
`AccountInfoHandler` already showed the session's claim.

## What

Decision D1 (a), Alexander 2026-12-15; D24 (the admin API shows the same),
2026-12-20.

1. **`sessionPolicies`** returns the policies a session carries in its policy
   claim. None for sessions by role ARN (they have their own path), LDAP
   sessions, sessions issued without policies (an authorization plugin), and
   access keys: an access key created by a session copies its claims, policy
   claim included (`commonAddServiceAccount`), but carries `sa-policy`.
2. **`IsAllowedSTS`** authorizes a session by those policies when it has them.
   The parent's mapping serves the rest: access keys derived from OpenID
   sessions, which have no token of their own (an access key with an expiry
   is a temporary account and comes here too), TLS sessions, and sessions
   issued before the claim was written.
3. **`TemporaryAccountInfo` and `InfoAccessKey`** show those policies for such
   a session (`storedSessionPolicies`, from the stored session token's
   claims: the cached credentials do not carry them).

The policy of a session is fixed when it is issued, as in AWS STS. A policy
narrowed in the identity provider reaches running sessions only when they
are renewed; this goes into the release text.

## Alternatives rejected

- **A mapping per session (D1 (b)).** One more stored object per login, and
  the claim already holds the same value, signed.
- **Stop writing the parent's mapping.** Access keys derived from OpenID
  sessions need it.
- **Read the IdP's claim again at each request.** The session has no token of
  the IdP to read; that is what renewing does.

## Limits

- **Access keys created by a session still follow the user's latest login**
  (D1 (a)): they have no token of their own.
- **A policy deleted or renamed after the session was issued** is refused, as
  before: the names in the claim must exist.
- **If the policy claim name is changed in the configuration**, sessions
  issued before carry the old name and fall back to the parent's mapping
  until they expire.

## Tests

- `cmd/openid-session-policy_test.go`, `TestOpenIDSessionOwnPolicy` (builds
  on `master` too): a stub provider with `claim_name=policy`. Session 1 with
  `readonly`, then a `readwrite` login, then a `readonly` login: session 1
  stays 403, session 2 stays 200, and both admin calls show each session's
  own policy. An access key and an access key with an expiry created by
  session 1 follow the latest login. On `master` the two session rows and
  the four display rows fail; the access-key rows pass on both.
- Live: `s2.sh` (Keycloak) on `master` and on this branch.
