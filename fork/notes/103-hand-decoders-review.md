# 103 — Hand decoders after review: forwardTo, ListVersions, doubling past the reserve, URLValues

Date: 2026-12-06. Follow-up of notes 98 and 100, from a review of
#139–#149.

## What

- **`metacacheReader.forwardTo`** (`cmd/metacache-stream.go`) reads an
  entry's name with `ReadStringAsBytes(tmp[:0])`. It used to read the
  string header itself and make `sz+256` bytes. The fork's msgp runtime
  grows the buffer with the data read (`readFullGrow`, note 93).
- **`xlMetaBuf.ListVersions` and `xlMetaV2.ListVersions`**
  (`cmd/xl-storage-format-v2.go`) reserve at most `xlListVersionsHint`
  (1024) `FileInfo` entries and grow with the versions that convert.
  Before, they reserved one per declared version.
- **`appendVersion` becomes `appendWant[T]`**: past the reserve it doubles
  the slice, never beyond the declared count. Before, it grew once,
  straight to the count. `loadIndexed`, `loadLegacy` and both
  `ListVersions` use it.
- **`URLValues.UnmarshalMsg`** (`internal/grid/types.go`) reserves at most
  `maxClaimHint` values of a key and appends. Before, it made the declared
  count. A key with no values still decodes to a nil slice, as before.

## Why

The review found these places; every claim was measured on `master`
(`9b5700bfd`, media-gw, `golang:1.27.4`) before the change. Allocated
bytes, 1 MiB inputs unless stated:

| case | before | after |
|---|---|---|
| `forwardTo`, a name declared 0xfffffeff bytes long, none sent | 4,297,129,824 B | 3,210,168 B |
| `forwardTo`, declared 0xffffffff or 0xffffff00 | panic: slice bounds out of range | error |
| `xlMetaBuf.ListVersions`, indexed count `len/4` over 0xc1 junk | 153,092,096 B (146x) | 598,016 B |
| `xlMetaV2.ListVersions`, 2^16 empty legacy versions | 38,273,216 B | 598,032 B |
| `loadLegacy`, `len/32 + 2` empty versions, then junk up to the count | 60,564,280 B (57.8x) | 6,390,584 B (6.1x) |
| `URLValues`, a key's values declared 2^22 over 4 MiB of nil | 67,110,952 B | under 1 MiB |

- **`forwardTo`.** `sz` is a `uint32`, so `sz+256` wrapped near 2^32: the
  reader made 255 bytes or none, then sliced `tmp[:sz]` and panicked. On
  32-bit, `int(sz) < 0` skipped the check. Seven bytes of a metacache
  stream did it. Listing streams come from drives and from peers holding
  the internode token, the threat model of note 98. Note 98 missed this
  decoder: it reads a msgp string by hand, not a count.
- **`ListVersions`.** A `FileInfo` is 584 bytes. `decodeXLHeaders`
  bounds the count at a version per four bytes, so the reserve was 146
  times the buffer before the first version decoded. `xlMetaV2.ListVersions`
  reserved one per loaded version, and empty legacy versions load at one
  byte each but do not convert (the list ends with "file not found").
- **`appendVersion`.** Note 100 grew once past the reserve straight to the
  declared count. It said this was reached only by a file made entirely of
  real one-byte versions. That was wrong: `len/32 + 2` empty versions
  (3 %) followed by junk reach it as well. Doubling makes the growth
  follow the versions decoded: the reserve (1.75x) plus one doubling
  (3.5x).
- **`URLValues`.** `claimFits` bounds the count by the bytes at one byte a
  value, but a `string` is 16 bytes, and the slice was made at the count.
  `MSS` and `Array` already used `maxClaimHint`.

## Cost

- `Benchmark_xlMetaV2Shallow_Load` (legacy and indexed, 3 runs each):
  unchanged, same B/op and allocs/op.
- `ListVersions` on real delete markers, both kinds: the same allocation
  up to 1024 versions. 1025 versions: 1,556,608 B against 704,640 B.
  5000: 6,222,624 B against 3,404,576 B. Doubling past 1024 costs up to
  about twice the final slice; objects with more than 1024 versions are
  rare.
- A legacy file made entirely of empty one-byte versions still costs
  56 bytes of slice per byte, now with doubling copies on top. Note 100's
  "Not done" (refusing empty legacy versions) still stands.

## Alternatives rejected

- **`versionsHint(vers, len, 26)` as the `ListVersions` reserve** (what the
  review proposed for `xlMetaBuf`): 22.5x on junk (23,560,192 B
  measured), because 584 bytes per 26-byte version is still a lot.
- **Raising `xlLegacyVersionHint` to 64**, so that the legacy prefix case
  fits the 4 MiB budget of `TestMsgpHandDecoderClaims`: it would tune a
  constant to a test. The case gets a budget of 8 MiB instead, with the
  reason next to it.
- **`append` without a hint for `ListVersions`**: 1.25x steps above 256
  elements cost about five times the final slice on real objects with
  many versions. Doubling costs about two.

## Not covered

- The review also listed pooled maps and slices in `internal/grid/types.go`
  that are kept however large they grew (`MSS`, `URLValues`, `ArrayOf`).
  That is upstream behaviour, a matter of memory kept rather than claimed.
  Not changed.
- `xlMetaV2Object.PartIndices` keeps its documented 24x (note 93).

## Tests

- `TestMsgpHandDecoderClaims` (`cmd/msgp-hand-decoders_test.go`): three
  new cases — the legacy prefix (8 MiB budget, see above), `xlMetaBuf.ListVersions`
  over indexed junk, and `forwardTo` with a 4 GiB name. All three fail on
  `master`.
- `TestMetacacheForwardToNameLength`: names declared 0xffffffff,
  0xffffff00, 0xfffffeff and 2^31 long, none sent. No panic, an error each
  time. On `master` the first two panic.
- `TestXLMetaListVersionsReserve`: 2^16 empty legacy versions load, and
  `xlMetaV2.ListVersions` stays within budget and returns an error. On
  `master`: 38 MB.
- `TestHandWrittenClaims` (`internal/grid/types_test.go`): a key's values
  claimed and backed by 4 MiB of non-strings. On `master`: 64 MiB.

That the growth keeps real data whole, on `master` and here alike:

- `TestXLMetaListVersionsGrowth`: 1024, 1025 and 3000 delete markers list
  completely and newest first, through `xlMetaBuf` and `xlMetaV2`.
- `TestMarshalUnmarshalURLValuesMany`: a key with 3072 values, one with
  one and one with none round-trip; the empty one is a nil slice.
- The existing `Test_metacacheReader_*` (including `forwardTo`) and
  `TestXLMetaVersionsGrowth`.

The new tests in `cmd` and `internal/grid` also pass with `GOARCH=386`.

On media-gw: vet; the decoder, metacache, xl.meta, xl-storage, data usage
and msgp tests in `cmd` (the six `TestXLStorage*` permission tests fail as
root, on `master` as well); `internal/grid`; golangci-lint.
