# 62 — console family: aursu/console in step, go-openapi 1.0, mc, grpc-gateway (group H, part 3)

Date: 2026-11-29. Plan 04 step 2.4, group H (note 40), the last family:
the modules the server shares with the embedded console. Note 61 is the
main session's; notes 58–60 have the other H families.

## What

The console moved first: aursu/console #30 (its note 18), merged as
`2466382726e0`. It brought its `go.mod` to the server's versions (it was on
minio/pkg 3.0.29, madmin-go 3.0.91, minio-go 7.0.85, etcd 3.5) and moved the
family. Here:

- `replace github.com/minio/console => github.com/aursu/console
  v1.7.7-0.20261129124816-2466382726e0` (was `…20261120232317-7832665c91d3`);
- `go mod tidy -compat=1.21` takes the console's versions;
- `go get github.com/grpc-ecosystem/grpc-gateway/v2@v2.33.0`, held at
  v2.29.0 in note 59 only because v2.30+ needs this go-openapi.

| Module | From | To |
|---|---|---|
| github.com/go-openapi/loads (direct) | v0.23.2 | v0.25.4 |
| go-openapi/runtime (+ `runtime/server-middleware`, new module) | v0.28.0 | v0.33.5 |
| go-openapi/spec, validate, analysis, jsonreference | v0.22.3, v0.25.1, v0.24.2, v0.21.4 | v1.0.1, v1.0.3, v1.0.2, v1.0.3 |
| go-openapi/strfmt, errors, jsonpointer | v0.26.1, v0.22.7, v1.0.1 | v0.27.4, v0.22.9, v1.0.2 |
| github.com/minio/mc | pseudo 2025-03-13 | pseudo 2025-11-06 |
| charmbracelet/lipgloss; new: colorprofile, x/cellbuf v0.0.15; xo/terminfo | v1.0.0 | v1.1.0 |
| mattn/go-colorable, go-isatty, go-runewidth | v0.1.15, v0.0.22, v0.0.24 | v0.1.16, v0.0.24, v0.0.31 |
| unrolled/secure | v1.17.0 | v1.18.0 |
| oklog/ulid/v2 | v2.1.1 | v2.1.2 (also in #95; the same line) |
| github.com/grpc-ecosystem/grpc-gateway/v2 | v2.29.0 | v2.33.0 |

No code change. The `go` line, go-systemd v22.6.0, grpc v1.84.0, google api
v0.310.0 and prometheus/prometheus v0.311.3 stay (notes 46, 59, 60).

## What changes

- **go-openapi/runtime v0.33.5 fixes GHSA-vrw8-grvj-f5vx** (its client
  forwarded API keys and bearer tokens to third-party hosts).
  The console uses the server side of runtime, so it was not reachable;
  the sweep of master for note 55 listed it.
- The console API is the swagger-generated server (`api/`, `models/` in
  aursu/console) on runtime's middleware; it compiles and passes the
  console's tests unchanged — no regeneration.
- mc is the console's S3 client layer (listing, get, remove, watch); 2025-11
  is upstream's latest.
- unrolled/secure sets the console's security headers: the same set and
  values as before (below).
- grpc-gateway is linked through the etcd client (`etcdserverpb`); v2.33.0
  keeps grpc v1.84.0.

## Tests (media-gw, golang:1.27.4)

- `go mod tidy -compat=1.21` a second time: no change. `go build ./...`:
  ok. Cross-compile, all fifteen targets: ok.
- golangci-lint v2.15.0: 0 issues. govulncheck v1.10.0: no
  vulnerabilities.
- `go test -race ./internal/...`: ok; the `cmd` tests matching admin, IAM,
  policy, OpenID, STS, console, etcd, metrics and info: ok.
  `go test -tags kqueue,dev ./...` as uid 65534: 49 packages ok.

- The console's own CI on aursu/console #30, 30/30 jobs: lint, API and pkg
  tests, React tests, Permissions tests, Subpath with Nginx, playwright,
  **SSO Integration** and **Integration with Latest Distributed MinIO**
  (both build aursu/minio with this console through `replace`).
- Release image (`Dockerfile.release`, built from this branch with a test
  `RELEASE`): `fork/test/bin/sso-smoke.sh` (renamed resources) **PASS** —
  console OpenID login through Keycloak 26.8.2; admin info, users, groups,
  policies 200 with `policy=consoleAdmin` and 403 with `readonly`; STS
  accepts Keycloak's id_token and refuses the forged HS256 token.
- The console UI from that image: index page and the main JS bundle served;
  `/api/v1/session` 403 without login; root login 204; response headers
  (CSP, X-Frame-Options, X-Content-Type-Options, Referrer-Policy,
  X-XSS-Protection, Server) identical to `aursu.4`.
- Advisories for the 21 new versions: none in OSV or the GitHub global
  database; none in the repositories that match.
