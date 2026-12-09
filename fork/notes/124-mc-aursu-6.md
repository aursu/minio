# 124 — mc pinned to aursu/mc aursu.6, console to the commit naming it

Date: 2026-12-09.

## What

- `buildscripts/install-mc.sh`: the default pin moves from aursu.5
  (`f10820c7`, note 101) to **`RELEASE.2026-12-09T11-44-12Z.aursu.6`**
  (`3f69bc89`). Its last line logs the whole `mc --version` output instead
  of `| head -n 1`: with aursu.6 that output is one line.
- `go.mod`:
  - `replace github.com/minio/mc => github.com/aursu/mc
    v0.0.0-20261209112814-3f69bc89b5d4`;
  - `replace github.com/minio/console => github.com/aursu/console
    v1.7.7-0.20261209121646-400906e42293`, the merge of aursu/console #39
    (its note 27), whose own `replace` of mc moves to aursu.6. Before:
    `35e17aadd7bfc5f034900ff5b0fc5613795a06c1`.

  `go mod tidy` moves nothing else; `go.sum` changes only in the mc and
  console lines.
- `fork/memory/minio-images-removed.md` names the new `ghcr.io/aursu/mc`
  image.

## Why

aursu/mc aursu.6 changes for users of `/usr/bin/mc` in the server image:

- `mc support inspect` works in the image. It used to exit before any
  request ("Cannot determine shell type and no SHELL environment variable
  found"): the image has no `ps` and nothing exports `SHELL` (mc note 17).
- `mc --version` is one line, like `minio --version` since note 123;
  `-vv`, `-vvv` and `--copyright` print the rest, `-vvv` the old output
  byte for byte (mc note 18).
- mc's own madmin-go and msgp `replace`s are the server's (mc note 16).

Pinning the console commit that names the same mc keeps the server, the
console and `/usr/bin/mc` on one mc release, as notes 89 and 101 did.

**The server binary does not change in substance:**

- Between the two console pins only console's `go.mod`, `go.sum` and its
  note change (`git diff 35e17aadd7bfc5f034900ff5b0fc5613795a06c1 400906e422932034e8a2e4857904acd5b1ea41f3`).
- Between aursu.5 and aursu.6, mc's Go code changes in `cmd/main.go` (the
  version text, the shell lookup) and `cmd/support-inspect.go`, plus tests.
  The server links mc's `cmd` package through the console, but the console
  calls neither the version printer nor `support inspect`; they run only
  in the mc binary.

What changes in the server binary is the mc and console module versions
recorded in its build information.

## Not changed

`Dockerfile.release` names the checksum files with `--version | head -n 1
| cut -d ' ' -f 3` for `minio` and `mc`: the third field is the release tag
in the old and the new first line alike.

## Checks

On a Linux build host with `golang:1.27.4`:

- `go build ./...`, `go vet ./cmd/`, `go mod verify`: ok; govulncheck
  v1.10.0: no vulnerabilities found.
- `buildscripts/install-mc.sh /tmp/mc` builds the pinned release and logs
  `install-mc: mc version RELEASE.2026-12-09T11-44-12Z.aursu.6
  (commit-id=3f69bc89…); go1.27.4 linux/amd64`; `mc -vvv` prints the old
  four lines.
- The image is built and smoke-tested by "Release image" on this pull
  request (it watches `install-mc.sh`).
