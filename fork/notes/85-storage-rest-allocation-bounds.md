# 85 — Storage REST handlers allocate in proportion to the data, not the claim

Date: 2026-12-02.

## What

`cmd/storage-rest-server.go`, three internode handlers that sized memory
from what the calling node declared:

1. **`AppendFileHandler`**: `make([]byte, r.ContentLength)`. Now an unknown
   length (chunked, `-1`) is refused (`errInvalidArgument`). At most one
   erasure block (`blockSizeV2`, 1 MiB) is reserved up front, and the
   buffer grows as the body arrives (`io.CopyN` into a `bytes.Buffer`). A
   short body is `io.ErrUnexpectedEOF`, as `io.ReadFull` gave before.
2. **`DeleteVersionsHandler`**: `make([]FileInfoVersions, totalVersions)`
   from the query. Now a negative count is refused, and the slice grows as
   entries decode (at most `maxDeleteList`, 1000, reserved up front). The
   error list is sized by the entries decoded.
3. **`ReadFileHandler`**: `make([]byte, length)` from the query. Now the
   file is stat'ed first (`StatInfoFile`), and a range beyond its size is
   refused with `errLessData` before any buffer is allocated.

## Why

Note 52 left this class open ("Allocations sized from peer-declared
lengths in the storage RPC handlers"; pgsty `b6f70ab0`). Storage REST
requests need the internode token, which every node and anyone with the
root credentials holds (notes 35, 36). With it:

- a request of a few bytes reserved what it claimed: 256 MiB in the unit
  test, any size in principle;
- a negative count (`tvers=-1`) or a chunked append (`Content-Length`
  unknown, `-1`) panicked in `make`;
- on a live two-node cluster with a 768 MiB limit per node, eight
  `DeleteVersions` requests claiming 2^23 entries, or eight `ReadFile`
  requests for 1 GiB of `format.json`, got the node OOM-killed.

One compromised node, or a leaked root key, could take the other nodes
down this way.

Legitimate requests are not affected. `AppendFile` carries a shard of one
erasure block, and our client always sets `Content-Length`.
`DeleteVersions` carries at most a delete batch. `ReadFile` reads ranges
that exist.

## Alternatives rejected

- **A fixed ceiling on the claimed size** (pgsty caps `ReadFile` at the
  format's 5 GiB): a few requests of 5 GiB each still exhaust a node. The
  file's real size is the bound that matters, at the cost of one `lstat`
  on a call used only for whole-file bitrot reads.
- **Cap the append body**: the body is data the peer actually sends, so
  memory grows with traffic, not with a claim. A cap would need its own
  limit kept in step with the block size.
- **The msgpack-level class** (generated `DecodeMsg` allocates array
  lengths from the header): a separate question, not this change.

## Tests

- `TestStorageRESTPeerDeclaredSizes` (`cmd/storage-rest-alloc_test.go`)
  sends requests by hand over TCP to the test server, as a node with the
  token would, and measures what the process allocates. A legitimate
  append and read still round-trip. Each case must get an error response
  and allocate at most 32 MiB:

  | request | before | after |
  |---|---|---|
  | `AppendFile`, `Content-Length` 256 MiB, 10 bytes sent | 256 MiB allocated | 1 MiB, "unexpected EOF" |
  | `AppendFile`, chunked (no length) | handler panic | 119 KiB, "Invalid arguments" |
  | `DeleteVersions`, `tvers` 2^21, empty body | 208 MiB | 245 KiB, "EOF" |
  | `DeleteVersions`, `tvers=-1` | handler panic | 43 KiB, "Invalid arguments" |
  | `ReadFile`, 256 MiB of a 5-byte file | 256 MiB | 37 KiB, "less data available" |

- The full `./cmd` suite (uid 65534, no `/.dockerenv`, `-tags kqueue,dev`):
  ok. `make lint`: 0 issues. Run alone, `TestAllBitrotAlgorithms` and
  `TestErasureDecode` panic with a division by zero on `master` too (the
  byte pool is set up by other tests); in the full run they pass.
- Live (build server): two nodes, two drives each, 768 MiB memory limit
  per node; a client builds the internode JWT (HS512 over the root secret)
  and sends eight requests of each kind to node 1:

  | requests | aursu.7 | this change |
  |---|---|---|
  | `DeleteVersions`, `tvers=8388608` | node 1 OOM-killed | refused, peak 86 MiB |
  | `ReadFile`, 1 GiB of `format.json` | node 1 OOM-killed | refused, peak 83 MiB |
  | `AppendFile`, `Content-Length` 1 GiB, 10 bytes | alive (pages never touched) | alive, peak 92 MiB |

  A single request did not kill a node: the kernel commits the big buffer
  lazily. The repeated ones did, as reused memory is zeroed before Go
  hands it out.
