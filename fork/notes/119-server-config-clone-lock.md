# 119 — The server configuration is copied under its read lock

Date: 2026-12-08. From a review of #162–#168 (finding 3.1d); the defect
is upstream's (2022).

## What

- **`cloneServerConfig()`** (`cmd/config-current.go`, new) copies
  `globalServerConfig` under `globalServerConfigMu.RLock()`.
- Every copy uses it: the admin handlers
  (`admin-handlers-idp-config.go` ×5, `admin-handlers-idp-openid.go`,
  `admin-handlers-config-kv.go` ×2), `getOpenIDCfgNameFromClaims`
  (`user-provider-utils.go`) and `IAMSys.Init` (which already took the lock,
  note 114).
- Note 114 is corrected where it said these callers iterate under the read
  lock, and where it said a later lookup skips removed keys.

## Why

`Config.Clone` iterates the outer map and every subsystem's map.
`applyDynamicConfigForSubSys` writes the outer map under the write lock
(`config-current.go:741`); it runs for `mc admin config set` of a dynamic
subsystem and for a peer's reload after such a change. The admin handlers
copied the configuration without any lock (`mc admin config get`, `mc admin
idp openid ls|info`, adding, updating or deleting an identity provider,
listing OpenID access keys), so a copy could meet the write. A Go map read
and written at once can end the process (`fatal error: concurrent map
iteration and map write`), and `recover` does not catch it.

Measured:

- an independent check of that review, with an unlocked `Clone()` loop against
  200 applies of `scanner`: three race reports, then the test process died
  with the fatal error;
- `TestServerConfigCloneWhileApplying` (below) on `master`'s code: 3 race
  reports, read `cmd/user-provider-utils.go:97`, write
  `cmd/config-current.go:741`; with this change none, 3 runs of 3.

In production the window is microseconds per request; the outcome is a
server exit.

## How

Every writer of `globalServerConfig` already holds the write lock
(`config-current.go` 741, 857, 884; `config.go` 223), so taking the read
lock around the copy is enough. No caller holds the lock already, so the
read lock is not taken twice.

## Alternatives

- **Copy-on-write configuration behind an atomic pointer.** No lock for
  readers, but every writer would have to build a new map; a larger change
  to code shared with upstream.
- **Lock at each call site.** Nine copies of the same three lines; the
  helper keeps it in one place.

## Tests

- `TestServerConfigCloneWhileApplying` (`cmd/config-clone-race_test.go`):
  `getOpenIDCfgNameFromClaims` in a loop against 200 applies of `scanner`,
  under `-race`. Fails on `master`'s code (3 race reports), passes with
  this change (3 runs).
- On media-gw: every `cmd` test matching `Config|IDP|Idp|OpenID|IAM|STS|Admin`
  with `-race`, `go vet ./cmd/`, golangci-lint v2.15.0 (0 issues).
