# 114 — IAM init works on a copy of the configuration; STS checks readiness before the role ARN

Date: 2026-12-08. Follow-up of note 111 (#159), from a review of #155–#162.

## What

- **`IAMSys.Init`** (`cmd/iam.go`) takes a copy of `globalServerConfig`
  (`Clone`, under its read lock) instead of the live map, and gives that
  copy to the identity lookups and to the background OpenID retry.
- **`AssumeRoleWithSSO`** (`cmd/sts-handlers.go`, the handler of
  `AssumeRoleWithWebIdentity` and `AssumeRoleWithClientGrants`) checks that
  IAM is initialized and that OpenID is not pending before it looks up the
  request's `RoleArn`, not after.

## Why

### The configuration map

`openid.LookupConfig` and `ldap.Lookup` delete removed keys from the
configuration they are given and write the result back into its map
(`internal/config/identity/openid/openid.go:225`,
`internal/config/identity/ldap/config.go:223`). `IAMSys.Init` gave them
`globalServerConfig` itself. `Init` runs in a goroutine while the server
already serves, and the OpenID lookup is retried, every 0–3 s, for as long
as the provider does not answer; meanwhile any caller of
`globalServerConfig.Clone()` (`mc admin idp openid ls` and `info`, adding
or updating an identity provider, `ListAccessKeysOpenIDBulk`, and others)
iterates the same maps under the read lock, and `applyDynamicConfigForSubSys`
writes the outer map under the write lock that the lookups never took. Go
maps written and read at once can end the process with `concurrent map
iteration and map write`, which `recover` does not catch.
**Corrected (note 119):** those callers do not take the read lock; they
also race with `applyDynamicConfigForSubSys` on their own, which note 119
fixes, and a stress test did end the process.

The same writes ran in upstream and in `aursu.9`, in the loop in which all
of IAM waited for the provider. Note 111 kept them for the background
retry, but IAM now serves during that time, so the readers above run
during it too.

Measured with `TestIAMInitWithOpenIDProviderDown` under `-race` (media-gw):
on `master` (`8213e161e`) 8 race reports per run, writes at
`openid.go:225` (from `Init` and from `initOpenIDInBackground`) and at
`ldap/config.go:223` (from `Init`), reads in `Config.Clone`
(`internal/config/config.go:877`). With this change: none, 3 runs of 3. The
process exit itself was not reproduced here; a later review reproduced it
for the admin callers' unlocked `Clone()` (note 119).

### The order of the STS checks

`AssumeRoleWithSSO` looked the `RoleArn` up in the role ARNs IAM knows,
and, when there was none and no claim-based provider, refused the request
with 400 `InvalidParameterValue`; only after that did it check that IAM
and OpenID were ready. While OpenID is pending its role ARNs are not known
yet, so a request with a `RoleArn` got 400 and was not retried by the
client, where a request without one got 503 `STSIAMNotInitialized`. Note
111 and the `aursu.10` release text promise the 503. The order comes from
upstream: while all of IAM waited for the provider, a request with a
`RoleArn` got the same 400.

Measured on media-gw, one server whose OpenID `config_url` refuses
connections:

| `AssumeRoleWithWebIdentity` | `master` (`8213e161e`) | this change |
|---|---|---|
| without `RoleArn` | 503 `STSIAMNotInitialized` | 503 `STSIAMNotInitialized` |
| with `RoleArn` | 400 `InvalidParameterValue` | 503 `STSIAMNotInitialized` |

Checking readiness first also closes a narrow window the review found:
`loadOpenID` stores the OpenID configuration before
`initOpenIDInBackground` adds its role ARNs. A request in between found
the configuration but not the role ARN, and with a claim-based provider as
well it went on with the claim-based provider instead. OpenID pending
clears only after the role ARNs are stored (note 111); a request that
finds it cleared now finds the role ARNs.

## How

```go
globalServerConfigMu.RLock()
s := globalServerConfig.Clone()
globalServerConfigMu.RUnlock()
```

`Clone` copies the maps and the KVS slices. Nothing in `Init` relies on
the lookups changing the live configuration: after them `Init` only reads
`s`, and does not touch it after it starts the background retry. The keys
the lookups delete (`jwks_url` for OpenID, the removed LDAP keys) are
skipped by the checks of every later lookup anyway. **Corrected (note
119):** not by `openid.LookupRoles` (note 115) taken alone: its key check
refuses a `jwks_url` still present; in `Init` it runs after `LookupConfig`
removed it.

In `AssumeRoleWithSSO` the two checks move, unchanged, above the `RoleArn`
block.

## Alternatives

- **Copy in `loadOpenID`, per attempt.** Leaves the LDAP lookup in `Init`
  writing the live map; the race detector reports it as well.
- **Make the lookups stop writing their input.** The same fix in two
  upstream packages instead of one line at the caller, and every other
  caller would still have to be checked for relying on the write.
- **Hold `globalServerConfigMu` across the lookups.** The OpenID lookup is
  a network call to the provider, up to its timeout: the server-wide lock
  would be held that long on every retry.
- **One immutable snapshot of OpenID's configuration, roles and pending
  flag behind one pointer**, the review's proposal for the window above.
  A larger change to `IAMSys`; checking the pending flag first closes the
  window with the state as it is.

Not changed, all as in upstream: the retry interval and its log line,
a new HTTP transport per attempt, and an invalid OpenID configuration being
retried like an absent provider.

## Tests

- `TestIAMInitWithOpenIDProviderDown` (`cmd/iam-openid-background_test.go`):
  `IAMSys.Init` on an FS backend with an OpenID provider that always
  answers 503, while two goroutines copy `globalServerConfig` in a loop for
  6.5 s (two background retries at least); then `AssumeRoleWithSSO`
  without and with a `RoleArn` must answer 503 `STSIAMNotInitialized`. On
  `master`'s code it fails: 8 race reports, and 400 for the request with a
  `RoleArn`.
- On media-gw: that test and `TestOpenIDInitializedInBackground` 3 times
  with `-race`; every test matching `STS|IAM|OpenID|Console` in `./cmd/`
  with `-race`; `go vet ./cmd/`; golangci-lint v2.15.0 on `./cmd/...`; the
  live STS check above on an image of `master` and of this branch.
