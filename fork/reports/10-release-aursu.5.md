# 10 — Release RELEASE.2026-11-29T10-41-09Z.aursu.5

Date: 2026-11-29.

| | |
|---|---|
| Tag | `RELEASE.2026-11-29T10-41-09Z.aursu.5` (annotated) on `master` `757691e21` (#90's merge) |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-11-29T10-41-09Z.aursu.5`, also `:latest` |
| Digest | `sha256:7d07ea998a3a43fefe9809400db6c0223693ea67da0d130e4f1a52c6feacb8e4` (both tags) |
| Package | public: the manifest is served to an anonymous token (HTTP 200) |
| `minio --version` | `RELEASE.2026-11-29T10-41-09Z.aursu.5 (commit-id=757691e216107ebd2f8b001371c093700faae37d)`, `go1.27.4 linux/amd64` |
| Workflow | "Release image" run `46253533475`: build, version stamp, console login through Keycloak, publish; all green |
| GitHub Release | created by "GitHub Release" (#89), run by hand because the image run started before #89 was merged; its text is rewritten from `fork/releases/aursu.5.md` by this pull request's follow-up run |
| Since `aursu.4` | #66 (with #68, #69, #72), #74 (with #75–#77), #78, #79, #80–#90 |
| Dependencies | plan 04 step 2.4, groups 1, A–G (plan 04 status); console still `aursu/console` `7832665c91d3` |

## The first tag did not build

The first tag, `RELEASE.2026-11-29T10-27-41Z.aursu.5` on `eb616c59e`,
failed in the image workflow (run `46252427959`, 22 s):
`quay.io/rockylinux/rockylinux:9-ubi-micro@sha256:9d483f0d…: not found`.
Rocky rebuilt the `9-ubi-micro` tag that morning (08:22 UTC) and quay
deleted the manifest the tag no longer named; the image had been built
from cache on the build server the night before. No image was published.

- #90 (note 57) pinned the tag's new list digest (Rocky Linux 9.9). Its
  pull-request run built and checked the image before the new tag.
- The old tag was deleted and the release tagged again on `757691e21`.
  No Go code changed between the two commits (only `Dockerfile.release`
  and note 57).
- The lasting answer, a mirror of the base images in `ghcr.io/aursu`, is
  open (note 57).

## What is in it

### Security

- **Object metadata from another node is checked before use** (#83,
  note 52; plan 04 phase 4 item 7). A holder of the internode token
  could store an object version with erasure block size 0 or
  `MaxInt64`, or a negative part size. Every later GET and heal of the
  object ended the process: on a 4-node `aursu.4` cluster, one anonymous
  GET through each node took down all four. The live exploit is in
  `fork/test/exploits/fileinfo-blocksize/`.
- **pkg/sftp 1.13.13** (#85, note 53): GHSA-2cq8-f6vp-3rjq, an
  authenticated SFTP user crashed the server by pipelining OPEN and READ
  (reproduced against `aursu.4`: exit 2 after 10 min 53 s; the branch
  held 20 min); and an unbounded `extended_count` allocation.
- **go-ldap 3.4.15, asn1-ber 1.5.8** (#85): panics on malformed LDAP
  responses.
- **go-sql-driver/mysql 1.10.2** (#66, note 43): GHSA-9qjq-77h9-895w, a
  spoofed MySQL server crashed the client.
- **apache/thrift 0.24.0** (#88, note 55): CVE-2026-43871 in Parquet
  metadata decoding, reachable only with `MINIO_API_SELECT_PARQUET=on`;
  CVE-2026-41602 (TFramedTransport) does not apply.

### Fixed before any release

- FTP resumed downloads (`REST` then `RETR`) returned a truncated file
  with 226 after minio-go 7.4.1 (#80); fixed by #84 (note 54).
- MinIO tier uploads of one part lost their CRC32C with minio-go ≥ 7.0.95;
  fixed in #80 itself (note 48).

### Dependencies

Plan 04 step 2.4 (notes 16, 40–51, 53, 55): leaf modules; compress,
highwayhash, reedsolomon, pgzip, msgp, xxh3; the notification targets;
prometheus; etcd 3.6; tiering SDKs; minio-go 7.4.1 and madmin-go;
minio/pkg stays at 3.1.3; sio and kms-go; SFTP, FTP, LDAP, OIDC and mTLS
libraries; thrift. Group H (indirect modules) is open.

### Repository

- Upgrade tests start from 2024-10-13, 2025-03-12 and 2025-04-22, not
  2019 (#78, note 38); the upgrade test's cleanup is scoped to its own
  project (#79, note 39).
- GitHub Release objects from the release workflow (#89, note 56).
- Fork orientation, memory and plan status brought up to date (#86, #87).

## Changes that clients and operators see

The public list is in `fork/releases/aursu.5.md` (the GitHub Release
text). In short:

- an object with invalid metadata on every drive: GET and heal answer an
  error; remove it with `mc rm --force`;
- Kafka speaks protocol 2.8.0 by default;
- PostgreSQL `sslmode=verify-ca` no longer checks the host name;
- Prometheus 3 scrapes get text format 1.0.0;
- replication, batch replication and the S3 tier over http sign
  `Content-Type`;
- FTP: transfers without `AUTH TLS` on a TLS server, `MLST`, multi-line
  `STAT`.

## Vulnerability state at the tag

| Check | Result |
|---|---|
| `govulncheck` v1.10.0, `./...`, Go 1.27.4, on `eb616c59e` (no Go code changed up to the tag) | **No vulnerabilities found** |
| UI audit | not repeated at the tag (the console is the commit audited for `aursu.2`). **Run 2026-11-29 after the tag:** `yarn npm audit --recursive --environment production --no-deprecations` on `aursu/console` `7832665c91d3` (Node 26.13.1, yarn 4.18.1): **No audit suggestions**. From now on run at every release (`fork/releases/README.md`) |
| OSV, `github.com/minio/minio` | the same 8 CVEs, **all fixed**; nothing published since 2026-06-25 |
| Library advisories outside OSV | pkg/sftp GHSA-2cq8 and mysql GHSA-9qjq were in neither OSV nor the GitHub database at merge time; both fixed here |

## Check of the published image

On media-gw, with the image pulled from ghcr:

- **The exploit** (`fork/test/exploits/fileinfo-blocksize/e2e.sh`, 4
  nodes x 2 drives, started 11:05 UTC): every `WriteMetadata` with
  block size 0 refused ("invalid version entry generated"); every
  anonymous GET 200 with the whole object; `CheckParts` with block size 0
  answered "file is corrupted"; no node restart, no runtime panic in any
  log.
- **The Helm chart's command as uid 1000** (the chart's default
  `securityContext`): the server starts, a bucket is created, an object
  written and read back.
- `minio --version` prints the tag and `757691e21`.

## CI on the way

- Every pull request since `aursu.4` passed its full CI except the
  resiliency healing job, a known flake (memory `minio-fork-ci-gotchas`):
  #84 failed it three times on the same base on which #85 passed 21/21.
- Measured on the build server before the tag, 4 runs each: `aursu.4`
  3/4 clean, master `28306cbfa` 2/4 clean, the same shapes. A bisect with
  8 runs per point (`aursu.4`, before #83, with #83, with #82) is running;
  a regression it finds is fixed in `aursu.6`.

## Also in this pull request

- `helm/minio`: defaults to this release's image for the server and
  `mc` (chart 5.4.1); `helm lint` clean, `helm template` names
  `ghcr.io/aursu/minio:RELEASE.2026-11-29T10-41-09Z.aursu.5`.
- `fork/releases/aursu.1`–`aursu.5`: the public Release texts, without the
  internal plan's vocabulary; `github-release.yml` reads them and can
  rewrite an existing Release (note 56, follow-up).
