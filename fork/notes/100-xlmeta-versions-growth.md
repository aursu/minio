# 100 — xl.meta reserves for its versions what its bytes can hold

Date: 2026-12-05. Follow-up of note 98, from a review of #142–#146.

## What

`cmd/xl-storage-format-v2.go`:

- **`loadIndexed`** reserves for the version count no more than the
  buffer holds at `xlIndexedVersionMin`, 26 bytes a version: the smallest
  version that decodes (two bin headers, a header of version 1 with a
  16-byte ID, an int and two uint8s, empty metadata). A real version never
  takes less, so the reserve always holds the versions that decode; past
  it, `appendVersion` would grow once to the count.
- **`loadLegacy`** reserves for the `Versions` count no more than the rest
  holds at `xlLegacyVersionHint`, 32 bytes a version, and grows once to
  the count past that.

Note 98's checks stay: the count is still refused when the buffer cannot
hold it at one byte (legacy) or four bytes (indexed) a version.

## Why

Note 98 bounded the count by one or four bytes a version, but reserved by
the count before the first version decoded. A false count over data that
does not decode then still reserved 56 (legacy) or 14 (indexed) times the
buffer, a slice element being 56 bytes. Measured (media-gw, golang:1.27.4),
a count as large as the checks allow over 0xc1 bytes, which never decode:

| buffer | before | after |
|---|---|---|
| legacy, 1 MiB | 58,729,256 B (56.0x) | 1,844,008 B (1.76x) |
| legacy, 16 MiB | 939,533,096 B (56.0x) | 29,369,128 B (1.75x) |
| indexed, 1 MiB | 14,688,256 B (14.0x) | 2,260,992 B (2.16x) |
| indexed, 16 MiB | 234,889,248 B (14.0x) | 36,143,104 B (2.15x) |

xl.meta comes from a drive and from the peers (note 98), so a corrupt
count from a drive costs this as much as a forged one from a peer holding
the internode token.

## Cost

Measured on real data, the same container:

| case | before | after |
|---|---|---|
| `Benchmark_xlMetaV2Shallow_Load/indexed`, 855 versions, medians of 6 runs each, alternating | 46.5 µs | 46.2 µs |
| `Benchmark_xlMetaV2Shallow_Load/legacy` | 671 µs | 667 µs |
| indexed, 2^20 versions of 34 bytes, new `xlMetaV2` | 58,728,448 B | 58,728,480 B |
| legacy, 2^20 empty versions (one byte each) | 58,728,464 B (56.0x) | 60,563,456 B (57.8x) |

The last row is the case this change does not bound: an empty map decodes
as a legacy version, so a legacy xl.meta of real one-byte versions makes
56 bytes of slice for each byte, before and after. The reserve covers 1/32
of them and the one growth the rest, 3 % more than before.

## Alternatives rejected

- **A reserve of at most 1024 versions, growing by `append`** (the first
  version of this change): `append` grows a large slice by 1.25x a step,
  which made 2^20 real versions allocate 313 MB instead of 59 MB, and the
  one-byte legacy versions 299 times their buffer instead of 56.
- **Refusing a count above bytes / 26 instead of reserving by it**: the
  same bound for the reserve, but a wrong minimum would refuse a valid
  xl.meta; as a reserve, a wrong minimum costs one growth.
- **Refusing empty or invalid legacy versions**, which would raise the
  legacy minimum to hundreds of bytes: changes how corrupt legacy files
  load today, not checked on real old data. Not done.
- **Growth by doubling** (note 94's way): bounded at about three times the
  versions for real data above the reserve; growing once to the count
  costs at most the count, which the checks of note 98 already bound.

## Tests

`cmd/msgp-hand-decoders_test.go`:
- `TestMsgpHandDecoderClaims`: three new cases, a count as large as the
  checks allow over 1 MiB of 0xc1 (legacy, indexed), and indexed versions
  of the smallest kind filling half the buffer before 0xc1. Each fails on
  the code before (58.7 MB, 14.7 MB, 14.7 MB against the 4 MiB budget).
- `TestXLMetaVersionsGrowth`: 3000 versions in both formats load in order
  into a new `xlMetaV2` and into one holding 10; 3000 empty legacy versions
  take the growth; 3000 indexed versions of 26 bytes, checked to be 26
  each, fit the reserve.

On media-gw: vet; the xl.meta, xl-storage, metacache, data usage and msgp
tests in `cmd` (six `TestXLStorage*` permission tests fail as root, on the
code before as well, and pass as an ordinary user); `golangci-lint` 0
issues.

## Correction (2026-12-06)

The single growth to the declared count is reached by more than a file of
real one-byte versions, as said above. `len/32 + 2` empty legacy versions
followed by junk reach it too: 57.8x on 1 MiB. Note 103 replaces the
single growth with doubling, never beyond the count (6.1x on the same
input).
