# 58 — JWT and JOSE libraries (group H, part 1)

Date: 2026-11-29. Plan 04 step 2.4, group H (note 40): indirect modules
left over, taken by family. This is the JWT/JOSE family. Notes 56 and 57
are the main session's.

## What

`go get github.com/go-jose/go-jose/v4@v4.1.9
github.com/lestrrat-go/jwx/v2@v2.1.7 github.com/goccy/go-json@v0.12.0`,
then `go mod tidy -compat=1.21`. All six are indirect:

| Module | From | To |
|---|---|---|
| github.com/go-jose/go-jose/v4 | v4.1.6 | v4.1.9 |
| github.com/lestrrat-go/jwx/v2 | v2.1.4 | v2.1.7 (the last v2) |
| github.com/lestrrat-go/blackmagic | v1.0.2 | v1.0.4 (jwx) |
| github.com/goccy/go-json | v0.10.5 | v0.12.0 |
| github.com/segmentio/asm | v1.2.0 | v1.2.1 (jwx) |
| github.com/decred/dcrd/dcrec/secp256k1/v4 | v4.4.0 | v4.4.1 (jwx) |

No code change.

## Where they are in the binary

None of them is on a request path of the server:

- **go-jose** is imported by go-oidc, which only the OpenID integration
  test helper `MockOpenIDTestUserInteraction` calls (note 53), and by
  go-spiffe's bundle packages, which nothing in MinIO configures. The
  server's own OpenID code is `internal/config/identity/openid`.
- **jwx v2** (with blackmagic) is imported by `minio/pkg/v3`: `env` only
  signs a token for the remote environment endpoint (`jwt.Sign`);
  `licverifier` parses one (`jwt.ParseString`) and comes in through
  `minio/mc` via the console (SUBNET license handling).
- **goccy/go-json, segmentio/asm, secp256k1** are in the module graph only:
  jwx uses them behind the build tags `jwx_goccy`, `jwx_asmbase64` and
  `jwx_es256k`, which the build does not set. No package of the binary
  imports them.

## Why move them

- **go-jose v4.1.7** fixes five repository advisories that v4.1.6 has:
  GHSA-p9j4-2j95-j4rv (unprotected JWE headers override empty protected
  ones), GHSA-c67m-wr4h-2ccg (recipient and signature count in JWE/JWS
  JSON), GHSA-v6h2-qj3f-2h6v (RSA size in certificate verification),
  GHSA-r39w-98wm-9pp6 and GHSA-27pc-rm86-68pq (panics). v4.1.8 adds ML-DSA;
  v4.1.9 fixes a regression in `OpaqueSigner` and returns
  `ErrUnsupportedKeyType` for unknown curves and oversize RSA moduli.
- **jwx v2.1.5–2.1.7**: JWS/JWE tokens are split into a fixed number of
  parts (no allocation per dot), JWS parsing backports. **Not fixed in
  v2:** GHSA-xwxv-2q49-qr35 (high: `jwt.Parse` verifies a flattened JWS
  JSON token but returns claims from elsewhere) and GHSA-4cf7-xm37-g63h
  (medium) cover every v2 release; the fixes are in v3 and v4, and v2 is
  marked deprecated. Moving `minio/pkg` and `minio/mc` to jwx v3 is a major
  change outside step 2.4; for the server the only parser is the license
  check, so it stays recorded here.
- **goccy/go-json 0.11.0** fixes GHSA-289v-428m-xfp2 (medium, repository
  advisory). Not compiled into the binary; moved anyway so the graph does
  not carry a known-vulnerable version (0.12.0 is the latest, no advisory).

## Tests (media-gw, golang:1.27.4)

- `go mod tidy -compat=1.21` a second time: no change. `go build ./...`:
  ok. Cross-compile, all fifteen targets: ok.
- golangci-lint v2.15.0: 0 issues. govulncheck v1.10.0: no
  vulnerabilities. New versions in OSV and the GitHub global database:
  nothing; in the repositories: only the two jwx v2 advisories above.
- `go test -race` for `./internal/...` and for the `cmd` tests matching
  OpenID, STS, JWT, token, IAM, policy, service account, AssumeRole and
  auth: ok. `go test -tags kqueue,dev ./...` as uid 65534: 49 packages ok.
  (Run before the goccy/go-json step, which changes no compiled package;
  tidy, build, cross-compile, lint and govulncheck were run again after
  it.)

No live test: no request path of the server runs these libraries. The
OpenID integration tests that use go-oidc's helper run in CI (the IAM jobs
with Dex).
