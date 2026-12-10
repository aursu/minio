# 135 — Identity: OpenID key sets and issuer, userinfo, exp, server-only claims, temporary credentials of removed users

Date: 2026-12-10.

## What

1. **One key set per OpenID provider**
   (`internal/config/identity/openid/jwt.go`). `publicKeys` holds each
   provider's JWKS keys under its role ARN; `Validate` looks the token's
   `kid` up only among the keys of the provider whose role the request
   names. Before, all providers' keys were one map.
2. **Issuer.** The token's `iss` must equal the issuer of the provider's
   discovery document (OpenID Connect Core 3.1.3.7). A discovery issuer
   with `{tenantid}` (Microsoft's multi-tenant endpoints) is matched with
   the token's `tid`; `accounts.google.com` matches
   `https://accounts.google.com`, as Google documents. A provider
   configured without a discovery document has no issuer to compare.
3. **userinfo** (`claim_userinfo=on`). The ID token's issuer and audience
   are checked before userinfo is asked. userinfo must name the ID token's
   subject (`sub`, Core 5.3.4) and never supplies `iss`, `sub`, `aud`,
   `azp`, `exp`, `iat`, `nbf` or `nonce`.
4. **exp.** A token without `exp`, or with one that is not a number, is
   refused. Before, a missing `exp` with `DurationSeconds` gave a session
   of that duration, and without it an internal error.
5. **MinIO's own claim names** (`roleArn`, `parent`, `sa-policy`,
   `sessionPolicy`, `sessionPolicy-extracted`, `accessKey`,
   `tokenRevokeType`, `ldapUser`, `ldapUsername`) are removed from an
   external token's claims before they are signed into the session
   (`cmd/sts-handlers.go`).
6. **Metrics token** (`metricsRequestAuthenticate`, `cmd/jwt.go`). The
   bearer token proves that its sender holds the key's secret; its own
   claims are no longer the credential's. The credential's claims are the
   server's (the session token's, for derived credentials) and the issuer
   that `AuthMiddleware` checks.
7. **Temporary credentials of removed users** (`cmd/iam-store.go`). They
   are kept in `iamSTSAccountsMap`, which `DeleteUser`, `DeleteUsers` and
   `getParentUsers` did not walk. Now deleting a user, and the hourly
   purges of LDAP and OpenID users, remove them, and a parent with
   temporary credentials only is a parent for the purge. The parent's own
   policy mapping stays: it is the administrator's configuration.
8. **Provider without a vendor** (`LookupUser`,
   `internal/config/identity/openid/openid.go`). It is not called: before,
   its nil provider made the hourly purge panic in a goroutine without
   `recover`, which ends the server.
9. **Certificate STS.** The client certificate's common name must stand
   for one policy name: no `,`, `/`, `\`, `..` or control characters. It
   is the session's policy and part of its mapping's path.
10. **Documentation.** `docs/iam/access-management-plugin.md`: with a
    plugin, MinIO does not apply session or service account policies
    itself. `docs/sts/web-identity.md`: `exp` is required; a duration may
    outlast the token (`MINIO_STS_DURATION`, `sts:DurationSeconds`); an
    access key keeps the policy claim it was created with.

## Why not the obvious alternative

- Key set: checking `iss` alone would leave two providers that share an
  issuer (two clients of one identity service) able to use each other's
  roles with any audience the issuer signs; a key set per provider binds
  the signature to the role.
- Purge: deleting the parent's policy mapping as well (one suggestion)
  would undo an administrator's mapping of an LDAP DN when the directory
  is briefly unreachable or the user is re-added; the temporary
  credentials are what outlived the user.
- Certificate CA pool: verification against the system roots plus
  `certs/CAs` is the documented design (`docs/sts/tls.md`); changing it
  would refuse certificates of deployments that rely on it. Who issues a
  certificate decides its name; the server now refuses names that do not
  stand for one policy.
- Session duration: the 365-day upper bound is documented and
  configurable; it is documented now where it matters, not changed.

## Tests

- `TestIdentityProviderChecks`: one server, four OpenID providers served
  inside the test (discovery, JWKS, userinfo): key set and issuer, claim
  names, userinfo of another subject and an audience from userinfo,
  tokens without `exp`, metrics token claims, the parents the purge sees
  and what its delete removes, the purge with a Keycloak provider and
  providers without a vendor. Every row must be OK. On the code before
  this note 17 rows fail. Derived from the probes of the independent
  review of the code scan.
- `TestValidCertificatePolicyName`.
- `internal/config/identity/openid`: the key set tests by role ARN.

The full analysis follows with the release.
