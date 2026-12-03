# 84 — Heal purges a dangling object only with --remove, never in a dry run

Date: 2026-12-02.

## What

`cmd/erasure-healing.go`, `healObject`: the two places that call
`deleteIfDangling` now run only when `opts.Remove && !opts.DryRun`
(`purgeDangling`):

1. **No metadata quorum** (`objectQuorumFromMeta` fails, e.g. `xl.meta`
   missing on more drives than the parity): without `purgeDangling` the
   heal returns the quorum error with a result built from the read
   errors.
2. **Cannot heal** (`xl.meta` to heal on more drives than the parity, or
   a part that lost its quorum): without `purgeDangling` the heal returns
   the result it built (drive states, data and parity counts) and
   `errErasureReadQuorum`.

`healObjectDir` and `checkAbandonedParts` already remove only with
`remove && !dryRun`; `healObject` now follows the same rule.

## Why

`mc admin heal` has `--remove` ("remove dangling objects in heal
sequence") and `--dry-run`. `healObject` ignored both before purging: an
admin heal without `--remove`, and even a dry run, deleted an object it
judged dangling from every drive that still held it. Note 67 found it
("the probe's heal ran with `Remove: false` and removed the object").
pgsty `c8dd5678` closed only the dry-run case of the first place; the
fork had neither.

"Dangling" is a judgement from what the drives answer at that moment: a
version whose `xl.meta` or parts are missing on more drives than the
parity. Drives that are slow or briefly absent can make an intact object
look like that, which is why upstream lets an operator decide with
`--remove`. A heal that ignores the flag turns a look into a deletion.

The background heal is unchanged: the scanner, MRF and the global heal
pass `Remove: healDeleteDangling` (true) and no dry run, so dangling
objects are still purged there. Only an admin heal without `--remove` (or
with `--dry-run`) keeps them, and reports them as not healable.

## Alternatives rejected

- **pgsty's change only (dry run, first place)**: an admin heal without
  `--remove` still deletes, at both places.
- **Report the object as dangling with its own error**: madmin's heal
  result has no field for it, and `mc` shows the error text anyway; the
  quorum error is what the upstream path returns for an object it cannot
  decide on.

## Tests

- `TestHealObjectDanglingHonoursRemove` (`cmd/erasure-healing_test.go`):
  16 drives at EC:4, a 4 MiB object, damage on 5 drives, deep heal:
  - `xl.meta` removed: no `Remove` → kept on all 11 other drives, error;
    `Remove` with `DryRun` → kept; `Remove` → purged.
  - `part.1` removed: no `Remove` → kept; `Remove` → purged.

  On `master` the three "kept" cases fail (`xl.meta left on 0 of 11
  drives`); with this change all pass. Every test in the files that call
  heal (`erasure-healing_test.go`, `xl-storage-geometry_test.go`) passes;
  `make lint` 0 issues.
- Live (build server): one node, 4 drives, EC:2, a 4 MiB object, `xl.meta`
  removed from 3 drives, then `mc admin heal l/bkt/obj` with each flag:

  | flags | aursu.7 | this change |
  |---|---|---|
  | none | object deleted from the last drive | kept (`xl.meta` and data dir on drive 4) |
  | `--dry-run` | deleted | kept |
  | `--remove` | deleted | deleted |
