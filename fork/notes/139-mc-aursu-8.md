# 139 — mc pinned to aursu/mc aursu.8, console to the commit naming it

Date: 2026-12-11.

## What

- `buildscripts/install-mc.sh`: the default pin moves from aursu.7
  (`c07ce501`, note 130) to **`RELEASE.2026-12-11T18-12-32Z.aursu.8`**
  (`0cb64b14f0b7b26d661d41deb4f3bd42949b2d90`).
- `go.mod`:
  - `replace github.com/minio/mc => github.com/aursu/mc
    v0.0.0-20261211180928-0cb64b14f0b7`;
  - `replace github.com/minio/console => github.com/aursu/console
    v1.7.7-0.20261211183750-1d4c91ddb954`, the merge of aursu/console #42
    (its note 29), whose own `replace` of mc moves to aursu.8 and whose
    toolchain moves to go1.27.5. Before: `99b71a9d99f885ddc1bd7f2abc96dd880df58262`.

  `go mod tidy` moves nothing else; `go.sum` changes only in the mc and
  console lines. The server already requires x/net v0.64.0 and x/crypto
  v0.60.0 (note 136).
- `fork/memory/minio-images-removed.md` names the new `ghcr.io/aursu/mc`
  image.

## Why

aursu/mc aursu.8 is aursu.7 built with Go 1.27.5 and x/net v0.64.0 (mc
note 21): `/usr/bin/mc` in the server image no longer carries the six
standard library vulnerabilities of go1.27.4 that note 136 removed from
the server binary. Pinning the console commit that names the same mc keeps
the server, the console and `/usr/bin/mc` on one mc release, as notes 89,
101, 124 and 130 did.

**The server binary does not change in substance:**

- Between the two console pins the Go code is unchanged apart from one
  test file (`api/user_objects_test.go`, aursu/console #41); the rest is
  `go.mod`, `go.sum` and notes.
- Between aursu.7 and aursu.8 no Go source of mc changes.

What changes in the server binary is the mc and console module versions
recorded in its build information.

## Checks

On the build host with `golang:1.27.5`, `GOTOOLCHAIN=local`:

- `go mod tidy`, `go mod verify`, `go build ./...`, `go vet ./cmd/`: ok;
  govulncheck v1.10.0: no vulnerabilities found.
- `buildscripts/install-mc.sh /tmp/mc` builds the pinned release and logs
  `install-mc: mc version RELEASE.2026-12-11T18-12-32Z.aursu.8
  (commit-id=0cb64b14f0b7b26d661d41deb4f3bd42949b2d90); go1.27.5
  linux/amd64`.
- The image is built and smoke-tested by "Release image" on this pull
  request (it watches `install-mc.sh`).
