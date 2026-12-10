# 17 — Release RELEASE.2026-12-09T17-46-39Z.aursu.12

Date: 2026-12-09.

| | |
|---|---|
| Tag | `RELEASE.2026-12-09T17-46-39Z.aursu.12` (annotated) on `master` `89ee24cfc` (#180's merge) |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-12-09T17-46-39Z.aursu.12`, also `:latest` |
| Digest | `sha256:61f226ba87b9cb30031582da7e2be7c029fea8494edce932b8a94483df577a2d` (both tags) |
| Package | public: the manifest is served to an anonymous token (HTTP 200) |
| `minio --version` | `minio version RELEASE.2026-12-09T17-46-39Z.aursu.12 (commit-id=89ee24cfc7137c77e2ab671f890387d4b3b4d01c); go1.27.4 linux/amd64` (one line since this release) |
| Workflow | "Release image" run `48365781102`, started by the tag push: build, check, publish; GitHub Release; "Release binaries" (build, check on arm64, attach); all green on the first attempt |
| GitHub Release | created by the run, title and text from `fork/releases/aursu.12.md`; latest |
| Binaries | `minio-linux-amd64` (122 572 960 bytes), `minio-linux-arm64` (114 163 872 bytes), each with `.sha256sum` and `.minisig` |
| Since `aursu.11` | #177–#180 |
| Console | `aursu/console` `400906e422932034e8a2e4857904acd5b1ea41f3` (console #39: its mc `replace` only) |
| `mc` | `aursu/mc` `RELEASE.2026-12-09T11-44-12Z.aursu.6` / `3f69bc89` |

## What is in it

The release text (`fork/releases/aursu.12.md`) has the details; in short:

- `minio --version` prints one line; `-vv` the old first two lines,
  `-vvv` the old four lines byte for byte, `--copyright` the license and
  copyright (#178, note 123). The release checks read the line without
  `| head -n 1`.
- The bundled `mc` is aursu/mc aursu.6 (#179, note 124): `mc support
  inspect` works in the image (it exited without `SHELL` and `ps`), `mc
  --version` follows the same scheme, mc's madmin-go and msgp are the
  server's.
- Chart 5.4.7 and report 16 (#177).

The server binary changes only in the version output; console and mc code
the server links is otherwise unchanged (note 124). **Corrected 2026-12-10:**
the version change also changed the command line. An unknown sub-command
prints the help and exits 0 instead of 1, and `-vv`, `-vvv` or
`--copyright` given with a sub-command run it (note 126). `-v` with a
sub-command prints the version and exits 0 without running it, and so do
`-v -vv`, `-v -vvv`, `-v --copyright` with one (note 128). All fixed in
aursu.13. The server also keeps #170's `s3:PutObjectRetention` check on POST
(note 125).

## Checklist before the tag (`fork/releases/README.md`)

Run on `master` `cba611188`; #180 (the release text) merged after it.
`go.mod` changed since aursu.11 only in the mc and console `replace`s;
`Dockerfile.release` is unchanged.

| Check | Result |
|---|---|
| 1. `govulncheck` v1.10.0 `./...`, Go 1.27.4 | **No vulnerabilities found** |
| 2. UI audit, `yarn npm audit --recursive --environment production --no-deprecations`, `aursu/console` `400906e422932034e8a2e4857904acd5b1ea41f3` `web-app/` (Node 26.13.1, corepack 0.36.0) | **No audit suggestions** |
| 3. OSV, `github.com/minio/minio` | 28 entries, 15 CVEs, unchanged |
| 3. OSV, all 278 `go.mod` modules and the `replace` targets | none |
| 4. Libraries moved since aursu.11 | only the aursu/mc and aursu/console pins (own forks); GitHub global Go advisories published since 2026-12-08: 4 packages, none in `go.sum` |
| 5. Base images | the three pinned digests resolve (`9-ubi-micro@sha256:56beb286…`, valid until the Sunday rebuild); checked again right before the tag |
| 6. Release text | `fork/releases/aursu.12.md` in `master` (#180); the merge commit has no skip-ci marker |
| 7. `mc` | aursu/mc aursu.6 (`3f69bc89`); `govulncheck`: no vulnerabilities found |

## CI on the way

#177–#179: all jobs green (#178 and #179: 22 and 23 checks, resiliency
21/21 each); #180 text only.

## Check of the published release

On the build server, everything downloaded from GitHub and ghcr:

- `:<tag>` and `:latest` resolve to the same digest; the manifest is served
  to an anonymous token. Image size 244 MB.
- `minio -v` prints the one line with the tag and `89ee24cfc`; `-vv`,
  `-vvv`, `--copyright` as designed; the bundled `mc -v` prints aursu/mc
  aursu.6 and `3f69bc89`. **Corrected 2026-12-10:** checked without
  arguments only; with a sub-command they misbehave (see above).
- **Binaries**: `sha256sum -c` OK for both; `minisign -V` with the public
  key `RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16` verified,
  trusted comment `minio-linux-<arch> RELEASE.2026-12-09T17-46-39Z.aursu.12`
  for both. `minio-linux-amd64` is byte-identical to `/usr/bin/minio` of
  the image (sha256 `b974c0f3…`).
- **Update information:** after the Pages run (`48368738833`),
  `aursu.github.io/server/minio/release/linux-<arch>/minio.sha256sum` named
  this release about a minute after the run finished (deploy delay; then
  `x-cache: MISS`).
- **Self-update from aursu.11:** the aursu.11 binary from its GitHub
  Release, four drives, uid 1000: `mc admin update` reports "upgraded
  server from 2026-12-09T01:05:51Z to 2026-12-09T17-46-39Z", the server is
  online again, the binary on disk is the aursu.12 one.
- **This release's fix on the published image:** `docker exec <container>
  mc support inspect <alias>/<bucket>/<object>/xl.meta` exits 0 and writes
  the encrypted file; the image has no `ps` and no `SHELL`.

## After the tag

- The chart (`helm/minio`, version 5.4.8) and the docker-compose example
  default to this release (this pull request).
- `aursu/operator`: `DefaultMinIOImage` to this release is left to the
  operator's own work.
