# 266 — Two test races: the test Keycloak's user map, the JWKS max-age wait

Date: 2026-12-26. aursu.21; test code only. Follows note 232.

## What

The fake OpenID provider of the identity tests (`ipIDP`,
`cmd/identity-purge-issuer_test.go`) gets `setUser`, which writes the
Keycloak admin API's user map under the provider's mutex.
`TestKeycloakPurgeOpenIDParents` and the purge part of the identity test
use it instead of writing `kc.users` directly.

## Why

The handler of `/admin/realms/master/users/` reads the map under
`p.mu`, in the HTTP server's goroutine. The tests wrote it without the
lock while the server, started with the Keycloak-vendor provider, can ask
the provider at any time. The race detector caught it in CI of
https://github.com/aursu/minio/pull/314 (job 160577581861):

- the write was at `openid-purge-groups-duration_test.go:105`;
- the read was at `identity-purge-issuer_test.go:107`;
- `TestKeycloakPurgeOpenIDParents` failed with "race detected during
  execution of test".

The server code is not involved.

## The JWKS max-age test

The re-run of the same job failed in another test,
`TestJWKSMaxAgeFetchDoesNotHoldOthers` (`internal/config/identity/openid`,
note 192): "a login waited for the fetch of an aged set". The test starts
one login that fetches the aged key set from a provider that hangs. It
waits until the provider has counted a fetch, then checks that a second
login does not wait. But `rotConfig` has already fetched the set once, so
the wait ended at once. When the second login took the fetch first
(`TryLock`), it hung on the provider itself. `TestJWKSMaxAge` resets the
counter after `rotConfig`; this test did not. It now does.

`-count=200 -cpu=1,2` on media-gw:

- before the change, 193 failures before the 20-minute limit ended the
  run;
- after it, 400 of 400 passed in 82 s.

## Alternatives rejected

- **Re-run until green:** the race stays and fails other PRs at random.

## Tests

- `TestJWKSMaxAgeFetchDoesNotHoldOthers`: see above.

- `go test ./cmd/ -run 'TestKeycloakPurgeOpenIDParents|TestIdentityPurge|Purge' -count=5 -race`:
  pass; `go vet`.
- The race depends on timing and did not show on media-gw before the
  change either. The proof is the CI report above: the two accesses it
  names now both hold `p.mu`.
