# 178 — Console session and OpenID state keys from the root secret (CVE-2026-113466)

Date: 2026-12-18.

## What

`cmd/common-main.go`: the server gives the embedded console three pieces of
key material, each now `consoleKey(purpose)` = HMAC-SHA256 of the root
secret key over `minio-console-<purpose>` (hex):

- `CONSOLE_PBKDF_SALT` and `CONSOLE_PBKDF_PASSPHRASE`, from which the
  console derives the key that encrypts its session cookie (the session's
  STS credentials);
- the OpenID providers' `HMACSalt`, from which the console derives the key
  that signs the OAuth2 `state`.

All three were the deployment ID (the `state` passphrase is the client ID,
which is public).

## Why

CVE-2026-113466 (public, fixed in relvo-labs/granary since 2026-12-04, #109,
#122). The deployment ID is an identifier, not a secret. In our fork every
multipart upload ID carries it (base64url `<deployment id>.<uuid>`), and so
do event records, admin info, audit and logger webhook headers and S3 Select
errors. Any user who may start a multipart upload in some bucket could
therefore decrypt any leaked console cookie (a proxy log, a HAR file) into
that session's STS credentials, and forge the OpenID `state`.

Exploit `fork/test/exploits/console-session-key/` on the published aursu.17
image: user `viewer`, allowed only to write bucket `low`, read the
deployment ID from an upload ID, decrypted root's console cookie and listed
every bucket with root's session. On the branch the same decryption fails;
the console still accepts the session it issued, and the Keycloak SSO smoke
test passes.

The advisory says every unauthenticated S3 error returns the deployment ID
as `HostId`. In our fork it does not: XML errors carry the per-node hash
`globalLocalNodeNameHex` (`generic-handlers.go`). Checked live (the
exploit's first line). The fix does not depend on it.

The root secret key fits: every node has the same one (sessions keep
working behind a load balancer and across restarts), it is set before the
console starts (`serverMain`), and no client is ever given it.

## Behaviour changes

- Every console session ends at the upgrade: cookies issued under the old
  key no longer decrypt; users log in again.
- Changing the root credentials ends every console session.
- With the public default root credentials (`minioadmin`, only outside the
  release image, which refuses to start without root credentials) the keys
  are as public as the root password itself.

## Alternatives rejected

- **Stop handing out the deployment ID** (upload IDs, `HostId` in S3 Select
  and admin JSON errors, event records). Many places, some formats that
  in-flight uploads depend on, and it would still be an identifier that
  leaks; the key must come from a secret. The JSON and S3 Select `HostId`
  values are left as they are.
- **A random key per process.** Each node and each restart would end every
  session (the console sits behind the same load balancer as S3).
- **A random key stored in the cluster's configuration.** Needs a
  migration and a place readable before the console starts; the root secret
  gives the same properties without new state.
- **Let the operator set `CONSOLE_PBKDF_*`.** The server clears every
  `CONSOLE_` variable before it starts the console (`initConsoleServer`);
  an override would be a new setting, and one more way to set a weak key.

## Tests

- `TestConsoleKeys` (`cmd/console-keys_test.go`): each key is non-empty, not
  the deployment ID, distinct per purpose, the same for the same root
  secret (every node), different for another; `minioConfigToConsoleFeatures`
  sets `CONSOLE_PBKDF_*` to them.
- Exploit before/after (table in its README); Keycloak SSO smoke test on the
  branch image.
- Full `go test ./cmd/` and `golangci-lint`: see the PR.
