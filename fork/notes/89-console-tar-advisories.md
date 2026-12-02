# 89 — console pinned to the commit with the tar advisories fixed

Date: 2026-12-03.

## What

- `go.mod`: `replace github.com/minio/console => github.com/aursu/console
  v1.7.7-0.20261202232637-e5e512c34909`, the merge of aursu/console #36
  (its note 24). Before: `d967c7d099e4`, the merge of console #32 (note
  77). `go mod tidy` moves nothing else; `go.sum` changes only in the two
  console lines.

The console commits between the two pins:

- **#34, #35** (console notes 22, 23): the console's own `replace` of
  `github.com/minio/mc` moves to aursu.3, then aursu.4.
- **#36** (console note 24): `web-app/package.json` resolves `tar` to
  `^8.0.4`; `yarn audit` of the web app goes from 20 advisories to none.

## Why

The pre-release checks of aursu.8 audit the console at the commit the
server pins. At `d967c7d0` that audit lists 20 advisories in `tar`, a
build-time dependency of the web app (through `node-gyp`);
the built bundle has no trace of it. Pinning the fixed commit makes the
release point at a console whose dependency tree has no known advisories,
and at the console commit that names the same mc release as the server
(note 81).

**The server binary does not change in substance.** Between the two
commits the console's Go code (`api/`) and its committed UI bundle
(`web-app/build/`) are identical: the fix changes how the web app is
built, not what is built (console note 24: the rebuilt bundle is
byte-identical). The console's `replace` of mc does not reach the server
either: a `replace` applies only in the main module, and the server pins
mc aursu.4 itself (note 81). What changes is the console module version
recorded in the binary's build information.

## Alternatives rejected

- **Leave the pin at `d967c7d0`:** the binary would be the same, but the
  release would name a console commit with 20 open advisories, and every
  later audit would have to explain them again.

## Tests

On the build server, `golang:1.27.4`, `GOTOOLCHAIN=local`:

- `go mod tidy` after the `replace` change: only the console lines move.
- `go build ./...`, `go vet ./cmd/`: clean; `govulncheck` v1.10.0
  `./...`: no vulnerabilities found.
- `git diff d967c7d0 e5e512c3 -- api/ web-app/build/` in aursu/console:
  empty.

The CI of this pull request builds the server image with the new console
module and runs the console-facing suites.
