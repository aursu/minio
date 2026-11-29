# 67 — A reconnect of a healthy fresh drive cuts peers' writes; acknowledged objects lose their redundancy

Date: 2026-11-29. Status: **analysis and proposed design**; the fix and its
test follow in the same pull request.

## The defect

On a cluster's first start, a node reconnects its own local drives about a
second after it set them up, although they are healthy. A reconnect builds
the drive anew and moves the drive's whole `.minio.sys/tmp` away. Peers
that are uploading at that moment have their shards for this node's drives
in that directory; their writes succeed (open files survive the move), the
final rename does not. The PUT is still acknowledged — at write quorum, with
all of this node's drives in the set missing and no raised parity. With 4
nodes and 16-drive sets at the default `EC:4`, that is 12 copies of a 12+4
object: **zero redundancy**. The next lost copy makes the object
unrecoverable, and heal then removes it as dangling.

This is "form 3" of the resiliency flake (note 61): a heal answering
"Object not found" right after an upload, the object gone afterwards.

## How it is reached (our code, `master`)

1. **A fresh drive is registered without a disk ID.**
   `registerStorageRESTHandlers` (`cmd/storage-rest-server.go`) builds each
   local drive with `newXLStorage` and `SetDiskID(xl.diskID)`; on a drive
   without `format.json` yet, `xl.diskID` is empty.
2. **The set takes that drive without giving it the ID.** `newErasureSets`
   (`cmd/erasure-sets.go`) puts the registered drive (`globalLocalSetDrives`)
   into the set after `GetDiskID()` succeeds — by then the format exists —
   but never calls `SetDiskID`. Remote drives get theirs through
   `connectEndpoint`; local ones do not.
3. **The two checks of the wrapper disagree about an empty ID.**
   `xlStorageDiskIDCheck.IsOnline()` compares the stored ID with the empty
   one: false. `checkDiskStale()` lets every call through when the ID is
   empty ("the server might be coming up"). So peers write to the drive
   while its own node counts it offline.
4. **The node reconnects the "offline" drive.** `connectDisks`, run 0–1 s
   after placement by `monitorAndConnectEndpoints`, closes every drive that
   is not online and calls `connectEndpoint`, which builds the drive with
   `cleanUp: true`. `newXLStorage` then runs `bgFormatErasureCleanupTmp`:
   `.minio.sys/tmp` is renamed to `.minio.sys/tmp-old/<uuid>`. Nothing else
   cleans `tmp` at run time.
5. **The PUT is acknowledged with the drives missing.** `putObject`
   (`cmd/erasure-object.go`) raised no parity (the drives were online when it
   started); encoding wrote every shard; `renameData` got "file not found"
   on the four drives of that node and succeeded on the other twelve,
   which is the write quorum of 12+4. The object goes to MRF, whose heal
   waits at least a second.
6. **One more lost copy and heal removes it.** With 11 of 12 needed copies
   left, `healObject` cannot reach read quorum; `isObjectDangling` counts 5
   "version not found" > 4 parity blocks; `deleteIfDangling` removes the
   rest. That removal is correct for an unrecoverable object — the loss
   happened at the PUT.

## Measurements (build server, `fd93be7ee`, debug build never committed)

The debug patches (kept with the working notes, not in the repository)
print drive placement and reconnects, the drives `putObject` counts
offline, `putObject`'s per-drive errors after encoding and in `renameData`,
every heal's metadata read (per-drive error, each copy's data:parity) and
every dangling decision with its caller. The probe: a fresh cluster, the
harness's setup (upload), then the first step of
`test_resiliency_healing_missing_xl_metas` exactly (remove one `xl.meta`),
heal, count the copies, GET the object.

- **First probe, 60 runs: 6 × form 3.** In all six, `file1` was at 12+4
  with the four drives of one node missing, no raised parity, and that node
  had reconnected its own drives 0.01–0.13 s after the upload started.
- **Second probe, 60 runs: 2 × form 3**, both with 12 copies before the
  removal, **0 after** the heal, and a GET that no longer returns the
  uploaded content. In both, encoding wrote all 16 shards (no write
  error) and `renameData` failed with "file not found" on exactly the four
  drives of the node that reconnected.
- The test's heal ran 0.3 s after the upload; MRF had not started.

## Where else it can happen (to be measured)

Any local drive that starts without `format.json` takes the same path:
besides a new cluster's first start, a node replaced by a new server with
empty drives — all its drives in a set at once, as here. A single replaced
drive loses one shard per in-flight PUT (15 of 16, healed by MRF). A
transient error reading `format.json` on a running drive also triggers a
reconnect and the `tmp` move, but then `checkDiskStale` fails the peers'
calls too, so fewer writes are in flight.

## The forks, as a checklist

pgsty/silo (to 2026-11-29) and relvo-labs/granary: `newErasureSets`,
`connectDisks`, `connectEndpoint`, the wrapper's ID checks and
`newXLStorage`'s `tmp` cleanup are unchanged from ours; neither fixes this.
Related pgsty commits read: `c8dd5678` (a dry-run heal purged dangling
data — here a heal with `Remove: false`, `mc admin heal`'s default, purged
too, see below), `3e954ad0` (a partial view of a set answering 404 for an
existing object — a different cause), `ed05d982`/`479a49b2` (cleanup of a
failed `RenameData`'s empty directories — unrelated).

## Proposed fix (to be decided)

- **A. Adopt the ID instead of reconnecting** (recommended). In
  `connectDisks`, a local drive whose wrapper has the empty ID but whose
  `GetDiskID()` returns a valid ID at its own position is given that ID with
  `SetDiskID` — not closed, not rebuilt, `tmp` untouched. Also set the ID at
  placement in `newErasureSets`, as `connectDisks` does for the drives it
  connects. Small, local to the drive-ID handling, and it removes the
  reconnect of a healthy drive in every case that starts from an empty ID
  (first start, new server, new drive).
- **B. No `tmp` cleanup on a run-time reconnect.** `connectEndpoint` would
  build the drive with `cleanUp: false`; the start-up path keeps its
  cleanup. Removes the whole class (a reconnect never destroys live
  writes) but leaves a reconnected drive's stale `tmp` until the next
  restart. Decide after measuring the replaced-server case with A in place.
- **Rejected: raise parity or fail the PUT when `renameData` loses drives.**
  Changes the write quorum semantics of every PUT for a fault that A
  removes at its origin.

## Side findings

- **`joinErrs`** (`cmd/erasure-object.go`) loops over an empty string, so
  it always returns "": the `merrs` tag of the dangling-delete audit is
  always empty.
- **`healObject` purges dangling objects whatever `opts.Remove` says**:
  the probe's heal ran with `Remove: false` and removed the object. pgsty
  closed the dry-run case only.
- **The harness** looks for an object's set on `minio1` only
  (`find_erasure_set_for_file`); without a copy there it removes from
  `/data-1`, i.e. nothing, and keeps going.
- `mc stat myminio/test-bucket/initial-data/file1` succeeds when `file1`
  is gone, because it is a prefix of `file10`.

## Tests

To come with the fix: a deterministic test of the reconnect (a fresh local
drive with an empty ID, a peer's write in flight, the drive's `tmp` must
survive and the PUT must keep all copies), and the probe above on the fix
(0 of N runs with copies lost).
