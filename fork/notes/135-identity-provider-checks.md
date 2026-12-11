# 135 — Identity: OpenID key sets and issuer, userinfo, exp, server-only claims, temporary credentials of removed users

Date: 2026-12-10.

## What

1. **One key set per OpenID provider**
   (`internal/config/identity/openid/jwt.go`). `publicKeys` holds each
   provider's JWKS keys under its role ARN; `Validate` looks the token's
   `kid` up only among the keys of the provider whose role the request
   names. Before, all providers' keys were one map.
2. **Issuer.** The token's `iss` must equal the issuer of the provider's
   discovery document (OpenID Connect Core 3.1.3.7), or one of the
   provider's new `issuer` setting (comma-separated; for tokens issued
   under another host name, or Entra ID v1.0 tokens with a v2.0 document).
   An issuer with `{tenantid}` (Microsoft's multi-tenant endpoints) is
   matched with the token's `tid`; `accounts.google.com` matches
   `https://accounts.google.com`, as Google documents; a trailing slash is
   ignored. The refusal names the token's and the provider's issuers. A
   provider configured without a discovery document or setting has no
   issuer to compare. An empty `issuer` is not written to the stored
   configuration (`withoutEmptyOpenIDIssuer` in `cmd/config.go`): earlier
   releases do not know the key and refuse the whole OpenID configuration
   that carries it, so storing it would break a rollback or a cluster of
   mixed versions. Removing the key from the defaults instead would make
   `mc admin config set ... issuer=...` refuse the key.
3. **userinfo** (`claim_userinfo=on`). The ID token's issuer and audience
   are checked before userinfo is asked. userinfo must name the ID token's
   subject (`sub`, Core 5.3.4) and never supplies `iss`, `sub`, `aud`,
   `azp`, `exp`, `iat`, `nbf` or `nonce`.
4. **exp.** A token without `exp`, with one that is not a number, or with
   `exp` 0 (which the JWT library reads as "no expiry"), is refused. Before, a missing `exp` with `DurationSeconds` gave a session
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
   temporary credentials only is a parent for the purge (the user listing,
   which uses the same walk, keeps listing parents of access keys only:
   `getParentUsers(…, withTemp)`). The parent's own
   policy mapping stays: it is the administrator's configuration. The
   OpenID purge asks the provider only about parents that are OpenID
   subjects (the hash of the session's `sub` and `iss`), and
   `DeleteUsers`, which only the purges call, never deletes an internal
   user. Before, an internal user with an access key was asked about at a
   Keycloak provider and deleted on its 404 (an independent review found
   that the first version of this change extended that to internal users
   with temporary credentials).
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
- `TestIdentityPurgeAndIssuer`: the purge with a claim-based Keycloak
  provider next to internal users with temporary credentials, an access
  key or neither; the issuer setting (another host name, Entra v1.0 with a
  v2.0 document, a trailing slash); `exp` 0; session policies; metrics
  claims; a deleted user's temporary credentials. Every row must be OK.
- `TestValidCertificatePolicyName`.
- `TestStoredConfigOmitsEmptyOpenIDIssuer`: the stored configuration has
  no empty `issuer`, an earlier release's key check accepts it, a set
  issuer is kept, the live configuration is not changed.
- `internal/config/identity/openid`: the key set tests by role ARN.

The full analysis follows with the release.
