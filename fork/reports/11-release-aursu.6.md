# 11 — Release RELEASE.2026-11-30T13-28-00Z.aursu.6

Date: 2026-11-30. The server checks below were run on `master`
`4e237ad5c` (#103's merge); the tagged commit `708d299bd` (#108's merge)
changes no Go file and neither `go.mod`, `go.sum` nor `Dockerfile.release`
since then (workflows, `buildscripts/install-mc.sh`, documents, the
compose example, `fork/`).

| | |
|---|---|
| Tag | `RELEASE.2026-11-30T13-28-00Z.aursu.6` (annotated) on `master` `708d299bd` (#108's merge) |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-11-30T13-28-00Z.aursu.6`, also `:latest` |
| Digest | `sha256:54f88575a5e3777fe2c8fb601db25439f49fd2847688e9dbc11097eac745aea3` (both tags) |
| Package | public: the manifest is served to an anonymous token (HTTP 200) |
| `minio --version` | `RELEASE.2026-11-30T13-28-00Z.aursu.6 (commit-id=708d299bd7941afc32339506677a8c797fdf767e)`, `go1.27.4 linux/amd64` |
| Workflow | "Release image" run `46428962520`, started by hand on the tag (see below); attempt 1 failed in the build on a Go proxy download error, attempt 2: build, version stamp, console login through Keycloak, publish, GitHub Release; all green |
| GitHub Release | created by that run, title and text from `fork/releases/aursu.6.md`; marked latest |
| Since `aursu.5` | #89, #91–#107 (#89, #92, #93 merged after the `aursu.5` tag) |
| Dependencies | plan 04 step 2.4 completed: group H and the direct modules; console `aursu/console` `2466382726e0` (was `7832665c91d3`) |
| `mc` | `aursu/mc` `RELEASE.2026-11-30T08-55-22Z.aursu.1` / `564e91119e03` (was upstream `RELEASE.2025-08-13T08-35-41Z` / `7394ce0dd2a8`) |

## What is in it

### Fixed

- **A reconnect of a healthy fresh drive cut peers' writes; acknowledged
  objects lost their redundancy** (#103, note 67). On a new cluster's
  first start, a node registered its own local drives without their disk
  ID, counted them offline about a second later and rebuilt them, moving
  each drive's `.minio.sys/tmp` away. Uploads from peers in flight at that
  moment were acknowledged at write quorum without that node's drives and
  without raised parity: with 4 nodes and 16-drive sets at `EC:4`, 12
  copies of a 12+4 object, no redundancy left. One more lost copy made the
  object unrecoverable, and heal then removed it as dangling. A node
  restarted with a replaced, empty drive that another node formatted
  first takes the same path (read in the code, not measured). The fix
  gives a placed local drive its ID from its `format.json`, and
  `connectDisks` adopts such a drive instead of rebuilding it. Probe on
  the build server, 60 runs: writes cut by the `tmp` move 29 → 0, objects
  removed by heal 2 → 0. It was "form 3" of the resiliency flake (note
  61). Present in every earlier `aursu` release; the code paths are
  upstream's.
- **Serial drive speedtest measured nothing** (#101, note 66).
  `mc support perf drive --serial` reported zero write and read
  throughput on every drive and no error: dperf sets its default of four
  I/O streams per drive only in parallel mode, and the server never set
  it. Present in every earlier `aursu` release.

### The bundled `mc`

`buildscripts/install-mc.sh` pins `aursu/mc`'s first release,
`RELEASE.2026-11-30T08-55-22Z.aursu.1` (#105, note 69; aursu/mc report
01), instead of upstream's last release of 2025-08-13. Its `govulncheck`
goes from 12 findings in 5 modules to none. One of them `mc` could reach:
GO-2026-6865 (`klauspost/compress` → 1.20.5), where a hostile endpoint
crashed `mc` with one zstd-compressed response; the others (x/net, x/text,
grpc, prometheus) were not reachable from `mc`. #105 also fixes the
script's version stamp for tags with a suffix, so `mc --version` in the
image prints the `aursu` tag.

### Dependencies

Plan 04 step 2.4, completed (plan 04 status, #102):

- JWT/JOSE libraries (#91, note 58): go-jose 4.1.9, jwx v2 2.1.7,
  goccy/go-json 0.12.0.
- Google SDK support libraries and OpenTelemetry (#94, note 59).
- The remaining indirect modules (#95, note 60), thrift 0.25.0 among
  them.
- The console family (#97, note 62): the console `go.mod` brought to the
  server's versions in aursu/console #30, then go-openapi 1.0 /
  runtime 0.33.5, minio/mc 2025-11-06, lipgloss 1.1, unrolled/secure
  1.18, grpc-gateway 2.33.0.
- New releases of direct modules (#100, note 65): go-sql-driver/mysql
  1.11.0, msgp 1.6.5, dperf 0.7.1, zipindex 0.5.1.

Held, each with its reason in the note: grpc 1.84 with google api 0.310
and GCS storage 1.70; go-systemd 22.6 with etcd 3.6 and
prometheus/prometheus 0.311; minio/pkg 3.1.3; sio 0.4.3 and kms-go/kms
0.6.0; aead.dev/mtls 0.3.0; azblob 1.8.0; jsonparser and minio/mux.

Library advisories cleared from the module graph, none on a request path
of the server: go-jose GHSA-p9j4, GHSA-c67m, GHSA-v6h2, GHSA-r39w,
GHSA-27pc (go-jose is called only by go-oidc's test helper; note 58);
go-openapi/runtime GHSA-vrw8 (its client; the console uses the server
side; note 62); goccy/go-json GHSA-289v (not compiled in; note 58).

### Repository

- Resiliency healing tests: the setup checks that every test object is on
  all drives of its erasure set before the healing tests start; the
  bitrot helper writes the corrupted `xl.meta` as intended (#96, note 61).
  This was the known flake of the resiliency job.
- Dynamic-timeout tests draw from their own seeded generator (`rand.Seed`
  is a no-op since Go 1.24) (#99, note 64).
- `make lint` fetches golangci-lint once per version (#98, note 63).
- GitHub Release objects from the release workflow (#89, note 56);
  release texts in `fork/releases/` and the release checklist (#92, #93).
- Plan 04 status (#102).
- Note 61 corrected by note 67's analysis (#103).
- Upstream's issue housekeeping workflows removed (#104, note 68).
- Documentation links (#106, #107, notes 70, 71): links to upstream's
  files point into this repository; docs.min.io (taken down by upstream)
  maps to the documentation's source in `aursu/docs`; dead Slack, Docker
  Hub, SUBNET and `quay.io/minio` references removed or replaced by
  `ghcr.io/aursu/minio`.

## Changes that clients and operators see

The public list is in `fork/releases/aursu.6.md`. In short:

- objects uploaded while a new cluster starts up keep their redundancy
  (#103);
- `mc support perf drive --serial` reports real throughput (#101);
- the `mc` in the image is `aursu/mc` `RELEASE.2026-11-30T08-55-22Z.aursu.1`;
  a crafted zstd response no longer crashes it (#105);
- MySQL notification target: the driver's changelog now names MySQL 8.0
  and MariaDB 10.11 as the minimum supported; MySQL 5.7 and MariaDB 10.6
  still work (tested, note 65);
- drive speedtest with a block size under 4 KiB reads through the page
  cache (`FADV_DONTNEED`) instead of `O_DIRECT` (dperf 0.7.1, note 65);
- the console's security response headers are unchanged (checked against
  `aursu.4`, note 62).

Not changed, found on the way: the MySQL target's `namespace` format
cannot create its table on MariaDB (10.6 and 10.11, error 1064); the
`access` format works (note 65).

## Vulnerability state

Run 2026-11-30 on `master` `4e237ad5c` (first run 2026-11-29 on
`147883b36`, the same results); `go.mod` and `go.sum` are the same on all
three commits, `6aed3348f` included. To be repeated on the tagged commit if
its Go code or modules differ.

| Check | Result |
|---|---|
| `govulncheck` v1.10.0, `./...`, Go 1.27.4 | **No vulnerabilities found** |
| UI audit: `yarn npm audit --recursive --environment production --no-deprecations` in `web-app/` of `aursu/console` `2466382726e0` (Node 26.13.1, corepack 0.36.0, yarn 4.18.1) | **No audit suggestions** |
| OSV, `github.com/minio/minio` | 15 CVEs in 28 entries. The 8 published since 2025-10 are the same as at `aursu.5`, **all fixed** (`fork/memory/server-cves-aistor-only.md`); the 7 older ones (2023-09 to 2025-04) are fixed in upstream releases before the fork's base. Nothing published since 2026-06-25; minio/minio's repository advisories: 27, the newest of 2026-04-25 |
| OSV, every module `go.mod` requires (274) | none |
| GitHub global database, Go | nothing published since 2026-11-24 (the newest are for modules we do not use or versions past the fix: etcd GHSA-3wh4 covers the server module `go.etcd.io/etcd/v3`, we use `api` and `client` 3.6.17; nats-server GHSA-p3j5 is fixed in 2.14.3, we have 2.15.3) |
| Library advisories, the 68 modules whose version changed since `aursu.5` | OSV and the GitHub global database: none. Repositories (identical on both runs): none for the versions in use, except jwx v2 GHSA-xwxv-2q49-qr35 and GHSA-4cf7-xm37-g63h, fixed only in v3/v4 (the only parser is minio/pkg's license check; note 58). jwx GHSA-fwxx-3x64-3p3m (2026-11-27) covers v3 and v4 only; bubbletea GHSA-qc58-pfg9-7pph covers `charm.land/bubbletea/v2` only |
| Base images in `Dockerfile.release` | all three pinned digests resolve in their registries (`docker buildx imagetools inspect`). `quay.io/rockylinux/rockylinux:9.9-minimal` and `:9-ubi-micro` still name the pinned digests; `golang:1.27.4` was rebuilt (the tag now names `sha256:5f1b98fa…`), the pinned `sha256:205c7636…` is still served |
| `mc` in the image | `buildscripts/install-mc.sh` pins `aursu/mc` `RELEASE.2026-11-30T08-55-22Z.aursu.1` / `564e91119e03` (#105). `govulncheck` v1.10.0, Go 1.27.4, run 2026-11-30 on that commit: **No vulnerabilities found**; module level only GO-2026-6107 (`go.etcd.io/etcd/client/pkg/v3` 3.5.19, unbounded TLS handshake goroutines), a package `mc` does not import. At `aursu.5` (upstream `RELEASE.2025-08-13T08-35-41Z`): 12 in 5 modules. The release image `ghcr.io/aursu/mc:RELEASE.2026-11-30T08-55-22Z.aursu.1` resolves to `sha256:3e6678ef…` |

## Check of the published image

On media-gw, with the image pulled from ghcr (2026-11-30, 13:44–14:50
UTC):

- `:<tag>` and `:latest` resolve to the same digest; the manifest is
  served to an anonymous token.
- `minio --version` prints the tag and `708d299bd`; `mc --version` prints
  `RELEASE.2026-11-30T08-55-22Z.aursu.1 (commit-id=564e9111…)`.
- **The Helm chart's command as uid 1000** (the chart's default
  `securityContext`), one node with four drives: the server starts, a
  bucket is created, a 3 MB object written and read back with the same
  SHA-256; no panic or fatal line in the log.
- **Drive speedtest** (#101), 64 MiB per drive: `--serial` measures on all
  four drives (about 3.6 GB/s read, 2.95 GB/s write each); parallel
  measures too.

Found on the way, not changed:

- `mc support perf` refuses an unregistered cluster ("Please register the
  cluster first by running 'mc license register'"): `aursu/mc` keeps
  upstream's SUBNET registration check, and SUBNET is MinIO's commercial
  service. It runs with the subcommand flags `--dev --airgap`
  (`mc support perf drive --dev --airgap --serial <alias>`). The check is
  upstream's since June 2022 (`80ae287b`) and is in
  `RELEASE.2025-08-13T08-35-41Z`, the `mc` of `aursu.5`: not new in this
  release. The fix belongs to `aursu/mc`.
- The first drive speedtest after a server start leaves one 2049-byte
  file named by a UUID in each drive's `.minio.sys/tmp`; later runs add
  none (the server moves `tmp` aside at its next start, read in
  `prepare-storage.go`, not measured). `aursu.5` does the same
  (same run, parallel mode), so it is not new; its writer was not traced.

## CI on the way

- #91, #94, #95, #97, #100, #101: 22/22. #97 after merging master: the
  resiliency job failed once in the known healing shape (red 0/0) and
  passed on the rerun; the others on the first attempt.
- #96 (note 61) addresses that flake's mechanism; #103 (note 67) removes
  its "form 3" at the origin.
- #103: 22/22 on the first attempt.
- #105: 23/23 on the first attempt (the GitHub Release job skips outside a
  tag). #104, #106, #107: documents and workflows, `[skip ci]`. VulnCheck
  green on `master` after each merge, last on `6aed3348f`.

## The tag push started nothing

The tagged commit is #108's merge, whose message carries `[skip ci]`
(the release text's pull request changes documents only). GitHub applies
the skip to every push-triggered workflow, the push of a tag included:
the tag push at 13:28 UTC started no run. "Release image" was then run by
hand on the tag ref (`gh workflow run release-image.yml --ref <tag>`); on
a tag ref `GITHUB_REF_TYPE` is `tag`, so it built, checked, published and
called "GitHub Release" as a tag push would. Its first attempt failed in
the build: `proxy.golang.org` reset the module downloads (HTTP/2 stream
`INTERNAL_ERROR` on `minio/pkg` v3.1.3 and `participle` v0.7.1); the
rerun of the failed job passed. `fork/releases/README.md` now says so.

## Pull requests

- #108, before the tag: `fork/releases/aursu.6.md`, this report as a
  draft, and plan 04's "Fixed along the way" (#101, #103, #105 in
  `aursu.6`).
- After the tag: `helm/minio` defaults to this release's image for the
  server and `mc` (chart 5.4.2; `helm lint` clean, `helm template` names
  `ghcr.io/aursu/minio:RELEASE.2026-11-30T13-28-00Z.aursu.6` for both);
  the compose example in `docs/orchestration/docker-compose` follows the
  chart; this report completed; the `[skip ci]` rule in
  `fork/releases/README.md`.
