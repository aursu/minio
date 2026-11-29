# 53 — SFTP, FTP, LDAP, OIDC and mTLS libraries (group G)

Date: 2026-11-29. Plan 04 step 2.4, group G (note 40). Note 52 is the
main session's (erasure geometry from a peer).

## What

`go get aead.dev/mtls@v0.3.0 github.com/coreos/go-oidc/v3@v3.21.0
github.com/go-ldap/ldap/v3@v3.4.15 github.com/pkg/sftp@v1.13.13
goftp.io/server/v2@v2.0.3`, then `go mod tidy -compat=1.21`:

| Module | From | To | Latest |
|---|---|---|---|
| github.com/pkg/sftp | v1.13.9 | v1.13.13 | v1.13.13 |
| goftp.io/server/v2 | v2.0.1 | v2.0.3 | v2.0.3 |
| github.com/go-ldap/ldap/v3 | v3.4.11 | v3.4.15 | v3.4.15 |
| github.com/go-asn1-ber/asn1-ber (indirect) | v1.5.8-0.20250403174932-29230038a667 | v1.5.8 | v1.5.8 |
| github.com/coreos/go-oidc/v3 | v3.14.1 | v3.21.0 | v3.21.0 |
| aead.dev/mtls | v0.2.1 | v0.3.0 | v0.4.0 |

Nothing else moves. No code change.

