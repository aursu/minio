# 233 — The decom test scripts wait for a stopped server before starting the next

Date: 2026-12-23. CI reliability, found again on aursu.20 S32.

## What

The five scripts of `make test-decom` (`docs/distributed/decom*.sh`)
stop a server with `kill $pid` and start the next set-up on the same
port. After each such `kill`, they now `wait` for the stopped server to
exit: `wait $pid`, or `wait $pid_1 $pid_2` after the two servers of the
expanded set-up.

## Why

`kill` only sends SIGTERM. The script then started the expanded servers
and ran `mc ready`, which the old server, still shutting down, could
answer. The next `mc admin user list` then found no server on `:9000`
("connection refused"), and the script failed: "BUG: original user
count differs from expanded setup", or the policy count.

This happened on four PRs whose changes cannot reach it:

- #127 (an audit tag);
- #252 (a `go.mod` pin);
- #282 (tests only);
- #292 (data directory names).

Each time a rerun passed, and each needed a manual rerun (home KB memory
`minio-fork-ci-gotchas`).

## Alternatives rejected

- **Retry `mc` after `mc ready`.** It would hide a server that really
  died at start.
- **`sleep` after `kill`.** A guess at the shutdown time.
- **Keep rerunning.** Alexander's rule of 2026-12-23: a recurring manual
  step that code can remove is removed.

## Limits

- `$pid` is the background subshell `( minio server … ) &`, which bash
  replaces with `minio` (exec of a single command). So `wait` waits for
  the server itself.
- The scripts have no `set -e`, so the exit status `wait` returns for a
  killed server (143) stops nothing.

## Tests

On media-gw, `golang:1.27.5`, uid 1000:

- the five scripts in the order of `make test-decom`, with a `-race`
  build, each exit 0 and with no `BUG` line:

  | Script | Time |
  |---|---|
  | `decom.sh` | 99 s |
  | `decom-encrypted.sh` | 49 s |
  | `decom-encrypted-sse-s3.sh` | 49 s |
  | `decom-compressed-sse-s3.sh` | 72 s |
  | `decom-encrypted-kes.sh` | 103 s |

  The 2–3 "connection refused" lines in each log are `mc ready` polling
  before a server is up;
- `shfmt -s` clean.
