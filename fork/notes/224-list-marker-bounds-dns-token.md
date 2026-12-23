# 224 — A crafted listing marker no longer panics; the DNS webhook token expires

Date: 2026-12-23. aursu.20 S3 (AIStor A562; Karl's audit item 8).

## What

- `listPathOptions.parseMarker` (`cmd/metacache-marker.go`): the cache tag
  of a marker (`[minio_cache:v2,id:…,p:…,s:…]`) whose `]` comes before its
  last `[` is read to the end of the marker; a pool or set index that is
  negative or beyond 32 bits is treated as a bad value, as an unparsable
  one was: the listing starts a new cache instead of resuming.
- `OperatorDNS.addAuthHeader` (`internal/config/dns/operator_dns.go`): the
  token sent to the DNS webhook expires 15 minutes after it is made.

## Why

The marker comes from the client (`marker`, `start-after`, a continuation
token). `s[start:end]` with `end < start` panicked ("slice bounds out of
range"), and a negative pool or set from a resumed marker indexed
`z.serverPools[o.pool].sets[o.set]` (`metacache-server-pool.go`), which only
checked the upper bound: "index out of range [-1]". Any user with
`s3:ListBucket` on a bucket could make the request fail on a panic.

The token's `ExpiresAt` held `int64(15 * time.Minute)`: 15 minutes in
nanoseconds, 9e11, read as a Unix time in seconds, year 30489. A captured
token never expired.

## Alternatives rejected

- **Refuse a malformed marker with 400:** S3 takes a marker as a key; the
  part that is not the server's tag is a key like any other. Resetting the
  cache keeps the listing correct.

## Tests

- `cmd/metacache-marker-bounds_test.go`, `TestListMarkerBounds`: a real
  marker the server wrote (paged until it carries a cache ID) with
  `p:-1`, `s:-1` and `p:-9223372036854775808`; `a][minio_cache:v2` with and
  without an ID; `p:-1`, `s:-1` and `p:99999999999` with an unknown ID; two
  controls. All answer 200 without a panic. On `master` (`e42e2e7dc`) five
  of them panic.
- `internal/config/dns/operator_dns_token_test.go`,
  `TestOperatorDNSTokenExpiry`: the token verifies and expires 15 minutes
  after it is made. On `master` it expires in 30489.
- Mutations, each caught: the tag bound; the negative pool; the negative
  set; the duration as the expiry.
- Live (home repo `workspace/minio-fork/tools/aursu20-phase0/s3/`): on
  aursu.19 the four crafted markers answer 500 with 12 panics in the
  server log; the branch binary over the aursu.19 image answers 200 to all,
  no panic.