| Library | Where the server uses it |
|---|---|
| pkg/sftp | the SFTP server (`cmd/sftp-server.go`: `sftp.NewRequestServer` with MinIO's handlers, `cmd/sftp-server-driver.go`) |
| goftp | the FTP/FTPS server (`cmd/ftp-server.go`, `cmd/ftp-server-driver.go`) |
| go-ldap, asn1-ber | LDAP identity: bind, search, StartTLS (`internal/config/identity/ldap`, `minio/pkg/v3/ldap`) |
| go-oidc | only `MockOpenIDTestUserInteraction` in `cmd/utils.go`, a helper of the OpenID integration tests; linked into the binary, never called by the server. The server's own OpenID code is `internal/config/identity/openid` |
| mtls | `mtls.ParsePrivateKey` for the KMS API key (`internal/kms/config.go`) |

## pkg/sftp: a crash any SFTP user could cause

**GHSA-2cq8-f6vp-3rjq** (published 2026-11-24, fixed in v1.13.13).
`RequestServer` registered a new handle before `Request.open()` set
`r.Method`. A client that pipelines `OPEN` and a `READ` on the handle it is
about to get (handles are sequential) makes a read worker see a torn
`r.Method` string and dereference nil; the worker has no `recover`, so the
whole process exits. MinIO serves SFTP through `RequestServer`, so any
authenticated SFTP user can stop the server, for every client and every
protocol. v1.13.13 publishes the handle only after `open` succeeded. The
advisory is in pkg/sftp's repository only: as of 2026-11-29 neither the
GitHub global database nor OSV has it, so `govulncheck` does not report
it.

Reproduced live (below): the `aursu.4` binary died with this exact panic.

Other pkg/sftp fixes, not reachable through MinIO:

- v1.13.11 bounds the allocation for an attribute block's extended-count
  (a small packet could ask for gigabytes). `RequestServer` keeps the raw
  attributes and parses them only when a handler calls
  `Request.Attributes()`; MinIO's handlers never do.
- GHSA-h959-g3h6-w76c, GHSA-47hq-m6q9-3rm6 (read-only bypass in
  `sftp.Server`) and GHSA-xgcg-wgmj-5rw3 (`Client.RemoveAll`) concern the
  plain server and the client, which MinIO does not use.
- v1.13.12: packets that fail to unmarshal are no longer dispatched;
  v1.13.13: `SSH_FXP_RENAME` no longer replaces an existing file (MinIO's
  handler answers rename with "not supported" anyway).

## goftp 2.0.1 → 2.0.3

- **FTPS without `force-tls`:** the passive data listener was wrapped in
  TLS whenever the server had a certificate, even for a session that never
  sent `AUTH TLS`; such a plain client could log in but every transfer
  failed. Now the data connection uses TLS only if the session does.
  (With `force-tls=true` every command but `AUTH TLS` is still refused
  on a plain session, `session.go`.)
- New `MLST` command (RFC 3659); `FEAT` advertises
  `MLST Type*;Modify*;Size*;` and no longer lists `MLSD` separately (it
  still works).
- `STAT` without an argument: proper multi-line reply, which now ends
  `211 End` and shows the server name.
- `Context` now implements `context.Context`; the driver interface is
  otherwise unchanged.

## go-ldap 3.4.11 → 3.4.15, asn1-ber 1.5.8

Parsing of responses is stricter and no longer panics on malformed ones:
`GetLDAPError` (3.4.13), malformed responses and DN values (3.4.14),
malformed attributes, packet child counts and bounds, out-of-range result
codes (3.4.15); asn1-ber guards against deeply nested packets and wrapping
lengths. A malicious or broken LDAP server (or a man in the middle before
StartTLS) could crash MinIO with v3.4.11. Also: DN values with unescaped
special characters are rejected (RFC 4514), `ldapi://` URLs are parsed
per RFC 4516, and `Unbind` no longer deadlocks `Close`.

## go-oidc 3.14.1 → 3.21.0

Verifies the token signature before parsing claims (3.15.0), ignores JWKs
with unknown key types or algorithms instead of failing (3.20, 3.21). Only
the test helper calls it.

## mtls 0.2.1 → 0.3.0, not 0.4.0

v0.3.0 differs from v0.2.1 only in the upstream CI file. v0.4.0 does not
build for 32-bit targets (note 50). The KMS API key parsing is unchanged.

## Tests (media-gw, golang:1.27.4)

Unit, on this branch:

- `go mod tidy -compat=1.21` a second time: no change. `go build ./...`:
  ok. Cross-compile, all fifteen targets: ok (mtls v0.3.0 builds for
  linux/arm, linux/386 and linux/mips).
- golangci-lint v2.15.0: 0 issues. govulncheck v1.10.0: no
  vulnerabilities (it does not know GHSA-2cq8, above). GitHub global
  database and OSV: no advisory for any of the six modules; pkg/sftp's
  repository lists the four above.
- `go test -race` for `./internal/...` and for the `cmd` tests matching
  SFTP, FTP, LDAP, OpenID, STS, KMS, IAM, policy, service account and
  AssumeRole: ok. `go test -tags kqueue,dev ./...` as uid 65534: 49
  packages ok.

**GHSA-2cq8 live.** A single-node server with SFTP; a client (scratch
`sftprace`, `golang.org/x/crypto/ssh`) on 16 SSH connections opens SFTP
sessions one after another, each pipelining 500 × (`OPEN` of an existing
object for reading, `READ` on the handle the server is about to assign).

| Server | Result |
|---|---|
| `aursu.4` (pkg/sftp 1.13.9) | **process died** after 10 min 53 s, 23,046 sessions: `panic: runtime error: invalid memory address or nil pointer dereference` in `github.com/pkg/sftp.(*Request).call`, exit status 2 |
| this branch (pkg/sftp 1.13.13) | no crash in 20 min, 40,295 sessions |

One connection was not enough within 8 minutes (about 4 sessions a second:
every `OPEN` reaches the object layer), nor was `OPENDIR` of `/` in 5.

**FTP, FTPS and SFTP sessions** (scratch `ftpchk.py`: Python `ftplib` and
paramiko; and `curl` for FTPS), the `aursu.4` binary, a build of master
and this branch, all single-node:

- SFTP: list, put 3 MiB, stat, get, ranged read, mkdir, remove, rmdir,
  wrong password refused, service account login; `chmod` and `rename`
  answer "operation unsupported" as before. Identical on all three.
- FTP: login, `FEAT`, `CWD`, `STOR`, `SIZE`, `RETR`, `NLST`, `LIST`,
  `MLSD`, `MKD`, `DELE`, `RMD`, wrong password refused, service account
  login. Identical, except: `FEAT` lists `MLST Type*;Modify*;Size*;`
  instead of `MLSD`; `MLST` works (500 before); `STAT` ends with `211 End`
  and its reply no longer desynchronises the client (with 2.0.1 `ftplib`
  read the following replies out of step).
- FTPS (`curl --ssl-reqd`): upload, download, list, `PROT C`: identical.
  A plain client on the TLS-enabled server (no `AUTH TLS`): uploads on
  this branch, hangs on the data connection with `aursu.4` and master.
  (Python's `ftplib.FTP_TLS` with `PROT P` times out on every version; a
  client quirk, `curl` works.)
- `REST` + `RETR` returns a truncated file on master and on this branch,
  whole with `aursu.4`: the minio-go defect of note 54, fixed separately
  (#84), not something this group changes.

**LDAP** is checked by CI (the IAM jobs with OpenLDAP, the same image as
upstream's): the image does not start on media-gw (`slapd failed with
status 53` while loading its bootstrap LDIF, also with a low `nofile`
limit, `LDAP_TLS=false` and the CI's host name), so no local comparison.
**OIDC**: only the test helper changes, and the OpenID IAM jobs use it.

**Not run:** malformed LDAP responses (the go-ldap fixes are parser
guards; no hostile LDAP server here), Active Directory.
