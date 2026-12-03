# 67 — A reconnect of a healthy fresh drive cuts peers' writes; acknowledged objects lose their redundancy

Date: 2026-11-29. Fixed here (`cmd/erasure-sets.go`), with tests.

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

## Where else it can happen

The path needs a local drive registered with the empty ID that peers can
write to while its own node rebuilds it. Two ways lead there:

1. **A new cluster's first start** (measured above): `newErasureSets` puts
   the registered drive into its slot without the ID.
2. **A node restarted with a replaced, empty drive** (found in review, read
   in the code, not measured): `GetDiskID()` answers "unformatted", so
   `newErasureSets` leaves the slot empty; the registered drive keeps the
   empty ID in `globalLocalSetDrives`. A `HealFormat` normally formats such a
   drive on its own node, which then puts its own drive objects (built
   without the `tmp` cleanup, given their ID by `saveFormatErasure`) in the
   slots and in `globalLocalSetDrives` — **only on the node where it runs**.
   If another node's `HealFormat` comes first (`mc admin heal`, or a peer
   that has a replaced drive too), the drive is formatted over REST, peers
   write to it through the registered object, this node's own `HealFormat`
   then finds nothing to heal, and its `connectDisks` rebuilds the drive
   for the empty slot — the same `tmp` move.

(An earlier version of this note said `HealFormat` replaces the registered
drives everywhere; it does so only on its own node.)

A transient error reading `format.json` on a running drive also makes it
count as offline, and `connectDisks` then rebuilds it with the `tmp` move;
but the same error fails the peers' calls in `checkDiskStale`, so few
writes are in flight. Not changed here.

## The forks, as a checklist

