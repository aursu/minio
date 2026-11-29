# 51 — klauspost/reedsolomon 1.12.4 → 1.14.2, klauspost/pgzip 1.2.6 → 1.3.0

Date: 2026-11-29. Plan 04 step 2.4, the rest of group B (note 40; msgp
and xxh3 went first, note 47).

## What

`go get github.com/klauspost/reedsolomon@v1.14.2 github.com/klauspost/pgzip@v1.3.0`,
then `go mod tidy -compat=1.21`:

| Module | From | To | Latest |
|---|---|---|---|
| github.com/klauspost/reedsolomon | v1.12.4 | v1.14.2 | v1.14.2 |
| github.com/klauspost/pgzip | v1.2.6 | v1.3.0 | v1.3.0 |

Nothing else moves (pgzip 1.3.0 needs compress 1.20.3; the server has
1.20.5). No code change.

## Where MinIO uses them

| Library | Use | Data |
|---|---|---|
| reedsolomon | the erasure code of every object (`cmd/erasure-coding.go`: `New` with `WithAutoGoroutines`, `Split`, `Encode`; `ReconstructData` on read, `Reconstruct` on heal); `AllocAligned` for the byte pool (`internal/bpool`) | every shard on every drive |
| pgzip | decompression only: snowball `.tar.gz` auto-extract (`cmd/untar.go`), S3 Select on GZIP input (`internal/s3select`) | request bodies and stored objects, read |

A change in the encoder's output would leave new shards that old servers
cannot decode, and the reverse; a change in reconstruction would make heal
write shards that differ from the ones lost, which bitrot checks then
reject.

## reedsolomon

- What moves for MinIO's calls: v1.13.0 reconstructs every missing shard
  in one pass. A missing parity shard is now computed straight from the
  surviving shards, through the parity row multiplied by the inverted
  matrix, instead of rebuilding the data shards first and encoding them
  again. Mathematically the same result; the tests below show it is the
  same bytes.
- Fixes on paths MinIO can reach: an out-of-bounds read on arm64 (v1.13.3),
  a crash in `ReconstructSome` (v1.12.5; MinIO does not call it), input
  validation in `New` (v1.14.2: a negative or overflowing shard count is
  rejected before a backend is picked; MinIO checks the counts itself
  first).
- The rest does not reach MinIO: the Leopard codecs (only above 256
  shards; MinIO allows 16 per set), GF(2^16) helpers, `DecodeIdx`, the
  `WorkAllocator` option, new arm64 NEON/SVE fast paths. `buildMatrix`,
  which makes the encoding matrix, changed only from
  `for i := 0; i < n; i++` loops to `for i := range n`.

## pgzip

- v1.2.7 and v1.3.0 rework the reader: the CRC trailer and the next
  member's header are read in the read-ahead goroutine; fixes for a block
  pool leak, a deadlock after `WriteTo`, a stale read offset.
- **One behaviour change:** a stream that ends exactly where the 8-byte
  CRC trailer should begin was accepted as complete by v1.2.6; v1.3.0
  returns `io.ErrUnexpectedEOF`. (v1.2.6's `WriteTo` also returned a bare
  `io.EOF` for it.) A partial trailer was an error in both.
- For MinIO this does not show: the tar reader stops at the archive's
  end-of-archive blocks and the CSV and JSON readers at the last record,
  before either reaches the trailer. Measured below.
- The new parallel zlib writer is not used.

## Tests (media-gw, golang:1.27.4, AMD Ryzen 7 5700G: AVX2, no AVX-512, no GFNI)

Unit, on this branch:

- `go mod tidy -compat=1.21` a second time: no change. `go build ./...`:
  ok. Cross-compile, all fifteen targets: ok.
- golangci-lint v2.15.0: 0 issues. govulncheck v1.10.0: no
  vulnerabilities. Advisories for both modules (GitHub global database,
  OSV, the repositories' own): none.
- `go test -race` for `./internal/...` (`internal/bpool` and
  `internal/s3select` included): ok. For the `cmd` tests matching
  erasure, heal, bitrot, decode, encode, reconstruct, untar, snowball,
  select, put/get object, multipart, decommission, rebalance and byte
  pool: ok without `TestAllBitrotAlgorithms`. With it, the run panics
  (`integer divide by zero`) on master as well: that test fails when it
  runs before anything sets the byte pool size, as recorded before.
  `go test -tags kqueue,dev ./...` as uid 65534: 49 packages ok.

**reedsolomon across versions** (scratch program, built once against each
version, with MinIO's options):

- Every geometry MinIO allows: 2 to 16 drives, parity 0 to n/2 (79
  geometries), seven sizes from 1 byte to 1 MiB around the 1 MiB block
  (553 cases). `Split` + `Encode` output: **identical** between v1.12.4
  and v1.14.2, in each of four code paths — the default (AVX2 here), SSSE3
  (`WithAVX2(false)`), generic (all SIMD options off), and a `noasm` build
  — and identical across the four paths.
- Reconstruction: for three sizes, every erasure pattern of 1 to parity
  shards (all of them where there are at most 60 per count, otherwise 60
  random ones): `ReconstructData` with the missing shards `nil`, and
  `Reconstruct` with the missing shards zero-length over garbage-filled
  buffers (the buffer reuse path). 25,569 of each per path and version,
  all equal to the original shards.

**pgzip across versions** (scratch program, each version run 20 times,
plus a `-race` build): valid single and multi-member streams, an empty
member, 3 MiB random and 8.6 MB text, streams cut in the header, in the
deflate data, at and inside the trailer, bad CRC, bad size, corrupt
deflate data, trailing garbage, zeros and three stray bytes, a second
member without its trailer, plain text; through `Read` and through
`io.Copy`. Same bytes and same errors in every case except the two
streams without a trailer, as described above. Every run identical, no
race reported.

**Live**, one erasure set of eight drives (four nodes, two drives each,
EC:4); `aursu.4` writes, then a mixed cluster (two nodes on each
version), then all on this branch, then all back on `aursu.4`. Objects
of 0.9 KiB to 40 MiB, versioned and plain, inline and with part files.
Before each heal the hashes of every shard file (`part.N`) of the set are
recorded on the drive that is then emptied; after `mc admin heal -r` they
must match.

| Phase | Heal run by | Drives emptied | Shard files after heal | Reads |
|---|---|---|---|---|
| mixed | this branch, shards written by aursu.4 and by this branch | 3 (two in one set of objects) | 24 of 24 byte-identical | 220 of 220 versions |
| all branch | this branch | 4 | 32 of 32 byte-identical | 330 of 330 |
| rollback | aursu.4, shards written by this branch | 2 | 16 of 16 byte-identical | 330 of 330 |

Snowball `.tar.gz` (valid, multi-member, without trailer) and S3 Select
on `.csv.gz` (the same three): the same result on aursu.4 and on this
branch — every archive extracted, every query 200000 rows; the stream
without a trailer is accepted by both, for the reason above.

**Not run:** the AVX-512, GFNI and arm64 NEON/SVE code paths: no such
hardware here.

Outside this change: `mc sql` (mc `RELEASE.2025-08-13`, compress 1.18.0)
panicked once in `zstd.(*Decoder).Reset` after printing a correct result,
against aursu.4. A client crash in the test tool, not in the server.
