# 245 — Reading the replication backlog no longer deletes the retries

Date: 2026-12-24. aursu.21 S4, reevaluation 2026-12-17 P1 #9; phase 0
measurement M7.

## What

`ReplicationPool.loadMRF` (`cmd/bucket-replication.go`) takes `consume`.
The retry routine (`queueMRFHeal`, run by `processMRF` every
`mrfQueueInterval` and before each save) reads with `consume` set and
deletes this node's MRF file (`.minio.sys/buckets/.replication/mrf/<node>.bin`)
after the read, as before. `getMRF`, which answers `mc replicate backlog`
(the admin API's MRF listing), reads without it and leaves the file.

## Why

`getMRF` called the same `loadMRF`, which deleted the file after every
read. The file is the only place the failed replications of a node wait
for their retry once they are saved (every `mrfSaveInterval`, 5 minutes).
Looking at the backlog therefore threw the retries away.

Measured in phase 0 (home repo
`workspace/minio-fork/tools/m21-phase0/m7-mrf-read-deletes.sh`, logs
`m7-mrf-read.log` and `m7-mrf-noread.log`; article
`healing-mrf/replication-backlog-read-deletes.md`), aursu.20, the target
stopped while five objects were written, the scanner held back an hour:
after one `mc replicate backlog` the file was gone, and 7.7 minutes after
the target returned three of the five objects were still `FAILED`.
Without the read, all five replicated.

## Alternatives rejected

- **A separate read function:** the read is the same; one flag keeps the
  file format and its checks in one place.
- **Saving the entries again after a report:** a write on every look,
  racing the save routine.

## Limits

- `mc replicate backlog` still lists only what was saved to the file; a
  failure of the last five minutes is in memory and not listed
  (unchanged).
- Retries already taken by `queueMRFHeal` are in its queue, not in the
  file; the listing does not show them (unchanged).

## Tests

- `cmd/replication-mrf-backlog_test.go`, `TestMRFBacklogReadKeepsRetries`
  (four drives, an MRF file of two entries written with
  `persistToDrive`): two backlog reads list both entries; after
  `queueMRFHeal` the backlog is empty.
- On `master` (`b9e87f050`) the test fails: "backlog read 2: 0 entries,
  want 2".
- Mutation, caught: the retry routine not consuming the file either
  ("backlog after the retries took the file: 2 entries, want 0").
- Live (home repo `workspace/minio-fork/tools/s4-aursu21/mrf-backlog-read.sh read`,
  log `mrf-backlog-read-branch.log`), the M7 stand with the branch binary
  on the source: two `mc replicate backlog` reads listed the same five
  entries, and the file stayed; 7.7 minutes after the target returned
  all five objects were `COMPLETED` and on the target (aursu.20 in
  phase 0, the same stand: three `FAILED`).
