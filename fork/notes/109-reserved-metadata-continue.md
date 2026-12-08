# 109 — An allowed internal key no longer hides the others from containsReservedMetadata

Date: 2026-12-07.

## What

`containsReservedMetadata` (`cmd/generic-handlers.go`), the check that
refuses a request with `X-Minio-Internal-*` headers, skips the internal
keys of `validSSEReplicationHeaders` and goes on checking the rest. It
returned `false` at the first of them.

## Why

`validSSEReplicationHeaders` lists five internal keys (sealed key, seal
algorithm, IV, encrypted multipart, actual size) that the check lets
through. The loop returned "no reserved metadata" as soon as it met one of
them, so a request with one allowed key and any other `X-Minio-Internal-*`
key passed or failed by map order. On `master` the new test case (two
allowed keys and `X-Minio-Internal-Archive-Info`) passes the check in some
orders.

What a request can do with such a header was read on 2026-12-05 (`master`
`999948a6a`) and is unchanged: nothing copies a request's
`X-Minio-Internal-*` header into stored metadata (`extractMetadata` keeps
only user metadata and supported headers; replication maps only the fixed
`replicationToInternalHeaders`, for authorized replication). The check is
a guard in front of that; it now holds whatever the order.

Neither the server nor minio-go (v7.4.1) sends `X-Minio-Internal-*`
request headers; replication renames the five keys to
`X-Minio-Replication-*` before it sends them (`putReplicationOpts`). No
legitimate request changes its answer.

## Alternatives rejected

- **Drop the exception for the five keys**: they are upstream's, and old
  clients may send them; their values are not stored from a request
  anyway. Out of scope here.

## Tests

`TestContainsReservedMetadata` (`cmd/generic-handlers_test.go`): a header
with two allowed keys and one other internal key is refused; every case
runs 200 times, so that every map order is met. On `master` the new case
fails ("does not contain reserved header but failed").

On media-gw: the test on the branch and on `master`, golangci-lint v2.15.0
on `./cmd/...`.