pgsty/silo (to 2026-11-29) and relvo-labs/granary: `newErasureSets`,
`connectDisks`, `connectEndpoint`, the wrapper's ID checks and
`newXLStorage`'s `tmp` cleanup are unchanged from ours; neither fixes this.
Related pgsty commits read: `c8dd5678` (a dry-run heal purged dangling
data — here a heal with `Remove: false`, `mc admin heal`'s default, purged
too, see below), `3e954ad0` (a node with a partial view of a set answers
404 for an existing object — see "Remaining"), `ed05d982`/`479a49b2`
(cleanup of a failed `RenameData`'s empty directories — unrelated).

## The fix

- **`newErasureSets`**: a local drive placed in a slot gets the ID its
  `format.json` holds when that ID is the one the reference format expects
  for the slot — what `connectDisks` already does for the drives it
  connects. The registered drive is then online from the start, and
  `connectDisks` leaves it alone.
- **`connectDisks`**: before rebuilding an endpoint's drive,
  `adoptFormattedLocalDrive` takes the drive in the endpoint's slot or,
  when the slot is empty, the one registered for the endpoint
  (`globalLocalSetDrives`, the second way above). If it is a local drive
  for this very endpoint with the empty ID, and its `format.json` names this
  slot, it gets the ID, goes into the slot if that is still empty, and is
  kept — not closed, not rebuilt, `tmp` untouched. If a `HealFormat` on this
  node filled the slot meanwhile, its drive is left alone when online (a
  rebuild would close it and move its `tmp`; found in review). A drive carrying an
  unfinished healing tracker is queued for local healing, as `connectDisks`
  does for the drives it connects. With the `newErasureSets` change the
  first way never reaches this function; it covers the second. The drive
  is read from the slot, not from `getDiskMap`: that map leaves offline
  drives out (the first version of this fix checked its entry and could
  not see the drive; the test caught it).

### Alternatives rejected

- **No `tmp` cleanup on a run-time reconnect** (`connectEndpoint` with
  `cleanUp: false`). It would remove the class of fault, but a drive that
  comes back after a real outage would keep stale temporary files until
  the next restart, and with the fix no measured case needs it.
- **Raise parity or fail the PUT when `renameData` loses drives.** Changes
  the write quorum semantics of every PUT for a fault removed at its
  origin.
- **Give `IsOnline()` the same rule as `checkDiskStale()`** (empty ID =
  online). It would make every drive with an unknown ID count as online,
  including a replaced drive not yet validated against its slot.

### Known limit

A drive the set keeps (by the ID set at placement or by adoption) keeps the
properties its object read when it was registered: device numbers, file
system, rotational, O_DIRECT. If a mount point is mounted only between the
registration and the set-up, they are the parent file system's. A rebuild
would read them again. The same already holds upstream for every restart
with formatted drives, where the registered object is kept too; not changed
here.

## Side findings (not changed here)

- **`joinErrs`** (`cmd/erasure-object.go`) loops over an empty string, so
  it always returns "": the `merrs` tag of the dangling-delete audit is
  always empty. **Fixed in note 86 (2026-12-02).**
- **`healObject` purges dangling objects whatever `opts.Remove` says**:
  the probe's heal ran with `Remove: false` and removed the object. pgsty
  closed the dry-run case only. **Fixed in note 84 (2026-12-02)**, dry run
  included.
- **The harness** looks for an object's set on `minio1` only
  (`find_erasure_set_for_file`); without a copy there it removes from
  `/data-1`, i.e. nothing, and keeps going.
- `mc stat myminio/test-bucket/initial-data/file1` succeeds when `file1`
  is gone, because it is a prefix of `file10`.

## Remaining

The other start-up mechanism of note 61 stays: a node that places its sets
before a peer's drives are up keeps those slots empty for up to 15 s. With
the fix, its effects are what the storage class promises — raised parity
on upload, and **a read quorum error** where a heal or a read in that
window cannot see enough copies. In one probe run a GET and `mc stat`
through such a node did not find an existing object right after the
upload; whether the server answered 404 there (pgsty `3e954ad0`'s case)
is a separate question, to be checked.

## Tests

- `cmd/erasure-sets-fresh-drive_test.go`:
  - `TestConnectDisksAdoptsFormattedLocalDrive`: a formatted local drive
    with the empty ID in slot 0 and a file in its `.minio.sys/tmp`;
    `connectDisks` must keep the same drive, online, and the file. On the
    code before the fix it fails with "connectDisks rebuilt the drive",
    "must be online" and "the drive's .minio.sys/tmp lost a write in
    flight".
  - `TestConnectDisksAdoptsRegisteredDriveOfEmptySlot` (the second way):
    the slot empty, a formatted drive with the empty ID registered for the
    endpoint, a file in its `tmp`; `connectDisks` must put that drive in
    the slot, online, and keep the file. On the code before the fix it
    fails the same three ways.
  - `TestConnectDisksKeepsDriveOfAnotherPosition`: a drive whose
    `format.json` names another slot is not adopted and keeps its empty ID.
  - `TestNewErasureSetsGivesRegisteredLocalDrivesTheirID`: the distributed
    set-up with 16 registered drives without ID; every slot must hold its
    registered drive, online. On the code before the fix all 16 slots
    count as offline.
  - `TestNewErasureSets` and the other tests of `erasure-sets_test.go`
    still pass; all of them under `-race` without a race report.
  - The tests close the formatted drives (their drive-monitoring goroutines
    would outlive the test otherwise) and swap the global drive registry
    under `globalLocalDrivesMu`.
- The probe on the build server, 60 runs each, the harness's original
  upload (without note 61's check, which would mask the defect):

  | | `fd93be7ee` | with the fix |
  |---|---|---|
  | writes cut by the `tmp` move (`renameData` "file not found") | 29 | **0** |
  | objects acknowledged with 12 copies, no raised parity | 4 runs | **0** |
  | form 3 (object removed by heal) | 2 (6 in a first series of 60) | **0** |
  | uploads with raised parity from the node's own drives | ~9 runs | **0** |
  | read-quorum answers from a partial view (see "Remaining") | 2 | 4 |

- CI of the pull request.
