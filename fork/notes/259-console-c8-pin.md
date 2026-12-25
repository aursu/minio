# 259 — The console pin moves to aursu/console C8

Date: 2026-12-24. aursu.21 C9.

## What

`go.mod` moves the console's `replace` pin, and `go.sum` follows. No
server code changes.

- **Console `8e3e663ab9d0` (2026-12-22) → `e69a7e637f2c`**: the head of
  aursu/console `master`, the merge of console PR #51 (C8). It brings in:
  - note 38: a refresh cookie renews only its own session (review 19
    N3);
  - note 39: no renewal on WebSocket upgrades or the logout, and a
    renewal answers the cookies it replaced for a minute (N4, measured
    by M14);
  - note 40: a session is issued renewable only when the IdP sends an
    `id_token` on refresh and the refresh cookie fits in 4 KiB (N5);
  - note 41: an invalid, foreign or expired SSO state is answered 400.
- Only Go code changes in the console (14 files, none under `web-app/`),
  so the embedded web bundle is the same.

## Why

The plan of aursu.21 ships C8 with the server; the console reaches the
server only through this pin.

## Alternatives rejected

- **Pin the C8 branch's commit before the merge:** the pin would name a
  commit that is not on the console's `master`.

## Limits

- A console session signed in before the upgrade has a refresh cookie
  without the binding of note 38. It is not renewed and ends at its STS
  expiry; signing in again gives a renewable one.

## Tests

- `go mod tidy` changes only the pin's lines in `go.mod` and `go.sum`.
- `go build` passes. `go version -m` names `github.com/aursu/console
  v1.7.7-0.20261224211848-e69a7e637f2c`.
- `go vet ./cmd/` passes, and `go test -run 'Console|SSO|OpenID' ./cmd/`
  passes.
- Live, the binary built with this pin over the aursu.20 image (home
  repo `workspace/minio-fork/tools/c8-aursu21/c8-live.sh`, log
  `c9-live-pinned.log`). The stand is the same as for C8: Keycloak
  26.8.2 with refresh-token rotation and revocation, 15-min tokens.
  - A forged SSO state: 400.
  - The session whose first request in the renewal window was
    `/ws/objectManager` renewed on its next request and answered 200 at
    960 s.
  - The attacker's session with the victim's refresh cookie was not
    renewed and answered 401 at 960 s.
  - The control session renewed and lived.
