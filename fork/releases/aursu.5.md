crash fixes (object metadata from peers, SFTP, LDAP) and dependency updates

aursu.4 plus:

**Security**

- **Object metadata from another node is checked before use** (#83). A holder of the internode token (every node, and anyone with the root credentials) could store an object version with an erasure block size of 0 or a huge one. Every later GET of that object, and every heal, then ended the server process on the node serving it, so one anonymous client could take down every node of a cluster. Such metadata is now refused when it is written and treated as corrupt when it is read.
- **SFTP:** an authenticated SFTP user could crash the server by pipelining OPEN and READ (pkg/sftp GHSA-2cq8-f6vp-3rjq), or exhaust its memory with a large extended-attribute count: pkg/sftp 1.13.13 (#85).
- **LDAP:** malformed LDAP responses no longer crash the server: go-ldap 3.4.15, asn1-ber 1.5.8 (#85).
- **MySQL notification target:** a spoofed or intercepted MySQL server could crash the server (go-sql-driver/mysql GHSA-9qjq-77h9-895w): 1.10.2 (#66).
- **S3 Select on Parquet** (`MINIO_API_SELECT_PARQUET=on`): apache/thrift 0.24.0 fixes CVE-2026-43871 in Parquet metadata decoding; CVE-2026-41602 does not apply (#88).

**Changes you may notice**

- An object whose metadata is invalid on every drive answers GET and heal with an error. A plain DELETE of it fails, as for any object whose `xl.meta` is corrupt everywhere; remove it with `mc rm --force` (#83).
- Kafka notifications: without `MINIO_NOTIFY_KAFKA_VERSION` the producer speaks protocol 2.8.0 instead of 2.1.0; with a broker down, the logged error reads "EOF" (#66).
- PostgreSQL notifications: `sslmode=verify-ca` no longer checks the host name, as libpq defines it (#66).
- Prometheus 3 scrapes get text format 1.0.0; the v3 metrics endpoint sends `Vary` and accepts `name[]` filters (#74).
- Replication, batch replication and the S3 tier over plain http send `Content-Encoding: aws-chunked` and sign `Content-Type`: a proxy that rewrites `Content-Type` in front of an http target breaks the signature. https targets are unaffected (#80).
- FTP: on a TLS-enabled server without `force-tls`, clients that do not send `AUTH TLS` can now transfer files (their data connection used to hang); new `MLST` command (FEAT lists it); `STAT` sends a multi-line reply ending in "211 End" (#85).

**Dependencies**

Leaf modules, compress, highwayhash, reedsolomon, pgzip, msgp, xxh3, notification targets (Kafka, NATS, AMQP, MQTT, Redis, MySQL, PostgreSQL), prometheus, etcd 3.6, tiering SDKs, minio-go 7.4.1, madmin-go, sio, kms-go, SFTP/FTP/LDAP/OIDC/mTLS libraries and thrift, within their major versions (#66, #74, #80–#82, #85, #88). The on-disk format is unchanged; upgrades from RELEASE.2024-10-13, RELEASE.2025-03-12 and RELEASE.2025-04-22 are tested.

The runtime base image is Rocky Linux 9.9 ubi-micro (#90).
