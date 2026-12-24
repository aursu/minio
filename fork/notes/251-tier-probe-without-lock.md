# 251 — Adding or editing a tier no longer holds the tier lock during its probe

Date: 2026-12-24. aursu.21 S36; phase 0 measurement M13 (the self-tier
hang Karl saw once on aursu.19).

## What

`TierConfigMgr.Add` and `TierConfigMgr.Edit` (`cmd/tier.go`) take the
write lock only to read the current tiers and to store the result. The
probe of the remote backend (`newWarmBackend` with `probe`: a PUT, GET
and DELETE of a probe object), the self check of note 252 and the in-use
check run without it. Before storing, `Add` checks again that no tier of
that name was added meanwhile, and `Edit` that the tier still exists.
`Edit` works on a copy of the tier's settings (`tierConfigCopy`), so a
failed probe no longer leaves the new credentials in memory.

## Why

`Add` held the write lock while it probed the backend. Every PUT reads the
tiers (`PutObjectHandler` → `globalTierConfigMgr.Empty()` → `ListTiers` →
`RLock`). So while a probe ran, every upload waited. When the tier was the
deployment itself, the probe's PUT waited for the lock its own `Add` held:
a deadlock. Measured in phase 0 (home repo
`workspace/minio-fork/tools/m21-phase0/m13-self-tier.{sh,log}`, goroutine
profile `m13-goroutines-tier.txt`; article
`configuration-restarts/self-tier-deadlock.md`): `mc ilm tier add` to the
server's own endpoint never returned, `tier ls` and every PUT hung, until
the restart. A slow remote tier held the uploads for the time of its probe
in the same way (read from the code, not measured).

## Alternatives rejected

- **Only refuse a tier on this deployment (note 252):** its detection is a
  PUT here too, and a slow remote still blocks the uploads during a probe.
- **A lock-free read in `Empty()`:** the tiers map is changed under the
  lock; reading it without one is a data race.

## Limits

- Two `Add` calls of the same name may both probe; the second to store
  gets `errTierAlreadyExists`, as before.
- `getDriver` still builds a missing driver under the lock, without a
  probe (no network round trip by itself); unchanged.

## Tests

See note 252: `TestTierOnItsOwnDeployment` fails on `master` by timeout
(the add does not return in 20 s), and the mutation that takes the lock
around the probe again is caught the same way. Live: note 252.
