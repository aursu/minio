# 55 — apache/thrift 0.21.0 → 0.24.0

Date: 2026-11-29. Before release `aursu.5` (Alexander: its own PR, ahead
of the tag). Taken out of group H (note 40) because it is the one module
on master with advisories against its current version.

## Why

A check of all 272 requirements of master `d2d42a80a` (OSV batch query,
plus the repositories' own advisories for the security-relevant modules,
matched against our exact versions) left one module with HIGH advisories:

| Advisory | Fixed in | What |
|---|---|---|
| CVE-2026-43871, GHSA-8wv5-x4w7-5gww (2026-07-27) | 0.24.0 | "infinite loop" in the Go, Python, PHP and Java bindings |
| CVE-2026-41602, GHSA-wf45-q9ch-q8gh (2026-04-28) | 0.23.0 | integer overflow in the Go `TFramedTransport` |

The Go vulnerability database has no entry for either (its last thrift
entry is GO-2021-0101), so `govulncheck` stays silent.

thrift is indirect: the only importer in the binary is
`github.com/fraugster/parquet-go`, which `internal/s3select/parquet` uses
to read Parquet metadata with `TCompactProtocol` over a `StreamTransport`.
So:

- `TFramedTransport` (CVE-2026-41602) is not used.
- The compact protocol fixes do apply: `readVarint64` now stops after 10
  bytes, and list, set and map headers are checked against the minimum
  wire size of their elements before anything is allocated
  (`checkContainerSizeForProtocol`).
- Both reach the server only through S3 Select on Parquet input, which is
  **off unless `MINIO_API_SELECT_PARQUET=on`** (`internal/s3select/select.go`).

The other hits of that check do not reach the server: lestrrat-go/jwx v2
(`jwt.ParseString` only in `minio/pkg` `licverifier`, pulled in by
`minio/mc`), go-jose (go-oidc's test helper, go-spiffe), go-openapi/runtime
(the advisory is about its client; the console uses the server side).

## What

`go get github.com/apache/thrift@v0.24.0`, `go mod tidy -compat=1.21`:
only thrift moves. No code change.

Why not 0.25.0, the latest: it changes much more of the Go library
(configuration, transports, protocol helpers) for no further fix; before a
tag the smaller step is the safer one. It can follow in group H.

## Tests (media-gw, golang:1.27.4)

- `go mod tidy -compat=1.21` again: no change. `go build ./...`: ok.
  Cross-compile, all fifteen targets: ok.
- golangci-lint v2.15.0: 0 issues. govulncheck v1.10.0: no
  vulnerabilities. thrift 0.24.0 in OSV, the GitHub global database and
  the repository: no advisory.
- `go test -race ./internal/...`: ok, including the S3 Select Parquet tests
  of `internal/s3select` (they turn Parquet support on).
  `go test -tags kqueue,dev ./...` as uid 65534: 49 packages ok.
- Live, single node with `MINIO_API_SELECT_PARQUET=on`, the `aursu.4`
  binary against this branch, files written by pyarrow 22.0.0:
  - 100,000 rows (int64, string, double, bool, nullable int32), four row
    groups, uncompressed, Snappy and gzip: `count(*)`, `sum` of two
    columns, a filtered `count(*)`, a projection with a `where`. The same
    results on both: 100000; 4.99995e+09 and 2.499975e+09; 33334; the
    first three rows with the null in place.
  - Malformed files: truncated, a footer length near 2 GiB, a varint of
    41 bytes in the metadata, a list header claiming 0x0FFFFFFF elements,
    random bytes between the magic numbers. Both answer "Error parsing
    Parquet file" for each and keep serving.

Seen on both versions, not from this change:

- the truncated file makes parquet-go dereference nil; the HTTP handler
  recovers it (the server logs a recovered panic for
  `POST …?select=&select-type=2`) and the request fails cleanly;
- `mc sql` (mc `RELEASE.2025-08-13`) sometimes panics in
  `zstd.(*Decoder).Reset` after printing a correct result (note 51).
