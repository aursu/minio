# 185 — Console session and SSO state keys derive from the root credentials

Date: 2026-12-18. CVE-2026-113466.

## Why

The Console encrypts its session cookie under
`pbkdf2(CONSOLE_PBKDF_PASSPHRASE, CONSOLE_PBKDF_SALT)` (console
`pkg/auth/token.go`). It signs the OAuth `state` of an SSO login with
`pbkdf2(HMACPassphrase, HMACSalt)` (console `pkg/auth/idp/oauth2/config.go`).

The server set both session inputs to the deployment ID. The state key used
the client ID and the deployment ID. Both values are public: the authorize
redirect carries the client ID, and the deployment ID reaches every user
who may start a multipart upload (the upload ID is base64url of
`<deployment id>.<uuid>`), as well as admin JSON errors, S3 Select errors,
event records and admin info. In this fork an anonymous S3 XML error does
**not** carry it: its `HostId` is a per-node hash (checked live on aursu.17,
2026-12-18), unlike the public advisory's description of upstream.

So anyone who received one error response could do three things:

- decrypt a captured Console cookie into the STS credentials it holds;
- forge session cookies;
- forge SSO state, which allows login CSRF.

On a clean copy of `ce366f3d1`, a token encrypted by the server opened with
passphrase = salt = deployment ID.

## What

`cmd/console-keys.go` derives the keys. `cmd/common-main.go` hands them to
the Console.

- **Master key.** `Argon2id(rootAccessKey || 0x00 || rootSecretKey, salt =
  "minio-console-v1|" + deploymentID, t=3, m=64 MiB, p=4, 32 bytes)`. It is
  computed once per process and cached under a hash of its inputs. It is
  never computed inside the Console's per-request key functions. About 40 ms
  on the build host.
- **Session.** `CONSOLE_PBKDF_PASSPHRASE` and `CONSOLE_PBKDF_SALT` are hex
  HKDF-SHA256 outputs of the master key. The salt is the deployment ID, and
  each value has its own versioned `info` string.
- **SSO state.** Each provider's `HMACPassphrase` is
  `HKDF-SHA256(master || clientSecret, salt = deploymentID, info =
  "minio-console-sso-state-v1|" + provider + "|" + clientID)`. Provider and
  client ID are length-prefixed. `HMACSalt` stays the deployment ID.
  Startup and the late OpenID refresh (note 111, `cmd/iam.go`) both go
  through `buildOpenIDConsoleConfig`.
- **Failures.** A derivation error never falls back to public inputs.
  - At startup, the Console does not start and the server stops, as for
    any other Console init error.
  - At the late refresh, the previous provider set stays and the server logs
    the failure without key material.
- **Restart.** `restartProcess` (`cmd/service.go`) passes the environment
  without `CONSOLE_PBKDF_PASSPHRASE` and `CONSOLE_PBKDF_SALT`. The new
  process derives them again.
- **Default credentials.** The startup warning no longer prints the
  credentials. It adds that Console sessions can be forged while the
  default credentials are in use. The Console stays on (design choice of
  #251).

## Effect on deployments

- Sessions work on every node of a deployment, because all nodes share the
  root credentials and the deployment ID.
- Two deployments with the same root credentials get different keys.
- Rotating the root credentials ends every session and every pending SSO
  login.
- Sessions issued before the upgrade are refused. Users sign in again.
- During a rolling restart, old and new nodes derive different keys.
  Restart all nodes, then sign in.

## Alternatives rejected

The choice was weighed by the author of #251; the reasons are below.
Hans's #247 derived the keys with HMAC-SHA256 from the root secret, the
first alternative here; it was closed for this reason.

- **Plain HKDF over the root password.** The SSO page gives anonymous
  visitors an HMAC under the state key. Without stretching, that is a fast
  offline test of root password guesses, and nobody without an account has
  one today.
- **A dedicated secret, Console off without it.** Every deployment and the
  Helm chart would need a new secret before the Console works again. The
  choice was to keep the Console on.
- **A KMS MAC when a KMS exists.** That is a second key source and a second
  failure mode. Deterministic MAC across KMS backends is unverified.
- **A random secret stored in `.minio.sys`.** That is new persisted state
  with a first-boot race.

## Limits

- **Default credentials.** With `minioadmin`, the derived keys are public
  again. The startup warning says so.
- **Logged-in users.** They can already test root password guesses offline:
  STS session tokens are HS512 JWTs keyed with the root secret
  (`cmd/sts-handlers.go`, `getTokenSigningKey`). That is unchanged and
  upstream behaviour. A weak root password stays weak.
- **Public OpenID clients.** A client without a secret leaves anonymous
  visitors an Argon2id-priced test of root password guesses through the SSO
  state.
- **Config validation.** The Console reads `CONSOLE_PBKDF_*` through
  `minio/pkg` `env.Get`, which returns defaults while `validateConfig` has
  env lookups switched off (`cmd/config-current.go`). Token operations in
  that window fail. This is unchanged from before the fix, and the fix
  would belong in the console module.
- **Process environment.** Derived values, never the root secret, sit in
  the process environment, readable by the same user through
  `/proc/<pid>/environ`.

## Tests

`cmd/console-security_test.go`, `go test ./cmd -run
'TestConsole|TestBuildOpenID|TestOpenIDInitializedInBackground'`:

- legacy keys refused;
- round trip after a cold restart and on a second node;
- separation by deployment ID and by root credentials;
- empty inputs refused;
- inherited `CONSOLE_PBKDF_*` overwritten;
- Argon2id parameters compared with `argon2.IDKey`;
- the state key bound to provider, client ID, client secret and deployment;
- `buildOpenIDConsoleConfig` with a local OpenID discovery server;
- restart environment filtering.

They also pass with `-race`, and the full `./cmd` suite passes.
