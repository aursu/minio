# 102 — PostPolicy fan-out: metadata by allowlist, a permission per key, a bounded list

Date: 2026-12-05, revised 2026-12-06 after a review of the first version
of this change (#149).

## What

`cmd/post-policy-fan-out.go` and `cmd/bucket-handlers.go`
(`PostPolicyBucketHandler`). A fan-out request is refused as a whole,
before any entry is written, when:

1. **an entry's `metadata` has a key outside the allowlist**: user metadata
   (`x-amz-meta-*`, `x-minio-meta-*`, kept as given) and the entity headers
   `content-type`, `cache-control`, `content-language`, `content-encoding`,
   `content-disposition`, `expires` (`fanOutMetadataHeaders`; stored under
   their lower-case names, as `extractMetadataFromMime` stores them for a
   plain POST). The error is `InvalidArgument` (`ErrUnsupportedMetadata`,
   what a plain PUT with a reserved header gets), naming the first refused
   key in sorted order, cut at 64 bytes;
2. **the signer lacks `s3:PutObjectFanOut` on an entry's key**: the
   permission is now checked for the form's key and for every entry's key
   (`AccessDenied`);
3. **the `x-minio-fanout-list` field is larger than the memory a form value
   may take** (the per-part budget of about 20 MiB that every other form
   field is read within), or appears twice (`MalformedPOSTRequest`). Its
   size now counts in `headerLen` as the other fields do.

`fanOutPutObject` stores the metadata `fanOutMetadata` returns. The doc
`docs/extensions/fan-out/README.md` lists these limits.

## Why

`fanOutPutObject` copied an entry's `metadata` into `UserDefined` as
given, and the erasure layer stores `UserDefined` as it is. Two kinds of
key do harm there; a plain PUT stores neither from a client
(`extractMetadata` keeps only user metadata and `supportedHeaders`):

- **keys the server reads as its own state**: `x-minio-internal-*`
  (encryption, compression, actual size, the archive index zipindex
  decodes) and `x-amz-object-lock-*` (retention, legal hold);
- **keys sent back as response headers**: `setObjectHeaders` writes every
  key of `UserDefined` that is not internal or user metadata with
  `w.Header().Set(k, v)` on GET and HEAD. A `Set-Cookie`,
  `Access-Control-Allow-Origin`, `Strict-Transport-Security` or
  `X-Accel-Redirect` stored with an object is served with it.

The permission was checked only for the form's own key
(`ObjectName: object`), and `fanOutPutObject` checks none, so a user
allowed fan-out under one prefix could write any key of the bucket. The
list was decoded straight from the request with no limit, before the
signature is checked.

Measured on `master` (`9b5700bfd`) with the tests below and a probe, in
the test environment (`ErasureSD` and `Erasure`):

- entries with the archive keys, with `Set-Cookie` and
  `Access-Control-Allow-Origin`, and with a bare `color` key were all
  stored (200);
- in a bucket with object lock, an entry with `X-Amz-Object-Lock-Mode:
  COMPLIANCE` and `X-Amz-Object-Lock-Retain-Until-Date:
  2999-01-01T00:00:00Z` was stored with that retention, and deleting its
  version as the root user failed: `InvalidRequest`, "Object is WORM
  protected and cannot be overwritten";
- a user allowed `s3:PutObjectFanOut` on `allowed/*` only wrote
  `admin/secret`;
- a list of 21 MiB was accepted;
- `Content-Type` given in an entry's metadata was stored under that
  spelling, which the object layer does not read (it reads
  `content-type`): the object got `application/octet-stream`;
- in a list where only the second entry was bad, both were written.

**History of this change.** The first version (2026-12-05) refused only
`x-amz-*` and `x-minio-*` keys other than user metadata and let the
others through, so that clients sending bare keys kept working. A review
of #149 (2026-12-06) showed that the keys let through are response
headers, and found the per-key permission gap and the unbounded list.
All three were confirmed by the tests on `master` above. The first
finding, on the archive keys, came from an independent review (Fable,
2026-12-05). Upstream MinIO has the same code.

minio-go's `PutObjectFanOut` encodes each `PutObjectFanOutEntry` as
given; its `retention` and `retainUntil` are separate JSON fields, not
metadata keys, and the server never applied them, before or after this
change.

## Alternatives rejected

- **The denylist of the first version** (refuse `x-amz-*` / `x-minio-*`,
  keep the rest): keeps bare keys working, but every bare key is a
  response header; see above.
- **Dropping refused keys silently and writing the rest:** the client
  would believe its metadata was stored. A plain PUT refuses reserved
  metadata; fan-out now does the same.
- **Storing `x-amz-storage-class` and the replication status from
  `supportedHeaders`:** a plain PUT validates the storage class on its
  own and takes the replication status only from replication. Fan-out
  never validated them.
- **Checking the entries against the POST policy's `$key` conditions:**
  minio-go signs a policy with `eq $key <random>` and lists the real keys
  only in `x-minio-fanout-list`, so every SDK fan-out would be refused.
  The policy constrains the form; the signer's permissions now constrain
  every entry. This is written in the doc.
- **A smaller list limit (the 1 MiB of `maxFormFieldSize`):** about 7000
  small entries. The per-part memory budget bounds the list as it bounds
  every form part, without picking a new number.
  *Correction (2026-12-07, note 106):* it bounded the list's bytes, not
  the memory of the decoded entries, which were still decoded before the
  signature check: 20 MiB of minimal entries made an unauthenticated
  request cost up to 1 GB, and four of them OOM-killed a 2 GB server.
  Note 106 decodes the list after the signature and the permission check,
  with at most 10000 entries.

## Not covered

- A bucket's default retention and hard quota are not applied to POST
  uploads, fan-out or not (`PostPolicyBucketHandler` calls neither
  `checkPutObjectLockAllowed` nor `enforceBucketQuotaHard`). That is
  inherited from upstream and separate from this change.
- What each `x-minio-internal-*` key does when planted was not tried one
  by one; the allowlist refuses all of them.
- zipindex's own decoding of a hostile archive index goes with msgp
  `aursu.3`, together with the `containsReservedMetadata` early return.

## Tests

`cmd/post-policy-fan-out_test.go`:

- `TestFanOutMetadata`: the allowlist, case-insensitive, with the stored
  names, for internal, replication, object-lock, encryption,
  storage-class and tagging keys, for `Set-Cookie`,
  `Access-Control-Allow-Origin`, `X-Content-Type-Options`,
  `X-Accel-Redirect`, `ETag` and a bare key (refused), and the first
  refused key in sorted order.
- `TestPostPolicyFanOut`, through the handler:
  - the archive keys, the object-lock keys, response headers, a bare key,
    and a list whose second entry is bad get 400 `InvalidArgument`, and
    none of their objects exists;
  - a user allowed fan-out under `allowed/` gets 403 for a list with one
    entry outside it, and neither entry exists; a list inside it is
    written;
  - a list of 21 MiB gets 400 `MalformedPOSTRequest`;
  - an entry with `X-Amz-Meta-*`, `X-Minio-Meta-*`, `Content-Type` and
    `Content-Language` is written with all four, its `ContentType` is
    `text/plain`, and GET returns the type and the user metadata.

  On `master` it fails on every refused case, the 403, the 21 MiB list
  and the content type.

On the build server (`golang:1.27.4`, `GOTOOLCHAIN=local`): `go vet
./cmd/`, golangci-lint v2.15.0 on `./cmd/...` 0 issues, the PostPolicy
tests in `cmd`.
