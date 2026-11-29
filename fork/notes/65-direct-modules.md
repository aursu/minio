# 65 — direct modules: mysql 1.11, msgp 1.6.5, dperf 0.7.1, zipindex 0.5.1

Date: 2026-11-29. Plan 04 step 2.4, the last part: new releases of the
modules the server requires directly, after group H (notes 58–62). Notes
61, 63 and 64 are the main session's.

## What

`go get` of four direct modules, then `go mod tidy -compat=1.21`:

| Module | From | To | In the server |
|---|---|---|---|
| github.com/go-sql-driver/mysql | v1.10.2 | v1.11.0 | MySQL notification target (`internal/event/target/mysql.go`) |
| github.com/tinylib/msgp | v1.6.4 | v1.6.5 | runtime of every `*_gen.go` (xl.meta, grid, metacache, …) |
| github.com/minio/dperf | v0.6.3 | v0.7.1 | drive speedtest (`cmd/speedtest.go`, `mc support perf drive`) |
| github.com/minio/zipindex | v0.4.0 | v0.5.1 | S3 zip extension (`x-minio-extract`, `cmd/s3-zip-handlers.go`) |
| charmbracelet/bubbletea, bubbles (indirect) | v1.3.4, v0.20.0 | v1.3.10, v0.21.0 | raised by dperf; bubbletea was already linked (through dperf), the set of linked packages does not change |

No code change; the `go` line stays at 1.26.0.

## What stays, and why

`go list -m -u` lists sixteen direct modules with newer versions. The four
above move; the rest keep their recorded decisions:

- **cloud.google.com/go/storage v1.70.0**: v1.71.0 and v1.71.1 both
  require grpc v1.85.0 and google api ≥ v0.312.0, held for the same reason
  as google api in note 59 (grpc 1.85 needs envoy at a commit
  pseudo-version).
- minio/pkg v3.1.3 (note 49), sio v0.4.3 and kms-go/kms v0.6.0 (note 50),
  azblob v1.8.0 (note 46), etcd v3.6.17 and go-systemd v22.6.0 (note 45),
  aead.dev/mtls v0.3.0 (note 53), buger/jsonparser and minio/mux (note 40),
  google api v0.310.0 (note 59).

## What changes

- **mysql v1.11.0** (released 2026-11-27): authentication rewritten as
  plugins (`caching_sha2_password`, `mysql_native_password`,
  `sha256_password`, `mysql_old_password`, cleartext and ed25519 kept;
  OIDC and MariaDB PARSEC added), optional zstd compression, bug fixes
  (truncated packets return `ErrMalformPkt`, a connection is discarded on
  SQLSTATE 08 errors, `BIGINT UNSIGNED` scanning). Its changelog names
  MySQL 8.0 and MariaDB 10.11 as the minimum supported servers; the code
  has no version check, and MySQL 5.7 and MariaDB 10.6 work (below). The security fixes of the 1.10 line
  (GHSA-9qjq-77h9-895w, GHSA-4v5x-9mc8-gr98) were already in v1.10.2.
- **msgp v1.6.5**: runtime changes the server does not reach —
  `msgp.HasKey` skips values correctly (not called), `ReadMapStrIntf` on a
  stream accepts bin-typed keys (not in the generated code), and a new
  `ErrDuplicateEntry` only under the `noduplicates` directive (not used).
  The generator's changes (`size` fixes, new directives) do not change the
  server's generated code: regenerated with v1.6.4 and v1.6.5, all
  `*_gen.go` files are identical.
- **dperf v0.7.1**: an `O_DSYNC` mode and a progress callback, both off in
  the server (it sets neither); a terminal UI for the dperf command, not
  linked. One path changes for the server: reads with a block size under
  4 KiB now go through the page cache with `FADV_DONTNEED` instead of
  `O_DIRECT`. 4 KiB and larger (the `mc` default is 4 MiB) are unchanged.
- **zipindex v0.5.1**: layered indexes and `CompactDeletes` (new API, not
  used), Zip64 and size checks synced with `archive/zip`, a 128 MiB limit
  on a serialized index, and `Serialize` no longer reorders the caller's
  slice. The index format the server stores in object metadata is the
  same: Type 4 (chunked, from 25,000 entries) was already written by
  v0.4.0, only its `FORMAT.md` lagged.

## Found on the way (not changed here)

- **Serial drive speedtest measures nothing.** dperf sets its default of
  four I/O streams per drive only in the parallel branch of `Run`; with
  `Serial` it keeps `IOPerDrive` at 0 and runs no I/O. The server's
  `driveSpeedTest` does not set `IOPerDrive`, so `mc support perf drive
  --serial` reports zero throughput and no error — in `aursu.4`, master
  and this branch alike. Setting `IOPerDrive` in `driveSpeedTest` fixes it;
  a separate change.
- **MySQL target, `namespace` format, MariaDB**: the server's
  `CREATE TABLE` for that format fails on MariaDB 10.6 and 10.11 (error
  1064 at the generated `key_hash` column declared `STORED NOT NULL
  PRIMARY KEY`), so the target stays offline. The `access` format works. Same in `aursu.4`, master and this
  branch.

## Tests (media-gw, golang:1.27.4)

- `go mod tidy -compat=1.21` a second time: no change. `go build ./...`:
  ok. Cross-compile, all fifteen targets: ok.
- golangci-lint v2.15.0: 0 issues. govulncheck v1.10.0: no
  vulnerabilities.
- `go test -race ./internal/...`: ok; the `cmd` tests matching zip,
  speedtest, drive, notification, MySQL, marshalling and xl.meta: ok.
  `go test -tags kqueue,dev ./...` as uid 65534: 49 packages ok.
- msgp: every `//go:generate msgp` file regenerated with the v1.6.4 and the
  v1.6.5 generator: the 68 `*_gen.go` and `*_gen_test.go` files are
  byte-identical to each other and to the committed ones.

- **Advisories**: none for the new versions in OSV, the GitHub global
  database or the matching repositories. The bubbletea repository lists
  GHSA-qc58-pfg9-7pph (window-size reports over SSH); it is for
  `charm.land/bubbletea/v2`, not the v1 module linked here, and the server
  runs no TUI.
- **Live, single node with four drives; `aursu.4`, master `bbe373326` and
  this branch:**
  - S3 zip extension: zips with 5, 500, 30,000 and 70,000 (Zip64) entries
    uploaded with `x-minio-extract`, and one of 200 entries without it (its
    index is built on the first extract read). Written by `aursu.4` and
    read by the branch on the same drives, and the other way round: every
    listing complete (5/500/30,000/70,000/200) and every sampled entry's
    content right. The same within master and within the branch.
  - MySQL notification: targets on MySQL 8.4.13 (`caching_sha2_password`,
    plain and TLS), MySQL 5.7.44, MariaDB 10.6.20 and 10.11.10; three PUTs
    and a DELETE. All three binaries: the same targets online, the same
    rows (`namespace`: the two remaining keys; `access`: four events).
  - Drive speedtest through madmin, block sizes 4 MiB, 64 KiB and 2 KiB:
    parallel mode, every drive reports write and read throughput, no
    error, nothing left in `.minio.sys/tmp`, on all three binaries; serial
    mode zero on all three (above).
