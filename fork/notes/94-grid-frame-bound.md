# 94 — the grid reserves no more for a frame than its data

Date: 2026-12-05. The transport-level case of note 93 (msgpack) and note
85 (storage REST): an allocation sized by a length the peer declares.

## What

`internal/grid`:

- **`readMessageInto`** (`grid.go`) replaces the `readDataInto` closure of
  `handleMessages` (`connection.go`); the code is the same except one
  line. It reserves a buffer for a frame by the length in the frame header,
  as before, but no more than `frameHintMax`, 1 MiB.
- **`readAllInto`** grows the buffer by asking for as much room again as
  it holds, never for more than the bytes the frame still claims, instead
  of `append(b, 0)`.

## Why

A websocket frame header carries the payload length, up to 2^63-1, before
the payload. The grid reserved `length + length/8` bytes at once. Measured
on `master` (media-gw, golang:1.27.4, 2 GiB container), one frame of 26
bytes, the header claiming:

| claimed | allocated | resident memory |
|---|---|---|
| 64 MiB | 75 MB | unchanged |
| 1 GiB | 1.2 GB | 15 MB → 1.17 GB |
| 16 GiB | 19 GB | unchanged (pages not touched) |
| 1 TiB, 2^46 | — | process killed (exit 137) |

Who can send one: a server reads frames from the peers it dialed and from
the peers that dialed it. The listening side authenticates the upgrade
request first (`Manager.Handler`, `authReq`), so the sender holds the
internode token, as in note 85; a dialing server also reads whatever the
address it dialed answers.

gobwas/ws's own helpers (`wsutil.ReadData` and the others, used by the
grid's handshake) already trust the header no further than 32 KiB
(`wsutil.PreallocLimit`, "declared by the peer and can not be trusted for
allocation"); only the grid's own reader, written for buffer reuse, did.

The growth change: with the hint capped, a frame above 1 MiB grows while
it arrives, and `append` grows a large slice by 1.25x. That cost a 64 MiB
frame 4.7x the time and 5.5x the allocations of `master`. Asking for as
much room again, up to the claimed rest, brings it to the numbers below.

## Cost

Benchmark `BenchmarkReadMessage` (pinned to 4 CPUs, master and branch
alternating, 8 runs each, medians):

| frame | master | branch |
|---|---|---|
| 16 KiB | 2.6 µs | 2.5 µs |
| 1 MiB | 126 µs, 1.2 MB | 124 µs, 1.2 MB |
| 4 MiB | 434 µs, 4.7 MB | 607 µs, 8.6 MB |
| 64 MiB | 10.4 ms, 75 MB | 11.2 ms, 152 MB |

Frames up to 1 MiB are unchanged. The writer merges messages into frames
of up to 32 KiB, so a larger frame is one large payload. Such a frame grows
while it arrives: `slices.Grow` asks the runtime for twice the capacity,
and the runtime rounds that up, so each step is about 2.4x (1,179,648 →
2,883,584 → 7,045,120 → 17,203,200 → 42,008,576 bytes). The last step asks
only for the bytes still claimed. The worst case is a frame just above a
step (same container, `master` reserving 1.125x the claim at once):

| frame, bytes | allocated, branch | x frame | `master` x frame |
|---|---|---|---|
| 1,179,649 | 2,662,432 | 2.26 | 1.13 |
| 2,883,585 | 7,675,904 | 2.66 | 1.13 |
| 7,045,121 | 19,922,944 | 2.83 | 1.13 |
| 17,203,201 | 49,823,744 | 2.90 | 1.13 |
| 42,008,577 | 122,839,040 | 2.92 | 1.13 |

So a frame above 1 MiB costs up to three times its size in allocations,
bounded by the data received, not by the claim. Exact doubling would not
lower the worst case: the earlier steps already add up to about twice the
frame before the last one reserves the frame itself. How often the grid
carries frames above 1 MiB was not measured.

## Alternatives rejected

- **A maximum frame or message size** (`wsutil.Reader.MaxFrameSize`,
  `MaxMessageSize`): refuses large legitimate payloads, and their largest
  size is not known from the handlers; the claim no longer matters for
  memory once the reserve is capped.
- **gobwas/ws's 32 KiB limit**: a merged frame is up to 32 KiB, so any
  single reply above that would grow while it arrives; 1 MiB keeps one
  exact buffer for them, and a false claim still reserves at most
  1.125 MiB.
- **Growth by `append`**: see Why.

## Review claims not taken (2026-12-05)

Measured on media-gw before the merge:
- *An extra reallocation and copy of the whole frame when the buffer ends
  exactly full*: `wsutil.Reader.Read` returns the last bytes of a frame
  together with `io.EOF` (gobwas/ws v1.5.0 `wsutil/reader.go`), and
  `readAllInto` returns as soon as `read == want`. With `cap == want` on
  entry, over `bytes.Reader`, TCP and `net.Pipe`, the backing array stays
  the same.
- *Frames of 0 to 7 bytes allocate twice*: the same count on `master`.
- *One large frame pins its buffer for the connection's life*:
  `handleMessages` drops a buffer above 128 KiB before each message.

## Not covered

- A peer that sends data without end, in one frame of a huge claimed
  length or as endless continuation frames: memory then follows the data
  it really sends, as for any reader without a size limit.

## Tests

`internal/grid/grid_frame_test.go`:
- `TestReadMessageClaim`: frames of 16 bytes claiming 1 MiB + 1, 1 GiB,
  1 TiB and 2^62 allocate at most 2 MiB and fail with
  `io.ErrUnexpectedEOF`. On master (the old closure under the new name)
  the 1 GiB case allocated 1.2 GB; 1 TiB kills the process.
- `TestReadMessageSizes`: messages of 0, 100, 1 MiB, 1 MiB + 1 and 4 MiB,
  in one frame, in three fragments, and after a text frame, read back
  byte for byte, into a nil and a small reused buffer; the same on master.
- `BenchmarkReadMessage`: the Cost table.

On media-gw (golang:1.27.4): `go test ./internal/grid/...`, with `-race`,
the storage REST, lock, peer and grid tests in `cmd`, vet, `make lint`.
