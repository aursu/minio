# 123 — `minio --version` is one line; `-vv`, `-vvv` and `--copyright` print the rest

Date: 2026-12-09. The same scheme as aursu/mc note 18 (aursu/mc #29).

## What

| Flags | Prints |
|---|---|
| `-v`, `--version` | `minio version <tag> (commit-id=<commit>); go1.27.4 linux/amd64` |
| `-vv` | `minio version <tag> (commit-id=<commit>)` and `Runtime: go1.27.4 linux/amd64` |
| `-vvv`, `-vv --copyright` | `-vv` and `License: GNU AGPLv3 - …`, `Copyright: 2015-<year> MinIO, Inc.`: **byte for byte the old `--version`** |
| `-v --copyright` | the one line and the license and copyright lines |
| `--copyright` | the license and copyright lines |

- `cmd/main.go`: `versionFlags` (`--copyright`, hidden `-vv`, `-vvv`) are
  app-level flags only, not added to `minio server` or `minio fmt-gen`;
  `versionText` and `copyrightText` replace `versionBanner` and keep its
  colours and line order; `printMinIOVersion` writes once; the `--version`
  flag's help names `-vv` and `-vvv`; a new app action handles `-vv`,
  `-vvv` and `--copyright` alone and otherwise shows the help, ~~as the cli
  package's default action did~~ (`minio` without arguments is unchanged).
  **Corrected 2026-12-09 (note 126):** with arguments the cli package's
  default action called `CommandNotFound` (exit 1); this action showed the
  help and exited 0 for an unknown sub-command, and `-vv`, `-vvv`,
  `--copyright` with a sub-command ran it, ignoring the flag.
  Test `cmd/version-output_test.go`.
- `.github/workflows/release-image.yml` ("Version stamp") and both checks
  of `.github/workflows/release-binaries.yml` read `minio --version`
  without `| head -n 1` and match `"minio version <tag>
  (commit-id=<commit>); go"*" linux/<arch>"`.

A script that read the old four-line output switches to `minio -vvv`.
`-vv` is a flag of its own (Go's flag package does not count letters):
`-v -v` is `-v`.

## Why

Decided by Alexander on 2026-12-09 for mc and the server together, after
mc's release check `--version | head -n 1` under `pipefail` failed twice
on GitHub runners (mc wrote its four lines in four writes; once `head` had
gone, the next write got EPIPE). The server already wrote its banner in one
write (`io.Copy` from a `strings.Reader` uses `WriteTo`), so its checks
never hit that (0 of 27 runs of "Release image"); the change here is for
one version scheme across mc and minio and for checks that need no `head`.

## Not changed

- `Dockerfile.release` takes the release tag of `minio` and of the bundled
  `mc` with `--version | head -n 1 | cut -d ' ' -f 3`: the tag is the third
  field in the old and the new first line, the mc pinned there (aursu.5)
  still prints four lines, and that `RUN` has no `pipefail`.
- `buildscripts/install-mc.sh` logs `mc --version | head -n 1`; the field
  layout of the first line is the same.
- The startup banner (`startupBanner`) is not the version output.

## Alternatives rejected

- **Leave the server as it is:** it has no race, but mc and minio would
  print versions differently, and its checks would still cut the output.
- **Capture the output in the check and cut the first line in bash:** a
  workaround in every caller (rejected for mc first).

## Checks

On a Linux build host with `golang:1.27.4`:

- `go build ./...`, `go vet ./cmd/`; `TestVersionOutput` (9 cases: exact
  text, one write each; `-vvv` against the old banner built the old way)
  with `-race`; golangci-lint v2.15.0 on `./cmd/...`: 0 issues;
  actionlint 1.7.7 (with shellcheck) on both workflows: clean.
- Mutations: the copyright written with a second `Fprint` fails the five
  cases with a copyright; `-vvv` without the two-line form fails "vvv" and
  "vvv is the old --version".
- The branch built with aursu.11's ldflags (tag, commit `d0a117102`,
  copyright year 2026): `minio -vvv` is byte-identical (`cmp`, 233 bytes)
  to `minio --version` of the published
  `ghcr.io/aursu/minio:RELEASE.2026-12-09T01-05-51Z.aursu.11`.
- The binary: `-v`, `-vv`, `-vvv`, `-v --copyright`, `--copyright` print
  the table above; `minio` alone prints the help; `minio --help` lists the
  new `--version, -v` usage and `--copyright`; `minio server --help` lists
  neither `--copyright` nor `--vv`.
