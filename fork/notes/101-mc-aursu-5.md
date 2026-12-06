# 101 — mc pinned to aursu/mc aursu.5, console to the commit naming it

Date: 2026-12-05.

## What

- `buildscripts/install-mc.sh`: the default pin moves from aursu.4
  (`80b0637a`, note 81) to **`RELEASE.2026-12-05T17-47-52Z.aursu.5`**
  (`f10820c7`).
- `go.mod`:
  - `replace github.com/minio/mc => github.com/aursu/mc
    v0.0.0-20261205173720-f10820c7c25d`;
  - `replace github.com/minio/console => github.com/aursu/console
    v1.7.7-0.20261205203550-5fffb7b1d96d`, the merge of aursu/console #37
    (its note 25), whose own `replace` of mc moves to aursu.5. Before:
    `e5e512c34909` (note 89).

  `go mod tidy` moves nothing else; `go.sum` changes only in the mc and
  console lines.
- `fork/memory/minio-images-removed.md` names the new `ghcr.io/aursu/mc`
  image.

## Why

aursu/mc aursu.5 (its note 15) fixes `mc admin prometheus metrics
<alias> --json`, which panicked with "Invalid name validation scheme
requested: unset". It does so by moving mc to the madmin-go and msgp forks
that the server already uses (notes 93, 98). With it, `/usr/bin/mc` in the
server image no longer panics on that command. Its msgpack decoders are
also bounded as the server's are.

Pinning the console commit that names the same mc keeps the server, the
console and `/usr/bin/mc` on one mc release, as note 89 did for aursu.4.

**The server binary does not change in substance:**

- Between aursu.4 and aursu.5, mc's Go code changes only in a new test
  (`cmd/admin-prometheus-metrics_test.go`). Its `go.mod` gains the two
  `replace` lines and raises `tinylib/msgp` to v1.6.5 and `philhofer/fwd`
  to v1.2.0. The server already requires msgp v1.6.5 and fwd v1.2.1, and
  already carries the same two `replace` lines. A dependency's `replace` does not
  apply to the main module anyway.
- Between the two console pins, console's `api/` and `web-app/build/` are
  identical: `git diff e5e512c3 5fffb7b1 -- api/ web-app/build/` is empty.
  #37 changes only console's `go.mod`, `go.sum` and its note.

What changes in the binary is the mc and console module versions recorded
in its build information.

## Alternatives rejected

- **Pin mc only and leave the console at `e5e512c3`**: the binary would be
  the same, but the release would name a console commit whose `go.mod`
  points to a different mc. Note 89 removed exactly that kind of mismatch.

## Tests

On the build server, `golang:1.27.4`, `GOTOOLCHAIN=local`:

- `go mod tidy` after the two `replace` changes: only the mc and console
  lines move; `go build ./...` clean.
- `go build ./...`, `go vet ./cmd/` clean on the release branch rebased
  on `master` with #149–#151.
- `install-mc.sh` with its default pin: `mc version
  RELEASE.2026-12-05T17-47-52Z.aursu.5 (commit-id=f10820c7c25d…)`, go1.27.4,
  `vcs.revision=f10820c7…`, `vcs.modified=false`: the same line as the
  published `ghcr.io/aursu/mc:RELEASE.2026-12-05T17-47-52Z.aursu.5` binary
  (digest `sha256:5450d29a…`).

The CI of this pull request runs every suite that installs `mc` with this
script, and the `Release image` job builds the server image with it.
