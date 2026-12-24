# 244 — A force delete without write quorum answers the quorum error

Date: 2026-12-24. aursu.21 S4, A563 (reevaluation 2026-12-17, P2 #19);
phase 0 measurement M3.

## What

`erasureSets.deletePrefix` (`cmd/erasure-sets.go`), the delete of a
prefix in every set that a force delete (`x-minio-force-delete: true`,
`mc rm --force`) runs, keeps each set's error and returns the first one.
Before, it dropped them ("This is a force delete, no reason to throw
errors") and returned nil. A set without write quorum now fails the
request: the S3 handler answers 503 (`InsufficientWriteQuorum`, "Resource
requested is unwritable"), as a plain DELETE does.

## Why

Measured in phase 0 (home repo
`workspace/minio-fork/tools/m21-phase0/m3-force-delete-quorum.{sh,log}`,
article `write-read-path/object-force-delete-scope.md`), aursu.20, four
drives EC:2, two of them read-only: `mc rm --force --purge` of a prefix
answered 204. A plain DELETE answered 503. The objects stayed on the two
read-only drives. When those drives came back, the objects could be read
again, and heal wrote them back to all four drives. The client was told
the prefix was gone while it was not.

Only two callers reach this function (`DeletePrefix` without
`DeletePrefixObject`): the S3 force delete, and the speedtest's deferred
clean-up, which ignores the result. Decommission, rebalance, lifecycle,
batch expiry and config deletes pass `DeletePrefixObject` and take another
path, which already returned its error.

## Alternatives rejected

- **An error only when every set failed:** a set that kept its part of
  the prefix brings it back by heal, whatever the other sets did.
- **Retry inside the call:** the drives are read-only or offline for as
  long as the outage lasts; the client, told 503, retries or knows.

## Limits

- The sets that had quorum have deleted their part; a failed force delete
  is not undone. The answer tells the client to repeat it, as a plain
  DELETE of many objects would.
- What a set returns is unchanged: a drive error inside the quorum is
  still ignored.

## Tests

- `cmd/force-delete-quorum_test.go`:
  - `TestForceDeletePrefixWriteQuorum`: four drives EC:2, two fail every
    delete: the force delete of `dir/` fails with
    `InsufficientWriteQuorum`, and with the drives answering again
    `dir/a` and `dir/b` are still there; with every drive it deletes both.
  - `TestForceDeletePrefixOneSetWithoutQuorum`: 32 drives in two sets,
    eight drives of the second fail: the force delete fails.
- On `master` (`b9e87f050`) the first test fails ("force delete without
  write quorum: <nil>").
- Mutation, caught by the second test: an error only when every set
  failed.
- Live (home repo `workspace/minio-fork/tools/s4-aursu21/a563-force-delete-quorum.sh`, log `a563-force-delete-quorum-branch.log`),
  the M3 stand with the branch binary: `mc rm --force --purge` answered
  503 (twice, mc retries) instead of 204; the objects stayed on the two
  read-only drives, read back after they returned, and heal wrote them to
  all four, as on aursu.20.
