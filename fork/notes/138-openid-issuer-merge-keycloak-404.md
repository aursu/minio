# 138 — OpenID: named providers keep their own issuer; a Keycloak 404 on a wrong admin URL removes nobody

Date: 2026-12-11. Findings C1 and C2 of the independent review of
aursu.14 (all changes since aursu.13).

## What

1. **`Config.Merge`** (`internal/config/config.go`) fills a key missing
   from a stored target with the built-in default (`DefaultKVS`), no longer
   with `cp[subSys][Default]`.
2. **Keycloak user lookup** (`internal/config/identity/openid/provider/keycloak.go`):
   on 404 for a user, the provider asks the realm's user list once
   (`{admin_url}/realms/{realm}/users?max=1`). Only a 200 there means the
   user was removed; any other answer is an error, which the hourly purge
   logs and skips.
3. The help text and `docs/sts/web-identity.md` give the Keycloak 17+
   admin URL (`/admin/`) as the example, the old `/auth/admin/` as the
   pre-17 form.

## Why

1. `Merge` starts from `New()`, where `cp[subSys][Default]` holds the
   built-in defaults, but it replaces that entry with the stored default
   target when the loop reaches it. Targets come in map order, so a named
   target visited afterwards took any missing key from the stored default
   target. That was harmless while every stored target carried every key;
   note 135 stopped storing an empty `issuer`, so a named provider without
   `issuer` took the default provider's `issuer` and refused its own tokens
   (measured 29 of 30 starts; after a later configuration write the wrong
   value was stored, 15 of 15).
2. A wrong `keycloak_admin_url` or `keycloak_realm` answers 404 for every
   user, and 404 meant "user removed": the purge removed the credentials of
   every OpenID user it looked up, silently. Keycloak 26 answers 404 to the
   `/auth/admin/` example of the docs. aursu.13 removed access keys this
   way; with note 135 the purge also sees temporary credentials, so every
   session went too.

## Why not the obvious alternative

- C1: storing the empty `issuer` again would hide the `Merge` defect and
  bring back the problem note 135 fixed (earlier releases refuse the key).
  Copying `cp[subSys][Default]` before the loop would also work, but
  `DefaultKVS` is what `New()` puts there, so reading it directly is the
  smaller change and also covers the renamed-subsystem branch.
- C2: probing `GET /realms/{realm}` needs the `view-realm` role or a
  narrower representation depending on the Keycloak version; the user
  list needs the `query-users` role, which the `view-users` role the
  lookup already requires includes. Refusing every 404 would stop the
  purge for real removals.

## Rollback to aursu.13 (C3)

aursu.13 refuses an OpenID configuration that carries `issuer`. Before a
rollback, `mc admin config set ALIAS identity_openid[:NAME] issuer=` on
aursu.14 clears it; the empty value is not stored (note 135), so aursu.13
accepts the configuration. Release text.

## Tests

- `TestMergeFillsFromBuiltInDefaults` (`internal/config`): stored default
  target with `issuer`, two named targets without, 200 merges: named
  targets get the empty default. Fails with item 1 reverted.
- `TestKeycloakLookupUserNotFound` (`provider`): 404 for the user with the
  realm list answering 200 (user removed), 404 (wrong URL or realm) and
  403 (no permission): only the first counts as removed. Fails with item 2
  reverted.
- `TestClearedOpenIDIssuerIsNotStored` (`cmd`): `issuer=` after a set
  issuer leaves no key; an earlier release's key check accepts it.
- `TestIdentityPurgeAndIssuer`: its fake Keycloak now answers the realm's
  user list.
- On the build host, `golang:1.27.5`: `go vet`, golangci-lint v2.15.0
  (`./internal/config/... ./cmd/...`): 0 issues; `go test -race ./cmd/
  ./internal/config/...`.
