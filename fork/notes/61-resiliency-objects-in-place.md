# 61 — Resiliency setup checks that its objects are in place

Date: 2026-11-29. The first version of this change waited for readiness
through `mc admin info`; a measurement the same day showed that wait cannot
see the cause, so it was replaced before merge (see "Correction" below).

## What

- `docs/resiliency/resiliency-initial-script.sh`: after the upload, the
  setup reads every test object's `xl.meta` on all 32 drives (one
  `docker exec` per node; the node image has `sh` and `cat`, no `grep`) and
  requires, for each object, a copy on all 16 drives of one erasure set
  (`/data1-4` or `/data5-8` of every node) and no
  `x-minio-internal-erasure-upgraded` key in any copy. While an object
  fails, it prints the objects with their copy count and the raised-parity
  mark, waits 5 s and uploads again; after 60 s it fails the setup.
- `docs/resiliency/resiliency-tests.sh`, `induce_bitrot_for_xlmeta`: the
  corrupted `xl.meta` was written as `cat /head /tail tmp/tail` — a
  relative `tmp/tail` that does not exist, so the file got the tail once
  instead of twice. Now `/head /tail /tail`, as its comment says.

## Why

The resiliency healing tests failed in CI on many pull requests whatever
they changed (memory `minio-fork-ci-gotchas`: #43, #48, #49, #54, #81,
#82, #84): a heal answer with more copies missing than the test removed,
or every colour one step milder than expected.

The healing tests remove or damage a known number of an object's copies
and expect the colour that leaves **at the default parity**. They assume
each object was written with the set's default parity and a copy on all 16
drives of its set. Nothing in the setup checked that, and the server does
not promise it.

Measured on the build server (2026-11-29; debug build printing drive
placement at start, every reconnect, and every drive `putObject` counts as
offline; 5 runs of `aursu.4`, 5 of this branch's first version):

- One `aursu.4` run failed (8 tests), so the flake is not a regression of
  later dependency updates.
- In that run `minio2` set up its erasure sets at 17:26:16.690, before
  `minio4` had brought its drives up (17:26:17.653). The eight `minio4`
  slots got "drive not found" and stayed empty (`newErasureSets`,
  `cmd/erasure-sets.go`; logged as `INFO: Unable to use the drive …
  will be retried`); the retry a second later failed too, the next one is
  the monitor's, 15 s later (`defaultMonitorConnectEndpointInterval`).
- `mc ready` returned at 17:26:21.894 (read quorum is there), the upload
  started at 17:26:22.14, and every object written through `minio2` got
  its parity raised by four (`AvailabilityOptimized`, `putObject`,
  `cmd/erasure-object.go`) and no copy on `minio4`. The slots were filled
  at 17:26:32.261.
- 2 of the 10 runs had empty slots at start; in one they were filled before
  the upload, in the other not.

A second measurement (5 runs of `master` `fd93be7ee`, 5 of this change,
same debug build) found a **second way** to the same state, in every failed
`master` run: the node serving the upload counted its **own** drives
offline. In `master` run 4, `minio3` placed its sets at 19:03:23.972,
served requests from 19:03:24.036, took uploads at 19:03:24.453 with all
eight local drives "offline" (parity raised by four), and reconnected them
at 19:03:24.663. The cause: at start each local drive is registered with
the disk ID read from its `format.json` (`storage-rest-server.go`); on a
fresh drive there is none yet, so the ID is empty. `newErasureSets` puts
that registered drive into the set without setting the ID the format now
gives it, and `IsOnline()` compares the stored ID with the empty one —
false — until the first reconnect, 0–1 s after placement, sets it. It
happens only on a cluster's first start (drives not formatted yet), which
is every run of this test; on a restart the ID is read from `format.json`
and the drives are online at once.

Raising parity for drives a node does not see is the storage class doing
what it promises: the object keeps its durability, and heal writes the
missing copies later. Background heal can even restore all 16 copies while
the raised parity stays, which is why the check looks for the raised-parity
key and not only for the copy count. Whatever makes a drive look offline at
upload — a peer late at start, local drives of a fresh cluster in their
first second, or anything not found yet — the check catches the result.

### Correction (first version of this change)

The first version waited until `mc admin info --json` showed every drive
online and every peer reachable, eight answers in a row. That cannot see an
empty slot: each server reports only its **own** drives
(`LocalStorageInfo`, `cmd/admin-server-info.go`), not how it sees the
others'. In the measurement its 0.2 s delay was incidental. Checking the
precondition itself does not depend on any readiness signal.

## Alternatives rejected

- **Wait for readiness** (`mc admin info`, health endpoints): none reports
  a node's view of its peers' drives; see the correction above.
- **Sleep past the monitor interval** (16 s after `mc ready`): a guess about
  server internals, and it would not cover a peer that is late by more.
- **Reconnect empty slots faster in the server** (every second instead of
  15 s): narrows the window but does not close it, and changes the server
  for behaviour that is correct.
- **Raise the test's tolerances** (accept milder colours): would also hide
  real healing regressions.
- **Disable `AvailabilityOptimized` in the test cluster**: the tests would
  then pass while not testing the default configuration.

## Tests

- Deterministic, on the build server: `minio4` stopped after `mc ready`
  and started 35 s later. The setup reported all 11 objects with 12 copies
  (part of them parity-raised), then, after `minio4` was back, objects with
  16 copies still parity-raised (background heal had filled the copies),
  uploaded again, and passed with 16 copies each.
- `shellcheck` 0.10.0 and `shfmt -s` 3.10.0 on the setup script: no
  findings.
- The full suite on the build server, interleaved, 5 runs each: `master`
  **2/5** clean (15, 4 and 9 tests failed; objects written with raised
  parity in each failed run), this change **5/5** clean. In two of the five
  the check found two objects at 12 copies with raised parity and uploaded
  again (one round each, about 6 s).
- CI of the pull request: the resiliency job 21/21.

## Open

~~The second mechanism is a small server defect (local drives of a fresh
cluster count as offline for up to a second after placement; setting the
ID in `newErasureSets`, as `connectDisks` does, would remove it). Its
effect is limited to a new deployment's first second and is correct
behaviour for the storage class, so it is recorded here, not changed.~~
*Corrected 2026-11-29 (note 67): it is not harmless. The reconnect that
ends that second rebuilds the drives and moves their `.minio.sys/tmp`
away, cutting peers' uploads in flight; such a PUT is acknowledged at
write quorum with zero redundancy, and the next lost copy loses the
object — the third shape of this flake. Fixed by note 67.*

In the deterministic test some objects written while `minio4` was down had
12 copies and **no** raised-parity key, i.e. default parity with four
copies missing. Not explained yet; the check rejects them either way.
