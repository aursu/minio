# 63 — golangci-lint fetched once per version

Date: 2026-11-29. Found in a review of aursu/mc #2, whose `Makefile` rule
was copied from here; fixed there in aursu/mc #3 (its note 03).

## What

`Makefile`: `getdeps` depends on `$(GOLANGCI)`
(`.bin/golangci/<version>/golangci-lint`), a file target that runs the
linter's `install.sh` only when that file is missing. The `mkdir -p
${GOPATH}/bin` in `getdeps` is removed: nothing `getdeps` installs goes
there any more, and `install` / `install-race` create the directory
themselves.

## Why

Since the linter moved to a pinned `install.sh` download (notes 02, 05),
`getdeps` ran that download on every call, and `lint`, `lint-fix` and
everything above them (`verifiers`, `test`, `test-race`) call `getdeps`.
Every lint or test run went to GitHub: it failed offline and was exposed
to GitHub's rate limits. The version is part of the directory name, so a
version bump (`GOLANGCI_VERSION`) still fetches the new linter.

## Alternatives rejected

- **`test -x $(GOLANGCI) ||` inside `getdeps`**: works, but a file target is
  what make is for, and it shows in `make -n`.
- **Back to `go install` from the module's tool block**: notes 02 and 05 —
  the tool block pulls the linter's modules into `go.mod`.

## Tests (build server, golang:1.27.4)

- `make getdeps` twice: the first run installs v2.15.0, the second answers
  "Nothing to be done for 'getdeps'"; `make -n lint` then shows the lint
  run and no download.
- `make -n getdeps GOLANGCI_VERSION=v2.15.1` prints the install of the new
  version.
- `make help` still lists `getdeps`.
- The lint itself is unchanged (same linter, same config); CI of this pull
  request runs it. The same rule in aursu/mc was checked with two full
  `make lint` runs (0 issues, no download on the second).
