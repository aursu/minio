# 121 — OpenID's environment values are fixed into IAM's copy of the configuration

Date: 2026-12-09. From a review of #162–#168 (finding 1.1); the mechanism is
upstream's, its exposure widened by note 111.

## What

- **`config.Config.ResolvedTargets(subSys)`** (`internal/config/config.go`,
  new): every target of a subsystem, stored or named only by the
  environment, with each parameter set to what `ResolveConfigParam` gives
  now — the environment's value, else the stored one, else the default.
- **`IAMSys.Init`** (`cmd/iam.go`) calls `resolveOpenIDEnv` right after taking
  its copy of the server configuration: under `env.LockSetEnv()` it replaces
  the copy's OpenID targets with the resolved ones. The lookups of `Init`
  and the background OpenID retry work on that copy.

## Why

`validateConfig` switches the environment off for the whole process during a
validation (`env.SetEnvOff`, under `env.LockSetEnv`); `env.Get` takes no
lock, so every reader sees an empty environment meanwhile. It runs for `mc
admin config set|import|reset|restore` and `mc admin idp openid add|update|rm`.
While the OpenID provider is pending (note 111) the background retry calls
`openid.LookupConfig` every 0–3 s; with OpenID configured by environment
variables, a retry inside the window found every parameter empty, skipped
every target and returned success with no provider. The retry stopped,
OpenID was "initialized" empty, and logins got 400 until a restart. Where
the environment overrides stored settings, the window could also install the
stored ones — another role policy for the same role ARN.

Reproduced end to end by an independent check of that review, and here:
`TestIAMInitOpenIDEnvOffWhilePending` on `master`'s code — OpenID no longer
pending after a 3.5 s window, with 0 providers.

## How

With the copy holding the resolved values, `ResolveConfigParam` returns
them from the store when the environment is off and from the environment
(the same values) when it is on. `GetAvailableTargets` lists env-only
targets from the variables' names in both cases and from the copy now too.

The lock is held only for the resolution, which reads memory; wrapping
`LookupConfig` itself in it would hold the validators' lock across a
network call to the provider.

Target names keep their case from the variables' suffix (`…_CLIENT_ID_ROLE`
is target `ROLE`), as `GetAvailableTargets` gives them.

## Alternatives

- **A two-phase OpenID initialisation** (the review's proposal): a static
  parse materialising resolved provider specs, used by every later step.
  The same effect for this defect with a larger change.
- **Stop `validateConfig` from switching the environment off.** It does so
  to validate the stored configuration alone; changing that changes what
  `mc admin config set` checks.

Not changed: the LDAP lookup in `Init` also reads the environment; LDAP has
no background retry, so only `Init`'s own pass can meet a validation.

## Tests

- `TestIAMInitOpenIDEnvOffWhilePending` (`cmd/iam-openid-background_test.go`):
  OpenID only by environment variables, provider down; the environment held
  off for 3.5 s (longer than a retry period); OpenID must still be pending,
  then come up with its provider once it answers. Fails on `master`'s code,
  passes with this change (3 runs).
- `TestResolvedTargets` (`internal/config/resolved_targets_test.go`): stored
  `role_policy=consoleAdmin`, env `readonly`, an env-only target `EXTRA`;
  the resolved configuration gives the env values with the environment on
  and off; unresolved, the environment off shows the stored `consoleAdmin`.
- On media-gw: the OpenID tests 3× with `-race`, `internal/config/...`, every
  `cmd` test matching `STS|IAM|OpenID|Console|Admin|Config` with `-race`,
  `go vet`, golangci-lint v2.15.0 (0 issues); the live bench of note 115
  (OpenID by environment) on an image of this branch, unchanged.
