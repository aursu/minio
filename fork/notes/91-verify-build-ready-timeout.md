# 91 — verify-build.sh: a bounded wait for ready, with the evidence

Date: 2026-12-03.

## What

`buildscripts/verify-build.sh` (`make verify`, the "Functional Tests"
job): the six `mc ready` waits go through `wait_ready`, which waits at
most `READY_TIMEOUT` seconds (180 by default). When the deployment is not
ready by then, it prints the `minio` processes, what listens on the test
ports (`ss -ltnp`, `:900x`) and the last 200 lines of every server log,
and stops the run with exit 1.

## Why

`mc ready` waits without a limit, and the script prints server logs only
when the functional tests fail. Twice the last phase, "Distributed Erasure
expanded setup", never became ready and the job ran into its 20-minute
timeout with nothing to read:

- #103 (run 46318844692, 2026-11-29): `connection refused` on `:9000`
  for 16 minutes; the rerun passed.
- #133 (run 47063211849, 2026-12-03, chart and docs only): the same,
  08:10–08:24; the rerun passed.

Of the 148 runs of the workflow since 2026-11-19 these are the only two
that hit the timeout; the other cancellations are superseded runs (under
7 minutes).

`connection refused` for minutes means nothing listened on `:9000`: a
server that starts but cannot form its cluster listens and answers "not
ready" (the "Distributed Erasure" phase of the same log shows that). So
either the `:9000` server exited — for example `address already in use`,
if the previous phase's server outlived `pkill minio; sleep 3` — or it
hung before it bound the port. The logs this change prints tell which.

## Alternatives rejected

- **Wait for the old servers to exit after `pkill` instead of `sleep 3`:**
  the likely fix if the first explanation holds, but made before the
  evidence it would hide the cause; it follows once the logs or a
  reproduction show it.
- **A larger job timeout:** the hang lasted the whole 16 minutes.

## Tests

- `wait_ready` with a stand-in `mc` that never returns and
  `READY_TIMEOUT=2`: prints the processes, the ports and the log
  ("address already in use" in the stand-in log), exits 1; with an `mc`
  that returns 0, it returns 0.
- shellcheck v0.10.0: clean; `shfmt -s` v3.10.0 (the workflow's options):
  no diff.
- The CI of this pull request runs `make verify` through the new waits.
