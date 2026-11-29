# 66 — serial drive speedtest measured nothing

Date: 2026-11-29. Found while testing dperf v0.7.1 for note 65; present in
`aursu.4` and master, with dperf v0.6.3 and v0.7.1 alike (dperf has
defaulted `IOPerDrive` this way since November 2023).

## What

`cmd/speedtest.go`: the drive speedtest builds its `dperf.DrivePerf` in a
new `newDrivePerf` with `IOPerDrive` set to `driveSpeedTestIOPerDrive`
(4). New test `TestDrivePerfMeasures` in `cmd/speedtest_test.go`.

## Why

`mc support perf drive --serial` (madmin `DriveSpeedtest` with `Serial`)
reported zero write and read throughput on every drive, and no error.

dperf runs `IOPerDrive` concurrent I/O streams per drive. When the caller
leaves it at 0, `Run` sets it to 4, but only in its parallel branch: the
serial branch returns before that line. With 0, `runTests` allocates no
buffers, starts no goroutines and returns zero throughputs. The server never
set `IOPerDrive` (madmin's options have no such field), so parallel mode
worked and serial mode measured nothing.

## Alternatives rejected

- **Fix dperf.** The defaulting belongs before the serial branch there,
  but that is an upstream change and a dependency bump; the server can
  name the value it wants now.
- **Set it only when `Serial`.** Parallel mode already gets 4 from dperf;
  setting it for both modes makes the value explicit and the same, and
  does not depend on where dperf applies its default.

## Tests (media-gw, golang:1.27.4)

- `TestDrivePerfMeasures` runs the speedtest's dperf configuration on a
  temporary directory in parallel and serial mode and requires write and
  read throughput above zero. Without the fix it fails: `serial=true:
  write 0 B/s, read 0 B/s`. With the fix it passes. If the directory's
  filesystem refuses `O_DIRECT`, dperf reports an error and the test is
  skipped rather than failed.
- gofmt, `go vet ./cmd/`: clean. golangci-lint v2.15.0 on `./cmd/...`: 0
  issues. Cross-compile, all fifteen targets: ok.
- Live, one node with four drives, drive speedtest through madmin, block
  sizes 4 MiB, 64 KiB and 2 KiB: master — parallel measures, serial zero
  on every drive; this branch — both modes measure on all four drives (24
  of 24 results), no errors, nothing left in `.minio.sys/tmp`.
