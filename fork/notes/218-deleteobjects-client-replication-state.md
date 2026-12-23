# 218 — DeleteObjects drops a client's replication state

Date: 2026-12-23. aursu.20 S16b (R5a; pgsty `4591d0e93`).

## What

`DeleteMultipleObjectsHandler` (`cmd/bucket-handlers.go`) clears three
fields of every entry it decodes from the request body:
`DeleteMarkerReplicationStatus`, `VersionPurgeStatus` and
`VersionPurgeStatuses`. Only the handler sets them afterwards, when the
bucket replicates deletes, as it did before.

## Why

The XML of an entry decoded those fields from the client and passed them to
the object layer as the delete's replication state. Phase 0 on the
published aursu.19 (home repo `workspace/minio-fork/tools/aursu20-phase0/r5/`,
`r5a-aursu19.log`), in a versioned bucket without replication: an entry with
`VersionPurgeStatuses` naming a target that does not exist left the deleted
version as a hidden 449-byte `xl.meta` stub, without its data, which HEAD
answered with 405 and which could not be deleted again. On `master`
(`bb76a5cd1`) the test below also shows a delete marker stored with the
replication status `COMPLETED` the client sent. Rated P3: only the deleter's
own deletes are affected.

## Alternatives rejected

- **Change the XML tags of `ObjectToDelete` to `-`:** the type is also used
  inside the server, with its fields set.
- **Clear only `VersionPurgeStatuses`, the field that made the stub:** the
  other two are server state as well; R5a (Alexander, 2026-12-23) drops
  all three.

## Limits

- `VersionPurgeStatus` alone has no effect today: with or without a version,
  `PENDING`, `COMPLETE` and `FAILED` deleted as a plain entry on `master`
  (measured with a probe test). Its line is kept as server state; its
  mutation survives for that reason.

## Tests

- `cmd/delete-objects-replication-state_test.go`,
  `TestDeleteObjectsClientReplicationState`, versioned bucket without
  replication: an entry with purge status and a target, a target alone,
  purge status alone, a plain entry: the version is gone; a delete marker
  sent with `COMPLETED` is stored without a replication status.
- On `master` (`bb76a5cd1`) the version is left behind with purge status
  `PENDING` in the first two cases, and the marker keeps `COMPLETED`
  (6 failures).
- Mutations: not clearing `VersionPurgeStatuses` and not clearing
  `DeleteMarkerReplicationStatus` are caught; not clearing
  `VersionPurgeStatus` survives (see Limits).
- Live, the branch binary over the aursu.19 image (home repo
  `workspace/minio-fork/tools/aursu20-phase0/r5/r5a-branch.log`).
