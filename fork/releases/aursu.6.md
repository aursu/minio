uploads during a new cluster's start keep their redundancy, mc from aursu/mc, serial drive speedtest fixed, dependency updates

aursu.5 plus:

**Security**

- **The bundled `mc`** is now aursu/mc `RELEASE.2026-11-30T08-55-22Z.aursu.1` instead of upstream's last release of 2025-08-13 (#105). A hostile S3 endpoint could crash the old `mc` with one zstd-compressed response (klauspost/compress GO-2026-6865); `govulncheck` finds no vulnerability that `mc` reaches. `mc --version` prints the aursu tag.

**Fixed**

- **Objects uploaded while a new cluster starts up could be stored without redundancy.** About a second after its first start, a node rebuilt its own healthy drives and discarded the uploads that other nodes were writing to them at that moment. Those uploads were still acknowledged, with fewer copies than the storage class promises: in a 4-node cluster with 16-drive sets at `EC:4`, no spare copy at all. One more lost drive then made such an object unrecoverable, and healing removed it. A node restarted with a replaced, empty drive could take the same path. The node now keeps its drives (#103). Every earlier aursu release has this defect.
- **`mc support perf drive --serial`** reported zero write and read throughput on every drive, without an error: in serial mode no I/O ran at all. It now measures, with four concurrent streams per drive as parallel mode does (#101). Every earlier aursu release has this defect.

**Changes you may notice**

- MySQL notification target: go-sql-driver/mysql 1.11.0 names MySQL 8.0 and MariaDB 10.11 as its minimum supported servers. MySQL 5.7 and MariaDB 10.6 were tested and still work (#100).
- Drive speedtest with a block size under 4 KiB reads through the page cache, dropping it as it goes, instead of with direct I/O (#100).

**Known issue (not new)**

- MySQL notification target with `format=namespace` on MariaDB: the server's `CREATE TABLE` fails (error 1064) and the target stays offline. `format=access` works. The same in every earlier release.

**Dependencies**

JWT/JOSE libraries (go-jose 4.1.9, jwx 2.1.7), Google Cloud support libraries and OpenTelemetry, the console's libraries in step with the server (go-openapi 1.0, minio/mc 2025-11, grpc-gateway 2.33.0), MySQL driver 1.11.0, msgp 1.6.5, dperf 0.7.1, zipindex 0.5.1 and the remaining indirect modules, within their major versions (#91, #94, #95, #97, #100). None of the library advisories this clears is reachable in the server. The on-disk format, the zip index format and the console's security headers are unchanged.
