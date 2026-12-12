# 19 — Release RELEASE.2026-12-11T23-52-10Z.aursu.14

Date: 2026-12-12 (the tag carries the UTC time 2026-12-11 23:52).

| | |
|---|---|
| Tag | `RELEASE.2026-12-11T23-52-10Z.aursu.14` (annotated) on `master` `c329ca521` (#202's merge) |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-12-11T23-52-10Z.aursu.14`, also `:latest` |
| Digest | `sha256:bebfa4630c812395240cc8159c8b9286368c5023a6180b377beec35925dbeb94` (both tags) |
| Package | public: the manifest is served to an anonymous token (HTTP 200) |
| `minio --version` | `minio version RELEASE.2026-12-11T23-52-10Z.aursu.14 (commit-id=c329ca52104f72e62a7fe3475428ccf9736a581f); go1.27.5 linux/amd64` |
| Workflow | "Release image" run `48901389071`, started by the tag push: build, check, publish; GitHub Release; "Release binaries" (build, check on arm64, attach); all green on the first attempt |
| GitHub Release | created by the run, title and text from `fork/releases/aursu.14.md`; latest |
| Binaries | `minio-linux-amd64` (122 716 320 bytes), `minio-linux-arm64` (114 294 944 bytes), each with `.sha256sum` and `.minisig` |
| Since `aursu.13` | #191–#202 |
| Console | `aursu/console` `1d4c91ddb954371eee84bebc87835afb41a59391` (console #42: its mc `replace`, x/net v0.64.0, x/crypto v0.60.0, Go 1.27.5) |
| `mc` | `aursu/mc` `RELEASE.2026-12-11T18-12-32Z.aursu.8` / `0cb64b14` |

## What is in it

A security release. The release text (`fork/releases/aursu.14.md`) has the
details, the changes a deployment may notice and the upgrade notes; in short:

- Policy condition values come only from where the server takes the value it
  acts on; `.minio.sys` and `minio` are refused as a copy source and by batch
  jobs (#192, note 132).
- The site replication `devnull` and `netperf` endpoints need an admin
  signature (#193, note 133).
- S3 permission checks: GOVERNANCE release, the replication marker, existence
  lookups, zip archives, POST conditions and fan-out lists (#196, note 134).
- OpenID: per-provider key sets, the token's issuer, userinfo, `exp`, MinIO's
  own claims, removed users' credentials (#197, note 135); named providers
  keep their own issuer, a Keycloak 404 removes nobody (#200, note 138).
- Access keys of root and other users, session policies on update, own-account
  checks, speedtest, metadata import (#199, note 137).
- Go 1.27.5, golang.org/x/net v0.64.0, x/crypto v0.60.0 (#198, note 136).
- Documentation of the condition values, the replication marker, access key
  management and the OpenID issuer (#201, #202).
- The bundled `mc` is aursu.8, console `1d4c91dd` (#202, note 139).
- Chart 5.4.9 and report 18 (#191); notes 10 and 11 corrected (#194, #195).

## Checklist before the tag (`fork/releases/README.md`)

Run on `release/aursu.14` `3f2908609` (#202's head) and, for 1 and 5, again
on `master` `c329ca521`, the commit under the tag; its tree is identical to
`3f2908609`. Since aursu.13, `go.mod` changed in the toolchain (go1.27.5),
golang.org/x/net and x/crypto, and the mc and console `replace`s;
`Dockerfile.release` only in the Go build image (1.27.5).

| Check | Result |
|---|---|
| 1. `govulncheck` v1.10.0 `./...`, Go 1.27.5, on `c329ca521` | **No vulnerabilities found**; `go mod verify`: all modules verified; build OK |
| 2. UI audit, `yarn npm audit --recursive --environment production --no-deprecations`, `aursu/console` `1d4c91ddb954371eee84bebc87835afb41a59391` `web-app/` (Node 26.13.1, corepack 0.36.0) | **No audit suggestions** (`web-app/` unchanged since `99b71a9d`) |
| 3. OSV, `github.com/minio/minio` | 28 entries, 15 CVEs, unchanged |
| 3. OSV, all 278 `go.mod` modules and the `replace` targets | none |
| 4. Libraries moved since aursu.13 | golang.org/x/net v0.63.0 → v0.64.0, x/crypto v0.59.0 → v0.60.0 (#198), and the aursu/mc and aursu/console pins (own forks); GitHub global Go advisories published since 2026-12-10: none in `go.sum` |
| 5. Base images | the three pinned digests resolve (`9-ubi-micro@sha256:56beb286…`, valid until the Sunday 2026-12-13 rebuild); checked again right before the tag |
| 6. Release text | `fork/releases/aursu.14.md` in `master` (#202); the merge commit has no skip-ci marker |
| 7. `mc` | aursu/mc aursu.8 (`0cb64b14`); `govulncheck`: no vulnerabilities found; `install-mc.sh` builds it |

## CI on the way

#191–#202: 22 checks on each pull request; #198 and #202, which touch the
Go build image or `install-mc.sh`, 25, with "Release image" building and
checking the image and the two tag-only jobs skipped. Every check green,
except on #194 and #195, which change only `fork/notes/10-prometheus.md` and
`fork/notes/11-resiliency-init-window.md`: on #194 "Test IAM import in new
cluster with opendid configurations" failed, on #195 "Upgrade from
RELEASE.2024-10-13T13-34-11Z" was cancelled. Both jobs were green on every
later pull request (#196–#202).

## Check of the published release

On the build server, everything downloaded from GitHub and ghcr:

- `:<tag>` and `:latest` resolve to the same digest; the manifest is served
  to an anonymous token. Image size 244 MB.
- `minio --version` prints the one line with the tag and `c329ca521`; the
  bundled `mc --version` names aursu/mc aursu.8 and `0cb64b14`.
- **Binaries**: `sha256sum -c` OK for both; `minisign -V` with the public
  key `RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16` verified,
  trusted comment `minio-linux-<arch> RELEASE.2026-12-11T23-52-10Z.aursu.14`
  for both. `minio-linux-amd64` is byte-identical to `/usr/bin/minio` of
  the image (sha256
  `6e5d07fb9d9bbeb091db43131b432e07b392cb7b4c34cc4be9452b5aa16f6a2c`).
- **Update information:** after the Pages run (`48903579487`, started by
  hand: no scheduled run came after the tag),
  `aursu.github.io/server/minio/release/linux-<arch>/minio.sha256sum` names
  this release for amd64 and arm64 (`x-cache: MISS`), each with its
  binary's sha256.
- **Self-update from aursu.13:** the aursu.13 binary from its GitHub
  Release, four drives (each a mount of its own), uid 1000, aursu/mc aursu.8:
  `mc admin update` reports "upgraded server from 2026-12-10T11:34:10Z to
  2026-12-11T23-52-10Z", the server is online again, the binary on disk is
  the aursu.14 one.
- **Earlier releases' exploits on the published image**
  (`fork/test/exploits/*/e2e.sh`; this release adds none, its fixes were
  measured on the branches):
  - `post-form-budget` (990 fields of 1 MiB, one request, 4 GB): +24.1 MB,
    400 `MalformedPOSTRequest`, connection reset while sending; as with
    note 116.
  - `fanout-entry-count` (`entries`, 20 967 424-byte list, one request,
    4 GB): +66.5 MB, 400 `AuthorizationQueryParametersError`; as with note
    106.
  - `fileinfo-blocksize` (four nodes, from the repository root at `c329ca521`):
    `WriteMetadata` with `BlockSize 0` refused on all 6 drives ("invalid
    version entry generated"); an anonymous GET through each node 200,
    1 MiB; `mc admin heal` no panic; 300 s quiet for the scanner, no
    restart, no panic; `CheckParts` "file is corrupted"; the object can be
    deleted. As with note 52.
  - `fanout-empty-list`, `post-quota`, `post-retention`: their client
    (`fanout-empty-list/fanout_empty.py`) signs a policy that does not name
    the `x-minio-fanout-list` field, so since #196 every fan-out POST of
    these tests is refused with 403 "Each form field that you specify in a
    form must appear in the policy" before the code they test runs. With a
    copy of the client that adds `["starts-with", "$x-minio-fanout-list",
    ""]` and, for a fan-out POST, `["starts-with", "$key", ""]` in place of
    the `$key` equality: a one-entry list is stored; lists `}` and `]` get
    400 `MalformedPOSTRequest`; a 2 MiB fan-out into a 1 MiB hard quota
    gets 400 `XMinioAdminBucketQuotaExceeded`, nothing stored; both fan-out
    entries get the bucket's GOVERNANCE default retention and cannot be
    deleted without the bypass. The client in the repository is unchanged.

## After the tag

- The chart (`helm/minio`, version 5.4.10) and the docker-compose example
  default to this release (this pull request).
- `aursu/operator`: this release becomes the default MinIO image of `.9`,
  in the Operator's own release work.
