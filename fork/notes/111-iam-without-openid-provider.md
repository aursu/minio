# 111 — IAM comes up without its OpenID provider

Date: 2026-12-07. Numbered 110 at first; renumbered to 111 the same day,
because #160 (`110-connect-disks-on-peer-connect.md`) was opened with 110.

## What

`IAMSys.Init` (`cmd/iam.go`) tries OpenID once. If the provider does not
answer (its discovery document is fetched when OpenID is looked up), the
IAM store, built-in users, service accounts, policies and the console come
up without it, and OpenID is retried in the background
(`initOpenIDInBackground`) with the same jitter as before (up to 3 s).
**Limit (2026-12-08, from a review of #155–#162):** the first try is synchronous in `Init`
and waits for the provider as before: 5 s to connect, 10 s for TLS, 1 min
for the response headers (`NewHTTPTransport`); the discovery request has no
overall timeout, so a provider that never finishes its body holds IAM.

While OpenID is pending:

- `AssumeRoleWithWebIdentity` and `AssumeRoleWithClientGrants` answer
  `STSIAMNotInitialized` (503) with "OpenID is being initialized, please
  try again" — the answer they gave before, when all of IAM waited.
  **Corrected (note 114):** not a request with a `RoleArn`. It got 400
  `InvalidParameterValue`, before this change and with it: the handler
  looked the role ARN up before it checked that IAM and OpenID were ready.
  Note 114 checks first.
- Credentials issued earlier through OpenID with a role ARN find no role
  policy and are denied (`IsAllowedSTS`: no policies → false); those with a
  policy claim find no claim name and are denied. **Corrected (note 115,
  measured):** credentials with a policy claim are not denied: their policy
  is stored as the parent user's mapping when they are issued
  (`SetTempUser`), and `IsAllowedSTS` finds it before it reads the claim.
  Only role-ARN credentials and their service accounts are denied; note 115
  reads their role ARNs from the configuration. Policies attached to an
  OpenID user inside MinIO (`mc admin policy attach`) do not depend on the
  provider and apply as on a server where the provider went away later.
  **Clarified (2026-12-08, from a review of #155–#162):** such policies apply only to
  credentials that take their policy from a claim (`IsAllowedSTS` default
  branch); a credential or service account with a role ARN uses the role
  policy alone and is denied. The denial is a 403 `AccessDenied` from a
  server that reports healthy; aursu.9 answered 503
  `XMinioIAMNotInitialized` (`checkKeyValid`) to every user but root, which
  clients retry. Kept for aursu.10 (Alexander, 2026-12-08); loading the
  role ARNs from the configuration, without the provider, is note 115.
- `GetIDPSettings` reports OpenID disabled, so site replication refuses to
  add or join a site whose OpenID settings differ, until OpenID is up.

When the provider answers, its role ARNs are added and only then OpenID
logins are served (`OpenID initialized; OpenID logins are served from now
on`).

LDAP, the AuthN plugin and the AuthZ plugin stay in the start-up loop as
before: their lookups do not go to the network (`xldap.Lookup`,
`idplugin.LookupConfig`), and the AuthZ plugin must stay blocking — without
it requests would be checked against the built-in policies instead of the
external ones.

## Why

Measured on aursu.9 (4 servers × 2 drives in docker on media-gw, an
OpenID stub serving a discovery document and an empty JWKS, the stub
stopped, then one server and then all four restarted): a server started while the
provider is down served S3 to root only. Built-in users and service
accounts got 503 `IAM sub-system not initialized yet`, `/minio/health/cluster`
answered 503 and the console did not listen, for as long as the provider was
down. With every server restarted during an outage only root through S3 was
left — no console, no service accounts. The users and accounts that failed
have nothing to do with OpenID. Same build with this change: all of them
200, console listening, STS answers "OpenID is being initialized"; when the
stub is back, OpenID is initialized within the next retry.

Upstream has the same loop; this is a fork divergence.

## How

- `OpenIDConfig` is no longer a field: `openIDConfig atomic.Pointer[...]`,
  read through `OpenIDConfig()`, which returns a disabled configuration
  until OpenID is initialized. About twenty readers (STS, admin, console,
  site replication) read it without the IAM lock; a late plain assignment
  would race.
- `rolesMap` becomes `roles atomic.Pointer[map[arn.ARN]string]`, replaced
  (copy, add, store) and never changed in place; read through `roleMap()`.
- `openIDPending atomic.Bool`, `OpenIDPending()`; the STS handler checks it
  after `Initialized()`.

## Console

The console builds its SSO providers when it starts
(`buildOpenIDConsoleConfig`). A console started while OpenID was pending
offered the login form without the SSO button until the server restarted
(measured 2026-12-07: `/api/v1/login` `loginStrategy: form` after the
provider was back; `redirect` with the SSO rule only after a restart).

Since 2026-12-08 the server hands the providers over through
`consoleapi.SetMinIOConfig` (aursu/console #38, its note 26: an atomic
pointer the login and logout handlers read), from
`setConsoleOpenIDProviders(sys)`:

- in `initConsoleServer`, as before, with `globalIAMSys`;
- in `initOpenIDInBackground`, after the roles and before `openIDPending`
  clears, when the console is enabled.

`consoleOpenIDMu` orders the two calls, so the one stored last is built
last; each reads the OpenID configuration of its moment, so whichever runs
second stores the loaded providers. The console is updated before pending
clears: a login started from its page reaches STS only after the round
trip to the provider. `buildOpenIDConsoleConfig` takes the `IAMSys` instead
of reading `globalIAMSys`: the background goroutine of the test runs on its
own `IAMSys`, and reading the global raced with the next test's
`initAllSubsystems` (2 of 3 race runs of the IAM tests on media-gw; 0 of 6
with the change).

Measured on media-gw (4 servers, the OpenID stub, this branch): provider
up at start, all four consoles `redirect`; provider down and all four
restarted, `form`, `/minio/health/cluster` 200; provider back with no
restart, all four `redirect` within 7 s (the 5 s wait of the probe
included), each logging "OpenID initialized".

## Tests

`TestOpenIDInitializedInBackground` (`cmd/iam-openid-background_test.go`):
an `httptest` provider that answers 503, then the discovery document. While
it is down: not initialized, pending, disabled configuration, a role-ARN
credential denied. Then the background initialization while four goroutines
read the configuration and the roles (`-race`): pending clears, the role ARN
(`base64url(sha1(client_id))`) maps to `readwrite`.

On media-gw: the test with `-race`, the full `cmd` tests, the IAM/STS/policy
tests with `-race`; the e2e above against the build of this branch.

*Correction (same day):* the first version of the test changed
`config.DefaultKVS` itself: `config.New` puts the package's default KVS
slices into the new configuration, and `KVS.Set` replaces an existing key
in place. Every later test then had OpenID pointing at the closed test
server, its `IAMSys.Init` went to the background retry, and that goroutine
raced with the next test's reset of globals (CI `make test-race`:
`TestAPICopyObjectPartHandlerSanity`; reproduced on media-gw with the old
test, gone with the fix). The test now clones the KVS and checks that the
default `config_url` is still empty.

**Later (note 114):** `IAMSys.Init` handed the live `globalServerConfig`
to the background retry, and `openid.LookupConfig` writes into the map it
is given: a race with every reader of the configuration while the provider
was down. Note 114 hands it a copy.
