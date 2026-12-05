# 98 — decoders written by hand reserve no more than the data holds

Date: 2026-12-04. Stacked on #140 (note 93).

## What

Note 93 made the generated msgpack decoders allocate as the data
arrives; the decoders written by hand in `cmd` still reserved by a count
they read from the data. Each now reserves no more than the data can
hold:

- **xl.meta, indexed** (`decodeXLHeaders`, `cmd/xl-storage-format-v2.go`):
  the version count is refused when the rest of the buffer cannot hold
  that many versions (each is two bin objects, at least four bytes);
  `loadIndexed` made a slice of that many versions.
- **xl.meta, legacy** (`loadLegacy`): the `Versions` array header is
  refused when it claims more versions than bytes are left.
- **Inline data** (`cmd/xl-storage-meta-inline.go`): `list`, `repair`,
  `replace`, `rename` and `remove` reserve at most 1024 entries for the
  count in the map header (`inlineHint`); more grow by `append`, as the
  loops already did.
- **`dataUsageHashMap`** (`cmd/data-usage-cache.go`, both decoders): the
  map hint is at most 1024.

## Why

The same class as note 93: the count is the writer's claim, read before
the data. xl.meta comes from a drive, and from the peers (`ReadXL`, the
listing streams); the data usage cache comes from a drive and in the
scanner's reply. A few bytes reserved, measured on the code before this
change:

| message | bytes allocated |
|---|---|
| legacy xl.meta, `Versions` claims 2^20 | 59 MB |
| indexed xl.meta, the count claims 2^20 | 59 MB |
| inline data, the map claims 2^20: `list` | 17 MB |
| the same: `repair`, `replace`, `rename`, `remove` | 50 MB each |
| `dataUsageHashMap` claims 2^20, either decoder | 56 MB |

## Cost

Nothing changes for valid data. A valid xl.meta holds the versions it
counts, so the new checks refuse only data that is short or corrupt,
which the decoders refused later anyway. Inline data and the usage set
reserve up to 1024 entries and grow beyond by `append`; an object has
more than 1024 versions with inline data only when it has that many
small versions.

## Not covered

- `madmin.TimedErrStats.ErrCounts` (madmin-go's generated code), in the
  replies of the replication statistics calls: decided separately.

## Tests

`cmd/msgp-hand-decoders_test.go`, `TestMsgpHandDecoderClaims`: each of
the nine paths above with a count of 2^20 and no data, a decode may
allocate 4 MiB at most (`claimBudget` of `msgp-claims_test.go`), and
`decodeXLHeaders` refuses the count. Every case fails on the code before
this change (the table above). On media-gw (golang:1.27.4): vet, the
xl.meta, inline data, data usage, xl-storage and metacache tests in
`cmd`, `make lint`.
