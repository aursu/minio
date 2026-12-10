# 126 — Unknown sub-commands exit 1 again; -vv, -vvv, --copyright take no sub-command

Date: 2026-12-09. Fixes a regression of note 123 (#178, aursu.12).

## What

`cmd/main.go`, `newApp`:

- the app action, which runs when no sub-command matched, first checks
  for arguments: with arguments it calls `cli.ShowCommandHelp`, as the cli
  package's default action does, which calls `app.CommandNotFound` ("‘x’
  is not a minio sub-command", the "Did you mean" list, exit 1);
- a new `app.Before` refuses `-vv`, `-vvv` and `--copyright` together with
  a sub-command or argument, before the cli package dispatches it: "‘x’:
  -vv, -vvv and --copyright take no sub-command or argument", exit 1.

Test `TestVersionFlagsWithArguments` (`cmd/version-output_test.go`).

## Why

Note 123 gave the app an action of its own to print `-vv`, `-vvv` and
`--copyright`. Before, the action was the cli package's default, which, when
arguments are present, shows the command's help and so calls
`CommandNotFound`. The new action ignored the arguments and showed the app
help. Measured on the published images (an independent check of a review of
#169–#180):

| Command | aursu.11 | aursu.12 | this change |
|---|---|---|---|
| `minio bogus` | exit 1, "is not a minio sub-command" | **exit 0, help** | exit 1, "is not a minio sub-command" |
| `minio servr /data` | exit 1, "Did you mean" `server` | **exit 0, help** | exit 1, "Did you mean" `server` |
| `minio help` | exit 1 | **exit 0** | exit 1 |
| `minio -vv bogus` | exit 1 (flag unknown) | **exit 0** | exit 1, takes no sub-command |
| `minio -vv server /data` (also `-vvv`, `--copyright`) | exit 1 (flag unknown) | **starts the server** | exit 1, takes no sub-command |

A mistyped sub-command in a script or a unit file "succeeded"; a flag meant
to print the version started a server. ~~`minio -v server /data` prints the
version and exits, as before: the cli package handles `-v` before any
sub-command.~~ **Superseded 2026-12-10 (note 128):** that left a way around
this check (`-v -vv server …` exited 0); `-v` and `--version` with a
sub-command are now refused too.

## Alternatives rejected

- **Print the version for `-vv server …` and exit, as `-v` does:** the
  arguments are then silently dropped; refusing says what was wrong.
- **Remove the app action and handle `-vv` and the rest in `app.Before`:**
  `Before` would then print and need to stop the run, which the cli package
  only allows by returning an error.

## Tests

On a Linux build host with `golang:1.27.4`:

- `TestVersionFlagsWithArguments` with `-race`, 8 cases; `CommandNotFound`
  and the server command's action are replaced by recorders, so neither
  exits the test nor starts a server: unknown and mistyped sub-commands and
  `help` reach `CommandNotFound`; `-vv`/`--copyright` with an unknown
  sub-command and `-vv`/`-vvv`/`--copyright` with `server` return the error
  and the server command does not run. `TestVersionOutput` unchanged and
  passing.
- Mutations: without the arguments branch in the action, the three
  `CommandNotFound` cases fail; without the `Before` check, the five flag
  cases fail.
- The binary: the table's "this change" column, exit codes read directly;
  `-v`, `-vv`, `-vvv`, `--copyright`, `--help` unchanged (exit 0).
- `go vet ./cmd/`, golangci-lint v2.15.0 on `./cmd/...`: 0 issues.
