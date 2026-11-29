# 61 — Resiliency setup waits for every drive and peer before uploading

Date: 2026-11-29.

## What

- `docs/resiliency/resiliency-initial-script.sh`: after `mc ready`, the
  setup waits until `mc admin info --json` reports no offline drive, as
  many online drives as the sets hold, and every server `online` with
  every peer in its `network` map `online` — **eight answers in a row**,
  so that each of the four nodes behind nginx's round robin answers
  twice. 120 s at most, then it fails with the cluster's state printed.
- `docs/resiliency/resiliency-tests.sh`, `induce_bitrot_for_xlmeta`: the
  corrupted `xl.meta` was written as `cat /head /tail tmp/tail` — a
  relative `tmp/tail` that does not exist, so the file got the tail once
  instead of twice. Now `/head /tail /tail`, as its comment says.

## Why

The resiliency healing tests failed in CI on many pull requests whatever
they changed (memory `minio-fork-ci-gotchas`: #43, #48, #49, #54, #81,
#82, #84). A bisect on the build server (2026-11-29, `aursu.4`, the tree
before #83, with #83, with #82; the raw `mc admin heal --json` answer
kept for each failed check) shows two mechanisms, both in the test's
start-up, and both on trees without #83:

1. **Objects born without copies on one node.** `mc ready` waits for read
   quorum only, and the setup uploads at once. When the node serving a
   PUT does not yet see a peer's four drives, `putObject` raises the
   object's parity by one per offline drive (`AvailabilityOptimized`,
   `cmd/erasure-object.go`, marker `minIOErasureUpgraded`) and writes no
   copy there. The heal answer then shows `missing: 5, ok: 11` where the
   test removed one copy, and every colour one step milder than the test
   expects.
2. **A node offline to another during heal.** `offline: 4` in the heal
   answer and "quorum loss … got drive states in OK 0": grey 0/0 before
   and after, the "heal did nothing" shape.

The wait addresses the first fully and the second where it comes from a
start-up still in progress. A third shape, a heal answering "Object not
found" right after the object's PUT, after which the object is gone, is
a separate question about the server (heal and dangling objects), not
about this test; it is tracked on its own.

## Alternatives rejected

- **Raise the test's tolerances** (accept milder colours): hides both
  mechanisms and the third one with them.
- **One `mc admin info` answer**: nginx sends it to one node; another may
  still miss a peer. Eight in a row reaches every node twice.
- **Disable `AvailabilityOptimized` in the test cluster**: the tests would
  then pass while not testing the default configuration.

## Tests

- The `jq` condition against a live `mc admin info --json` answer (true)
  and the same answer with `offlineDisks` set to 1 (false).
- `shfmt -s` and `shellcheck` on the setup script: no findings.
- On the build server: the resiliency suite on this branch, several
  runs, against `master` (results in the pull request).
