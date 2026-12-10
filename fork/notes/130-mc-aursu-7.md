# 130 — mc pinned to aursu/mc aursu.7, console to the commit naming it

Date: 2026-12-10.

## What

- `buildscripts/install-mc.sh`: the default pin moves from aursu.6
  (`3f69bc89`, note 124) to **`RELEASE.2026-12-10T01-45-37Z.aursu.7`**
  (`c07ce50116495e065e42e40e2d0d3cadde2028d9`).
- `go.mod`:
  - `replace github.com/minio/mc => github.com/aursu/mc
    v0.0.0-20261210010800-c07ce5011649`;
  - `replace github.com/minio/console => github.com/aursu/console
    v1.7.7-0.20261210063353-99b71a9d99f8`, the merge of aursu/console #40
    (its note 28), whose own `replace` of mc moves to aursu.7. Before:
    `400906e422932034e8a2e4857904acd5b1ea41f3`.

  `go mod tidy` moves nothing else; `go.sum` changes only in the mc and
  console lines.
- `fork/memory/minio-images-removed.md` names the new `ghcr.io/aursu/mc`
  image.

## Why

aursu/mc aursu.7 changes for users of `/usr/bin/mc` in the server image:

- `-v`, `--version`, `-vv`, `-vvv` and `--copyright` followed by a command
  or argument exit 1 with "`<command>`: -v, -vv, -vvv and --copyright take
  no command or argument". Before, `mc -v ls` printed the version and ran
  nothing, and `mc -vv ls` ran `ls` (mc notes 19, 20). As with every error
  of mc's `Before`, the message is printed twice.
- `-vv`, `-vvv` and `--copyright` no longer create or migrate `~/.mc`, so
  they work with a read-only home, as `-v` did (mc note 20).

Pinning the console commit that names the same mc keeps the server, the
console and `/usr/bin/mc` on one mc release, as notes 89, 101 and 124 did.

**The server binary does not change in substance:**

- Between the two console pins only console's `go.mod`, `go.sum` and its
  note change (`git diff 400906e422932034e8a2e4857904acd5b1ea41f3 99b71a9d99f885ddc1bd7f2abc96dd880df58262`).
- Between aursu.6 and aursu.7, mc's Go code changes only in `cmd/main.go`
  (the version flags), plus tests. The server links mc's `cmd` package
  through the console, but the console does not run mc's application
  (`registerBefore`, the version flags); they run only in the mc binary.

What changes in the server binary is the mc and console module versions
recorded in its build information.

## Not changed

`Dockerfile.release` names the checksum files with `--version | head -n 1
| cut -d ' ' -f 3` for `minio` and `mc`: `mc --version` is still one line
with the release tag in the third field.

## Checks

On a Linux build host with `golang:1.27.4`:

- `go mod tidy`, `go mod verify`, `go build ./...`, `go vet ./cmd/`: ok;
  govulncheck v1.10.0: no vulnerabilities found.
- `buildscripts/install-mc.sh /tmp/mc` builds the pinned release and logs
  `install-mc: mc version RELEASE.2026-12-10T01-45-37Z.aursu.7
  (commit-id=c07ce50116495e065e42e40e2d0d3cadde2028d9); go1.27.4
  linux/amd64`. `mc -vvv` prints the old four lines; `mc -v ls` exits 1
  with the message above.
- The image is built and smoke-tested by "Release image" on this pull
  request (it watches `install-mc.sh`).
