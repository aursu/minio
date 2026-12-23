# 220 — A JWKS fetch has an overall timeout

Date: 2026-12-23. aursu.20 S23 (review 16 backlog item 4).

## What

`PopulatePublicKey` (`internal/config/identity/openid/jwt.go`) fetches a
provider's JWKS with an HTTP client whose `Timeout` is `jwksFetchTimeout`,
30 seconds: the whole request, the body included.

## Why

The client had only the transport's `ResponseHeaderTimeout` (1 minute). A
provider that sent the headers and stopped the body held the fetch until the
connection broke. The fetch runs under `jwksFetch.mu` (note 192), so every
login with a new `kid` waited behind it, and so did the refresh of the set.

## Alternatives rejected

- **A deadline on the body read only:** `http.Client.Timeout` covers the
  connection, the headers and the body at once.
- **A shorter timeout:** the server's start also fetches with it; 30 s
  leaves a slow provider room and bounds the wait.

## Limits

- A login with a new `kid` that waits for a fetch waits up to 30 s, then
  fails; the last good set stays (note 192).

## Tests

- `internal/config/identity/openid/jwks_timeout_test.go`,
  `TestJWKSFetchStalledBody`, the timeout set to 0.5 s: a provider sends the
  headers and `{"keys":[` and stops; the fetching login fails and the one
  waiting for it returns, both within about the timeout.
- On `master` (`e42e2e7dc`) the first login still waits after 5 s.
- Mutation caught: the timeout removed.
