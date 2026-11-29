# 60 — remaining indirect modules (group H, part 4)

Date: 2026-11-29. Plan 04 step 2.4, group H (note 40), the family of
indirect modules tied neither to the console (part 3, later), nor to the
Google SDK (note 59), nor to JWT/JOSE (note 58). Hygiene: none of the old
versions has an advisory (the sweep of master for note 55 found only
thrift, fixed then).

## What

Nineteen indirect requirements move, one leaves `go.mod`:

| Module | From | To | In the binary through |
|---|---|---|---|
| apache/thrift | v0.24.0 | v0.25.0 | fraugster/parquet-go (S3 Select on Parquet, off by default) |
| safchain/ethtool | v0.5.10 | v0.7.0 | madmin-go `GetNetInfo` (health info) |
| prometheus/prom2json | v1.4.2 | v1.5.0 | madmin-go (client-side metrics parsing) |
| grafana/regexp | 2025-09-05 | 2026-11-25 | prometheus model labels, via prom2json |
| tklauser/go-sysconf, numcpus | v0.3.15, v0.10.0 | v0.4.0, v0.12.0 | gopsutil (CPU and process info) |
| google/pprof | 2026-03-02 | 2026-11-18 | felixge/fgprof (`cpuio` profiles) |
| tidwall/gjson, match, pretty | v1.18.0, v1.1.1, v1.2.1 | v1.20.7, v1.2.0, v1.3.1 | minio/mc (via the console) |
| gopkg.in/ini.v1 | v1.67.3 | v1.68.0 | minio-go credentials (file providers) |
| hashicorp/go-uuid | v1.0.3 | v1.0.4 | gokrb5 (Kafka Kerberos) |
| oklog/ulid/v2 | v2.1.1 | v2.1.2 | go-openapi/strfmt |
| nats-io/nats-streaming-server | v0.24.6 | v0.25.6 | — (tests only) |
| lufia/plan9stats, power-devops/perfstat, shoenig/go-m1cpu | | latest | — (gopsutil on Plan 9, AIX, darwin/arm64) |
| golang.org/x/mod, x/tools | v0.42.0, v0.52.0 | v0.43.0, v0.53.0 | — |
| hashicorp/golang-lru (v1) | v1.0.2 | leaves `go.mod` | no longer required |

No code change; the `go` line stays at 1.26.0.

Each version was picked as the newest that leaves the `go` line,
go-systemd v22.6.0, the go-openapi stack, grpc-gateway v2.29.0, grpc
v1.84.0 and the otel contrib versions on master unchanged (scratch
`h4-pick.sh`). Taking every module at its latest instead raises the `go`
line to 1.26.7, go-systemd to v22.7.0 and the go-openapi stack.

## What stays, and why

- **prometheus/prometheus v0.311.3**: every release from v0.312.0 requires
  go-systemd v22.7.0, which does not build for netbsd/amd64 (note 40) —
  the same reason that holds etcd 3.7 (note 45) and minio/pkg 3.9+
  (note 49).
- **antithesishq/antithesis-sdk-go v0.9.0-default-no-op**: `go list -u`
  offers v0.9.0, which is the instrumented SDK instead of the no-op build.
  Not an update.

## Tests (media-gw, golang:1.27.4)

- `go mod tidy -compat=1.21` a second time: no change. `go build ./...`:
  ok. Cross-compile, all fifteen targets: ok.
- golangci-lint v2.15.0: 0 issues. govulncheck v1.10.0: no
  vulnerabilities. The nineteen new versions in OSV and the GitHub global
  database: no advisory; their repositories: none published.
- `go test -race ./internal/...`: ok; the `cmd` tests matching admin,
  info, health, metrics, profiling, select, Parquet, notification, Kafka,
  NATS, peer and server: ok. `go test -tags kqueue,dev ./...` as uid
  65534: 49 packages ok.

Live, one node (four drives), a build of master `4569cb2b3` against this
branch, each with Parquet select on and public metrics:

- `mc admin info`: same.
- Health info, through madmin-go 3.0.110 directly (`mc support diag` of mc
  `RELEASE.2025-08-13` refuses to run without SUBNET registration, even
  with `--airgap`): CPU, memory, OS, process and system config sections
  the same on both. Net info (ethtool) with `--interface eth0`: driver
  `veth` on both, and the same "ring parameters … not supported" (a veth
  has none); on the default interface `lo`, the same "driver info … not
  supported" on both.
- Profiling (`cpuio`, through fgprof, and goroutines): the same files, the
  `cpuio` profile a valid gzipped pprof on both.
- Metrics: the same metric family names on `/minio/v2/metrics/cluster`,
  `/minio/v2/metrics/node` and `/minio/metrics/v3/system/process` in each
  of three runs (64, 84 and 15 families; 63, 83 and 14 in a run where a
  family had not been touched yet — on both versions alike).
- S3 Select on Parquet (the note 55 set: three compressions, five
  malformed files): the same results; the same recovered parquet-go nil
  dereference on the truncated file on both; `mc sql`'s own random panic
  in `zstd.(*Decoder).Reset` on both (note 51).
