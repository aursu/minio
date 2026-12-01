# 75 — mc from aursu/mc in the binary too; mc pinned to aursu.3

Date: 2026-12-01.

## What

1. **`go.mod`:** `replace github.com/minio/mc => github.com/aursu/mc
   v0.0.0-20261201081516-19557a5cc83a`, the commit of aursu/mc's release
   `RELEASE.2026-12-01T08-16-46Z.aursu.3`. The `require` line keeps
   upstream's pseudo-version, the same way as for the console. `go mod tidy`
   changes nothing else.
2. **`buildscripts/install-mc.sh`:** the default pin moves from aursu.2
   (`e95ae707`, note 72) to **aursu.3** (`19557a5c`). The build method is
   unchanged (note 69).
3. `fork/memory/minio-images-removed.md` names the new `ghcr.io/aursu/mc`
   image.

## Why

There are two copies of mc in the server image, and until now only one of
them came from the fork:

- `/usr/bin/mc`, built by `install-mc.sh` from aursu/mc (notes 69, 72);
- mc's code linked into `minio` itself: the embedded console imports
  `github.com/minio/mc/cmd` and `pkg/probe` for object browsing, upload,
  delete and watch. That came from upstream's archived repository
  (`77f82e18`).

aursu/console #33 (its note 21) replaces mc with aursu/mc, but a `replace`
applies only in the main module: the server, which builds the console as a
dependency, needs its own line. With it, a fix made in aursu/mc reaches
both copies through a pin bump here.

aursu.3 (aursu/mc #14, its note 10) moves the etcd client from 3.5.19 to
3.6.17, the version this server already builds. It closes GO-2026-6107,
which mc could not reach. The server's `go.mod` already had etcd 3.6.17,
so the `replace` moves no other module.

In the code the console calls, aursu/mc differs from upstream `77f82e18`
only by mechanical lint fixes (aursu/mc note 02). The `DualStack` field
that was removed from `cmd/update-main.go` has had no effect since Go 1.12.

## Alternatives rejected

- **Leave the linked copy on upstream.** The server would ship two mc
  versions, and a fix in aursu/mc would miss the one inside `minio`.
- **Pin the replace to the console's choice.** Go does not let a
  dependency's `replace` act in the main module; the line has to be here.

## Tests

On the build server, `golang:1.27.4`, `GOTOOLCHAIN=local`:

- `go build`, `go vet ./cmd/ ./internal/handlers/`: clean; `govulncheck`
  v1.10.0 `./...`: no vulnerabilities found.
- `go version -m minio`: `github.com/minio/mc => github.com/aursu/mc
  v0.0.0-20261201081516-19557a5cc83a`.
- `install-mc.sh` with its default pin: `mc version
  RELEASE.2026-12-01T08-16-46Z.aursu.3 (commit-id=19557a5cc83a…)`, the
  same line as the published `ghcr.io/aursu/mc:RELEASE.2026-12-01T08-16-46Z.aursu.3`
  (digest `sha256:25cd4fc7…`); `vcs.revision=19557a5c…`,
  `vcs.modified=false`; the help has no lines about SUBNET.

The CI of this pull request runs every suite that installs `mc` with this
script, and the `Release image` job builds the server image with it.
