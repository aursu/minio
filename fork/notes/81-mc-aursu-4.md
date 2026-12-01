# 81 — mc pinned to aursu/mc aursu.4: mc update from the fork

Date: 2026-12-01.

## What

- `buildscripts/install-mc.sh`: the default pin moves from aursu.3
  (`19557a5c`, note 75) to **`RELEASE.2026-12-01T13-56-00Z.aursu.4`**
  (`80b0637a`).
- `go.mod`: `replace github.com/minio/mc => github.com/aursu/mc
  v0.0.0-20261201135256-80b0637a726c`. The mc code that the console links
  into `minio` comes from the same release as `/usr/bin/mc`. `go mod tidy`
  moves nothing else.
- `fork/memory/minio-images-removed.md` names the new `ghcr.io/aursu/mc`
  image.

## Why

aursu/mc aursu.4 is the first mc that can update itself (aursu/mc #18, its
note 13). It reads its release information from
`aursu.github.io/client/mc/release/`, downloads the GitHub Release asset,
and always checks the minisign signature with the fork's key. That is the
same scheme the server got in note 78 (#118). aursu.3 and older still
query `dl.min.io`. The release also carries signed Linux binaries.

The change in the code that the console calls is none: aursu/mc between
aursu.3 and aursu.4 changes only `cmd/update-main.go`, `cmd/main.go`
(update), workflows and documents. Its `go.mod` is unchanged.

Inside the server image, `mc update` prints
`docker pull ghcr.io/aursu/mc:<tag>` and stops (aursu/mc note 13). The
image is updated as a whole.

## Alternatives rejected

- **Keep aursu.3 until the next mc code change**: the server, the
  console and `/usr/bin/mc` would name different mc releases (as in note
  75), and the image would ship an `mc update` that queries a dead host.

## Tests

On the build server, `golang:1.27.4`, `GOTOOLCHAIN=local`:

- `go build`, `go vet ./cmd/ ./internal/handlers/`: clean; `govulncheck`
  v1.10.0 `./...`: no vulnerabilities found.
- `install-mc.sh` with its default pin: `mc version
  RELEASE.2026-12-01T13-56-00Z.aursu.4 (commit-id=80b0637a726c…)`, the
  same line as the published `ghcr.io/aursu/mc:RELEASE.2026-12-01T13-56-00Z.aursu.4`
  (digest `sha256:5af95936…`); `vcs.revision=80b0637a…`,
  `vcs.modified=false`; the help has no lines about SUBNET.

The CI of this pull request runs every suite that installs `mc` with this
script, and the `Release image` job builds the server image with it.
