# 102 — PostPolicy fan-out refuses system metadata keys

Date: 2026-12-05.

## What

- `cmd/post-policy-fan-out.go`: new `fanOutReservedMetadataKey`. It
  returns the first key of a fan-out entry's `metadata` that starts with
  `x-amz-` or `x-minio-` and is not user metadata (`x-amz-meta-`,
  `x-minio-meta-`). Case is ignored.
- `cmd/bucket-handlers.go` (`PostPolicyBucketHandler`, where it decodes
  `x-minio-fanout-list`): an entry with such a key refuses the whole
  request with `InvalidArgument` ("Your metadata headers are not
  supported.", `ErrUnsupportedMetadata`, the error a plain PUT with a
  reserved header gets). The description names the entry and the key. No
  entry is written: the check runs while the list is decoded, before the
  signature check and before any write.
- `docs/extensions/fan-out/README.md`: new section on what an entry's
  `metadata` takes.

## Why

`fanOutPutObject` copies an entry's `metadata` into `UserDefined` as
given (`maps.Copy(userDefined, req.UserMetadata)`), and the erasure layer
stores `UserDefined` as it is. The server reads some keys there as its own
state, not as the client's:

- **`x-minio-internal-*`**: encryption, compression, actual size, the
  archive index that zipindex decodes.
- **`x-amz-object-lock-mode`, `-retain-until-date`, `-legal-hold`**: an
  object's retention and legal hold, read by
  `objectlock.GetObjectRetentionMeta` and `GetObjectLegalHoldMeta`.

A plain PUT never takes them from a client:

- reserved headers are refused (`containsReservedMetadata`);
- metadata is extracted only through `extractMetadata`;
- object-lock headers go through `checkPutObjectLockAllowed`, with the
  `s3:PutObjectRetention` and `s3:PutObjectLegalHold` permissions.

Fan-out needs only a signed POST policy and `s3:PutObjectFanOut`.

Measured on `master` (`9b5700bfd`), with the test below and a probe, both
in the test environment (`ErasureSD` and `Erasure`):

- an entry with `X-Minio-Internal-archive-type` and `-archive-info` was
  stored with them (200);
- in a bucket with object lock, an entry with `X-Amz-Object-Lock-Mode:
  COMPLIANCE` and `X-Amz-Object-Lock-Retain-Until-Date:
  2999-01-01T00:00:00Z` was stored with that retention. Deleting its
  version as the root user then failed: `InvalidRequest`, "Object is WORM
  protected and cannot be overwritten". So a user allowed fan-out but not
  `s3:PutObjectRetention` could pin objects in a bucket with object lock
  until 2999, and nobody could delete them;
- in a list of two entries where only the second carried a reserved key,
  both were written.

An independent review (Fable, 2026-12-05, single node on the build server)
found this path and showed it for the archive keys. It also showed that
the archive keys make `GET` with `x-minio-extract: true` fail with 500 on
such an object. Upstream MinIO has the same code.

**What the rule allows.** Prefixes are a deny list on purpose. The two
families are the server's namespaces, and a family-wide rule also covers
keys added later. Keys without a system prefix (`Content-Language`,
`color`) are stored and returned as before, so clients that send them keep
working. `x-amz-tagging` is also refused; it was always overwritten by the
entry's `tags`.

minio-go's `PutObjectFanOut` encodes each `PutObjectFanOutEntry` as
given. Its `retention` and `retainUntil` fields are separate JSON fields,
not metadata keys, so SDK clients that set them are not refused. The
server never applied those fields, before or after this change; the doc
now says so.

## Alternatives rejected

- **Dropping the keys silently and writing the rest:** the client would
  believe its metadata was stored. A plain PUT refuses reserved metadata,
  and fan-out now does the same.
- **Filtering with `extractMetadata`'s rule** (only `x-amz-meta-`,
  `x-minio-meta-` and a fixed header list): it would also drop the keys
  without a prefix that fan-out stores and returns today. Fan-out would
  change for clients that never touched a system key.
- **Refusing only `x-minio-internal-*`:** leaves the object-lock keys,
  shown above to pin objects, and the other `x-amz-` keys the server
  interprets.
- **Applying retention through `checkPutObjectLockAllowed` per entry:**
  that is a feature fan-out never had. Out of scope for a fix.

## Not covered

- What each `x-minio-internal-*` key other than the archive ones does when
  planted (encryption, compression, actual size, replication, tiering) was
  not tried one by one. The rule refuses all of them, so the fix does not
  depend on the answer. It would only measure how bad the hole was.
- zipindex's own decoding of a hostile archive index stays as found. It
  goes with msgp `aursu.3`, together with the `containsReservedMetadata`
  early return.

## Tests

`cmd/post-policy-fan-out_test.go`:

- `TestFanOutReservedMetadataKey`: the key rule, case-insensitive, for
  `x-minio-internal-*`, `x-minio-replication-*`, `x-amz-object-lock-*`,
  `x-amz-server-side-encryption`, `x-amz-tagging` (refused), and
  `x-amz-meta-*`, `x-minio-meta-*`, `Content-Type`, a bare key (allowed).
- `TestPostPolicyFanOutReservedMetadata`, through the PostPolicy handler:
  - the archive keys, the object-lock keys, and a list whose second entry
    is reserved get 400 `InvalidArgument`, and none of their objects
    exists;
  - an entry with `X-Amz-Meta-*`, `X-Minio-Meta-*` and `Content-Language`
    is written with all three.

  On `master` it fails: all three refused cases are written, with 200.

On the build server (`golang:1.27.4`, `GOTOOLCHAIN=local`): `go vet
./cmd/`, golangci-lint v2.15.0 on `./cmd/...`, and the PostPolicy tests in
`cmd`.
