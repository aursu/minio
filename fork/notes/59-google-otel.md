# 59 — Google SDK support libraries and OpenTelemetry (group H, part 2)

Date: 2026-11-29. Plan 04 step 2.4, group H (note 40), second family:
the libraries the GCS tier client and gRPC pull in. Part 1 is note 58.

## What

Sixteen indirect requirements move; nothing direct:

| Module | From | To |
|---|---|---|
| cloud.google.com/go/auth | v0.24.1 | v0.24.4 |
| cloud.google.com/go/auth/oauth2adapt | v0.3.0 | v0.3.1 |
| cloud.google.com/go/iam | v1.14.0 | v1.15.1 |
| cloud.google.com/go/monitoring | v1.30.0 | v1.32.1 |
| GoogleCloudPlatform/opentelemetry-operations-go/exporter/metric | v0.57.0 | v0.63.0 |
| …/internal/resourcemapping | v0.57.0 | v0.63.0 |
| …/detectors/gcp | v1.35.0 | leaves `go.mod` (deprecated; replaced by otel contrib's) |
| go.opentelemetry.io/contrib/detectors/gcp | v1.45.0 | v1.47.0 |
| go.opentelemetry.io/contrib/…/otelgrpc | v0.68.0 | v0.72.0 |
| go.opentelemetry.io/contrib/…/otelhttp | v0.69.0 | v0.72.0 |
| go.opentelemetry.io/auto/sdk | v1.2.1 | v1.2.2 |
| github.com/envoyproxy/go-control-plane/envoy | v1.37.0 | v1.40.0 |
| cel.dev/expr | v0.25.2 | v0.26.0 |
| github.com/spiffe/go-spiffe/v2 | v2.8.1 | v2.9.0 |
| github.com/googleapis/enterprise-certificate-proxy | v0.3.24 | v0.3.25 |
| google.golang.org/genproto/googleapis/{api,rpc} | 2026-10-12 / 2026-10-19 | 2026-11-23 |

No code change. The server has no OpenTelemetry code of its own; all of
it comes in with `cloud.google.com/go/storage` (client metrics and
traces) and gRPC (xDS, envoy and cel types, spiffe).

## What stays, and why

- **google.golang.org/grpc v1.84.0, google.golang.org/api v0.310.0,
  cloud.google.com/go/storage v1.70.0** — the boundary of group E
  (note 46): api v0.311.0 and later need grpc v1.85.0, and grpc v1.85.0
  (still its latest release; 1.86 and 1.87 exist only as `-dev`) needs
  envoy at a commit pseudo-version. Every version in the table above was
  chosen as the newest that keeps these three (scratch `h2-pick.sh`:
  `go get <module>@<version>` with the three pinned, newest first).
- **github.com/grpc-ecosystem/grpc-gateway/v2 v2.29.0**: every release
  from v2.30.0 requires go-openapi runtime v0.33, spec v1 and the rest of
  that stack, which the console shares; it moves with the go-openapi
  family. grpc-gateway is in the binary through the etcd client.
- **google.golang.org/genproto** (the root module): only pseudo-versions,
  and its latest needs more than the pins allow.

## Tests (media-gw, golang:1.27.4)

- `go mod tidy -compat=1.21` a second time: no change. `go build ./...`:
  ok. Cross-compile, all fifteen targets: ok.
- golangci-lint v2.15.0: 0 issues. govulncheck v1.10.0: no
  vulnerabilities. The sixteen new versions in OSV and the GitHub global
  database: no advisory; the repositories (GoogleCloudPlatform, envoyproxy,
  googleapis, spiffe): none published.
- `go test -race ./internal/...`: ok; the `cmd` tests matching tier,
  transition, warm backend, GCS, restore, lifecycle, ILM, metrics and
  trace: ok. `go test -tags kqueue,dev ./...` as uid 65534: 49 packages ok.
- Live, the group E script (note 46) on one deployment (four drives),
  tiers on fake-gcs-server 1.56.1 and Azurite 3.38.0, `aursu.4` → this
  branch → `aursu.4`: each version transitions its own objects (1 KiB and
  12 MiB) to both tiers through an ILM rule, reads them whole, by range
  and the tail, restores one, and reads and restores the other version's
  transitioned objects. All ok in every phase; remote objects 2/4 → 4/8 →
  4/8 (Azure/GCS).
