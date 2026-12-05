# 93 — msgpack decoders allocate as the data arrives, not by the header

Date: 2026-12-04.

## What

- `go.mod`: `replace github.com/tinylib/msgp => github.com/aursu/msgp
  v1.6.5-aursu.2`, the fork of tinylib/msgp `v1.6.5` (aursu/msgp #1 and
  #2, its note 01; `aursu.1` until 2026-12-04). The `tool` line stays, so `go generate`
  installs the fork's generator.
- The 22 generated files with slices or maps are regenerated (of 37 with
  a `go:generate msgp` line). Only loops and allocation lines change: 100
  `for … := range` loops become counted loops that lengthen the slice, 74
  `make(T, n)` lines get the bound, and `UnmarshalMsg` checks the count
  against the bytes left. No identifier is renamed, and the generated
  code calls no builtin (a package with a `min` of its own would not
  build).
- Field names need no regeneration: the 164 `dc.ReadMapKeyPtr()` calls
  in our `*_gen.go` get the fix from the runtime.
- The decoders written by hand in `internal/grid/types.go` (`MSS`,
  `URLValues`, `Array`) refuse a header that claims more elements than
  bytes are left, and reserve at most 1024 for a map or a pooled slice
  (`claimFits`, `maxClaimHint`). Measured before: 5 bytes claiming a map
  of 2^22 made `MSS` allocate 336 MB, 8 bytes made `URLValues` (the
  request of three peer calls) allocate 64 MiB, 5 bytes made `Array`
  allocate 32 MiB.

## Why

The size in a MessagePack array, map, string and bin header is the
sender's claim, up to 2^32-1, read before any of the data. Generated code
made slices and maps of it, and the stream reader made string and bin
buffers of it, so a message of a few dozen bytes could reserve gigabytes.
This is the class of note 85 (#126), one level down: there the handlers
allocated by a claimed count, here the decoders they call do.

**Who can send it:** only holders of the internode token (every node,
anyone with the root credentials): grid authenticates on the HTTP upgrade
and every storage REST handler starts with the token check; peer REST,
S3, admin, STS, FTP and SFTP decode no msgpack from a client. A
compromised or faulty node can also answer a call with such a header, and
plain-HTTP internode traffic can be altered on the path.

**Measured** (probe in the home knowledge base,
`tools/aursu9-live/msgp-probe`; one decode per process, container limit
2 GiB, messages of a few dozen bytes, real types):

| message | master `a036c9000` | with the fork |
|---|---|---|
| grid `WriteMetadata`/`UpdateMetadata` parameters, `FI.Metadata` map claims 2^32-1 | **killed**, 2020 MiB | error, 72 MiB |
| `FileInfoVersions.Versions` claims 2^32-1, `UnmarshalMsg` and `DecodeMsg` | **killed** | error, 72–73 MiB |
| grid `RenameData` parameters, `FI.Parts` | error, 616 MiB | error, 72 MiB |
| `dsync.LockArgs.Resources` | error, 142 MiB | error, 72 MiB |
| storage REST `DeleteBulk`, `Paths` claims 2^32-1 (stream) | error, 151 MiB | error, 73 MiB |
| one `str32` or `bin32` claiming 4 GiB (stream) | error, 78 MiB | error, 72 MiB |
| the same `str32` four times in a row | **killed** | error, 74 MiB |
| the same 64 times in parallel | **killed** | error, 87–100 MiB |
| a field name (`DeleteBulkReq`, stream) claiming 4 GiB | error, 73 MiB | error, 73 MiB |
| the same field name four times in a row | **killed** | error, 73 MiB |

Found on the way, and why one claim is harmless but the second kills: a
fresh 4 GiB buffer is only address space; the Go runtime zeroes a buffer
whenever it reuses memory, so a repeated request touches all of it (the
sequential and the parallel rows show it; a 64 MiB claim repeated four
times stays at 133 MiB). The memory a claimed slice costs without being
touched (616 MiB for `FI.Parts`, 142 MiB for `[]string`) is about 0.2 %
of the address space it reserves in both cases, which fits the heap's
bookkeeping per reserved arena; that part is an inference, not examined
further.

## The fix, in short (aursu/msgp note 01)

- A new slice has at most 1024 elements and doubles as elements decode,
  not beyond the claim; a new map gets a size hint of at most 1024.
- `UnmarshalMsg` refuses a slice or map header claiming more elements
  than bytes left.
- The stream reader allocates up to 1 MiB for a string or bin object at
  once, and grows a longer buffer as the data arrives; a field name
  longer than the read buffer is read the same way, instead of growing
  the buffer to its claim (found in the review of aursu/msgp #1: every
  map-encoded struct of the storage REST and grid calls, the MRF queue
  and the data usage cache on disk reads its field names that way).

Valid messages decode as before; no limit is imposed on any size, so no
legitimate message is refused, whatever its length.

## Cost

Unchanged up to 1024 elements and 1 MiB. Above, a slice grows by
doubling; measured in aursu/msgp with 272-byte elements: 5000 elements
+27 % (`UnmarshalMsg`) and +16 % (`DecodeMsg`), 50000 elements +28 % and
+16 %, 2.2 times the allocations. Dense primitives pay more: 100000
`int64` +60 % (`UnmarshalMsg`) and +42 % (`DecodeMsg`) into a new slice,
+14 % into a reused one, +4–7 % at 1000. A string or bin object above
1 MiB costs up to twice its size in allocations (4 MiB: 0.33 → 1.09 ms).

On our hot path that is an object of more than 1024 parts: its xl.meta
holds five part slices, three of them primitive, decoded on every read
of the object's metadata on every drive, and its `FileInfo` comes back
from the peers with a slice of parts. Measured (media-gw, `UnmarshalMsg`,
`master` → this change):

| parts | `xlMetaV2Object` | `FileInfo` |
|---|---|---|
| 1000 | 32.6 → 32.5 µs | 69 → 73 µs |
| 1025 | 33 → 40 µs (+18 %) | 71 → 91 µs (+29 %) |
| 5000 | 158 → 204 µs (+29 %) | 338 → 478 µs (+41 %) |
| 10000 | 313 → 411 µs (+31 %) | 686 → 986 µs (+44 %) |

with 1.8–2.2 times the bytes allocated (`v1.6.5-aursu.1`). The cost is the four or five
allocations and copies of the growth, not the loop: slicing to the new
capacity at once instead of by one element changes nothing (54.2 against
54.4 µs for 10000 `int64`). It can be won back in `UnmarshalMsg`, where
the message is already in memory and the bytes-left check bounds the
claim: a slice of a base type can be made at the claimed length at once
(at most 24 bytes per byte received). That is a change of the generator,
for the next tag of the fork.

**`v1.6.5-aursu.2` does it** (aursu/msgp #2): `UnmarshalMsg` makes a
slice of a small base type (numbers, strings, `[]byte`, `time.Time`, …)
at its claimed length at once, after the bytes-left check, at most
24 bytes per byte received plus the allocator's rounding. Regenerated
here: 17 files. Measured again (media-gw, the three `cmd` test binaries
run interleaved on four pinned CPUs, medians of 10; `FileInfo` with
`GOGC=400`, since its 3 MB per decode made the collector's pace dominate):

| parts | `xlMetaV2Object`: master / aursu.1 / aursu.2 | `FileInfo`: master / aursu.1 / aursu.2 |
|---|---|---|
| 1000 | 33.7 / 34.0 / 32.3 µs | 69.6 / 74.6 / 72.1 µs |
| 1025 | 34.6 / 41.4 / 33.5 µs | 71.6 / 92.6 / 84.8 µs |
| 5000 | 160 / 217 / 160 µs | 335 / 523 / 435 µs |
| 10000 | 325 / 435 / 311 µs | 672 / 1008 / 888 µs |

xl.meta decodes as on `master` again. `FileInfo` keeps part of the cost:
its `Parts` is a slice of structs, which grows by doubling; its slices
of base types no longer do.

## Alternatives rejected (decided with Alexander, 2026-12-03/04)

- **A. The generator's limits** (`limit=N` per field, `//msgp:limit` per
  file), no fork: the limit is checked on encoding too, so a legitimate
  message longer than N is refused by its sender; every one of 37 files
  needs correct numbers (versions and parts up to 10000 and configurable,
  delete batches, listings), a wrong one is a regression that shows only
  on large real data; a new file is unprotected until someone adds the
  line; and the limits do not cover strings and bin objects at all.
- **C. Both:** once memory follows the data received, domain limits add
  little and bring A's risk.
- **`Reader.SetMaxElements` / `SetMaxStringLength`:** off by default, not
  checked on array and map headers, and of no use to `UnmarshalMsg`.

## Not covered

- The grid frame reader reserves by the length in the websocket frame
  header (`internal/grid/connection.go`): the same class at the transport
  level, a separate change (note 94).
- In aursu/msgp, listed in its note 01, none reached here: msgpack
  extensions (also through `ReadIntf`; we have neither extensions nor
  `any` fields), `msgp/setof`, slices of elements of a large fixed size
  (our largest is `[60]AccElem`), `msgp.Raw`, `CopyToJSON` (used only by
  the `docs/debugging` tools), 32-bit platforms (a claim above 2^31
  panics `DecodeMsg` of a slice on 386 and arm, as on `master`; both are
  in `buildscripts/cross-compile.sh`). 2026-12-05: the generated
  `DecodeMsg` no longer panics there, `v1.6.5-aursu.2` checks the
  capacity in `uint64` (aursu/msgp #2, here #143); what the msgp runtime
  still converts to `int` on 32-bit platforms is listed in its note 01.
- The generated code of our dependencies gets the runtime half of the
  fix, not the generator half. Only madmin-go has any (minio/pkg and
  kms-go have none), and one of its types reaches us from the peers with
  a map: `madmin.TimedErrStats.ErrCounts`, in the replies of the bucket
  and site replication statistics calls. Bounded since by the
  aursu/minio-madmin-go replace, note 98.
- Other decoders written by hand allocate by a count read from the data:
  the version count of xl.meta (`cmd/xl-storage-format-v2.go`, also
  from the peers), the inline data of xl.meta
  (`cmd/xl-storage-meta-inline.go`) and `dataUsageHashMap`
  (`cmd/data-usage-cache.go`, also in the scanner's reply). Note 98.

## Tests

- The probe table above, before and after.
- aursu/msgp: tests for every shape of claim (field names included),
  large values, long map keys, large slices and maps; on `v1.6.5` they
  allocate 4 295 004 584 bytes for an 8-byte message and are killed at a
  2 GiB limit. Its CI: Go 1.24, 1.25, 1.26 and the linters pass.
- `cmd/msgp-claims_test.go`, `TestMsgpClaims`: messages of 6 to 180
  bytes claim 2^20 elements or a 64 MiB string in the generated decoders
  of xl.meta, `FileInfo`, `FileInfoVersions`, `DeleteBulkReq` (a field
  name too) and `dsync.LockArgs`; a decode may allocate 4 MiB at most.
  It holds the fork in place: without the replace, `go generate` and the
  other tests pass, this one fails (master: 8 MiB to 612 MiB per
  message).
- `internal/grid/types_test.go`, `TestHandWrittenClaims`: the same for
  `MSS`, `URLValues` and `Array`; fails without their change.
- Here, with the fork (media-gw, golang:1.27.4): `go build ./...`;
  `go generate ./...` leaves the tree as committed (`make check-gen` in
  CI); every `internal/...` package (50) passes; in `cmd`, the generated
  round-trip tests, storage REST, `xlStorage`, xl.meta, metacache, data
  usage, object layer, healing, listing and locker tests pass; lint
  0 issues.

Found on the way, not changed: `TestErasureEncode` and
`TestErasureDecode` panic when run alone, also on `master` (`integer
divide by zero` in `internal/ringbuffer`): `globalBytePoolCap` is set up
by other tests, so alone they get a buffer of no length. They pass in the
full run CI makes.

## Review (2026-12-04)

A review of this change, checked against the code and measured.

**Changed:** the decoders written by hand in `internal/grid` (found in
the check, not by the review); the test that holds the fork in place;
the cost on objects of more than 1024 parts, which the sentence "we
decode no large primitive slices on a hot path" got wrong.

**Not changed:**

- **Slicing to the new capacity at once:** measured, no gain (Cost).
- **A panic on 32-bit platforms:** as on `master`, and listed above; in
  `UnmarshalMsg` this change removes it (the bytes-left check). The fix
  of `DecodeMsg` goes into the next tag of the fork. 2026-12-05: done in
  `v1.6.5-aursu.2` (#143).
- **"`v1.6.5-aursu.1` sorts before `v1.6.5`, so vulnerability scanners
  report the advisories of older versions":** govulncheck looks the
  module up by the replacement's path, `github.com/aursu/msgp`, which no
  advisory names. The real effect is the opposite: an advisory for
  tinylib/msgp will not be reported for us. Whoever updates the fork
  reads tinylib/msgp's advisories. A version above `v1.6.5` would be a
  pre-release of a version upstream has not published.
- **A byte budget per element type instead of 1024 elements:** the
  largest element we decode from the network is `FileInfo`, about
  584 bytes, so 1024 of them reserve 0.6 MiB; not worth generated code
  that no longer builds against upstream.
- **The error text of a short message changed, a decoded slice left at
  1024 zero values:** the text is the same (`WrapError` returns
  `ErrShortBytes` unwrapped); `master` left the whole claimed length.
- **The pooled reader keeps a buffer grown by a long field name, `Skip`
  overflows the stack on deep nesting:** a long field name does not grow
  the buffer (`readFullGrow`); `Skip` stops at 100000 levels with
  `ErrRecursion` (measured at a million, amd64 and 386).
- **A tighter check for maps (two bytes a pair):** the hint is capped at
  1024 anyway.
