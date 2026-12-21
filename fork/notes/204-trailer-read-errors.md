# 204 — Streaming trailer readers stop on a read error

Date: 2026-12-21. aursu.20 S28, review 17b H3 (P0).

## What

`readTrailers` of the signed (`s3ChunkedReader`,
`cmd/streaming-signature-v4.go`) and the unsigned
(`s3UnsignedChunkedReader`, `cmd/streaming-v4-unsigned.go`) chunked
readers returns any read error at once (`trailerReadError`; `io.EOF`
stays `io.ErrUnexpectedEOF`). A trailer line, and the signature line of
a signed trailer, longer than `maxLineLength` (4 KiB, the bound of a
chunk header line) is refused with `errLineTooLong`.

## Why

Both readers checked a failed read only for `io.EOF`. Any other error
was dropped: the loop wrote the zero byte it got into an unbounded buffer
and read again. `bufio.Reader` clears the error it reported, so the next
read went back to the connection and failed again.

Measured on aursu.19 (aursu/minio workspace, review 17b verification,
`poc-review-17/verify-broad/h3-live.sh`):
- **Reset.** One signed `STREAMING-UNSIGNED-PAYLOAD-TRAILER` PUT that sent
  `0\r\n` and a trailer without CR, then reset the connection, drove the
  server to 100% CPU and 4 → 8 → 16 GiB in 40 s. It kept going after the
  client was gone.
- **Stall.** A stalled connection added a core and reached 23 GiB.

Any user who may write, or anyone where a bucket allows anonymous
writes, could take a node down by OOM.

The code is upstream's.

## Alternatives rejected

- **Bound the buffer only.** The loop would still spin on a failing
  connection until the bound, once per request, and hide the error.
- **A new, trailer-specific bound.** The trailer is one header line of
  the same chunked encoding; the chunk header's bound already exists and
  is far above any checksum or signature line.

## Tests

`cmd/streaming-trailer-errors_test.go`:
- **`TestTrailerReadError`:** both readers return the connection's error
  after one failed read, inside the value, the line end and the signature
  line;
- **`TestTrailerLineTooLong`:** a 4 KiB trailer or signature line is
  `errLineTooLong`;
- **`TestTrailerUnsignedValid`** (control): a well-formed trailer parses.

On the aursu.19 code the first two fail: 1,001 reads after the error, no
bound. The streaming and checksum suites pass.

**Live**, the same stand with this branch built in:

| | aursu.19 | branch |
|---|---|---|
| reset | 100% CPU, 16 GiB | 0% CPU, 170 MiB |
| stall | 100% CPU, 23 GiB | 0% CPU, 170 MiB |
