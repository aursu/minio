# 54 — FTP resumed downloads: Stat before Seek

Date: 2026-11-29. Found while testing group G (note 53) against master;
the defect came with group F1 (note 48, #80, minio-go 7.0.91 → 7.4.1).
Note 53 is group G's.

## The defect

An FTP client resumes a download with `REST <offset>` and `RETR`. On
master the server answered `226` and sent a truncated file. Live, a 3 MiB
object with `REST 1048576`: 1,048,576 bytes instead of 2,097,152. Without
`REST`, downloads were complete. Releases up to `aursu.4` (minio-go 7.0.91)
are not affected; no release has it.

`GetFile` (`cmd/ftp-server-driver.go`) opened the object with minio-go's
`GetObject`, moved to the offset with `Seek`, then called `Stat` for the
size. In minio-go v7.4.1, unlike v7.0.91, `Object.Stat` reports the size
left from the current position, `totalSize - currOffset`, and stores it in
`o.objectInfo.Size`.
`Object.Read` and `Object.Seek` keep comparing the absolute offset with
that field (`api-get-object.go`), while `ReadAt` uses `totalSize`. So after
`Seek(offset)` and `Stat`:

- `Read` stops at `size - offset` (the client gets `size - 2*offset`
  bytes, more or less, depending on read sizes);
- `GetFile` subtracted the offset from a size that had already lost it,
  and announced `size - 2*offset` bytes in the `150` reply (negative near
  the end of the object).

## The fix

`Stat` first, then `Seek`. At position 0 `Stat` reports the whole size,
which is what `Read` then compares with, and `n = size - offset` is right
again. This order is right with v7.0.91 and v7.4.1 alike. The open step
moved into `ftpOpenObjectAt` so that it can be tested without an FTP
session or IAM.

Why not the alternatives:

- **Pin minio-go back** to 7.0.91: drops the rest of group F1 (msgp and
  xxh3 requirements, the tier checksum fix of note 48) for one call site.
- **Fix minio-go:** the defect is upstream's. The server cannot carry a
  fork of minio-go for it, and the call order here is the obvious one
  anyway.
- **Do not call `Stat`, use the size from `GetObject`:** `GetObject` sends
  no request; the size comes only from `Stat` or the first read.

Other uses checked: the SFTP driver calls `Stat` before any read and then
reads through `ReadAt` (bounded by `totalSize`); replication and the S3
tier use `Core.GetObject`, a plain stream. Only FTP `GetFile` combined a
seek with a later `Stat`.

## Tests

- `TestFTPOpenObjectAt` (`cmd/ftp-server-driver_test.go`): a real minio-go
  client against a minimal object server (HEAD, GET with `bytes=N-`
  ranges); offsets 0, 1, 1 MiB and size−1 of a 3 MiB object; checks the
  size returned and that the reader yields the object from the offset to
  its end. Fails before the fix (offset 1 MiB: size 1,048,576, 1,177,920
  bytes read; offset size−1: size −3,145,726, nothing read), passes after.
- golangci-lint v2.15.0 on `cmd`: 0 issues; builds for linux/arm,
  linux/386, windows, darwin/arm64, netbsd.
- Live (media-gw), the same FTP, FTPS and SFTP session script against the
  `aursu.4` binary, a master build and this fix: master `REST 1048576` +
  `RETR` returns 1,048,576 bytes; `aursu.4` and this fix return the full
  2,097,152, and every other line matches `aursu.4`.
