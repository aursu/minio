# 226 — KES from its signed release; the KMS guide on the fork's KES docs

Date: 2026-12-23. aursu.20 D-K.

## What

- **`buildscripts/install-kes.sh`** installs the release binary of
  aursu/minio-kes `2025-03-12T09-35-18Z.aursu.1`. It no longer builds the
  pinned upstream tag `2025-03-12T09-35-18Z` from source (note 176).
  - It downloads `kes-linux-<arch>` and its `.minisig`.
  - Before installing, it checks them with the fork's release key
    (minisign key ID `2E3AFDFB5DE980EF`, the server's
    `defaultMinisignPubkey`). The signed trusted comment must be exactly
    `kes-linux-<arch> <tag>`.
  - Nothing is installed on any failure.
  - `KES_RELEASE_TAG` overrides the release; `KES_COMMIT` is gone.
- **`buildscripts/minisign-verify.go`** (`go:build ignore`, run with
  `go run`) does the check. It uses `aead.dev/minisign`, which `go.mod`
  already has for the server's own update check, and it repeats that
  check's rule (`cmd/update-security.go`, note 186).
- **`docs/kms/README.md`:**
  - The quick start runs a local `kes server --dev` from the fork's signed
    release, instead of KES at `play.min.io:7373`.
  - MinIO trusts the dev server's self-signed certificate through
    `MINIO_KMS_KES_CAPATH`, saved with `openssl s_client`.
  - Every KES link goes to https://aursu.github.io/minio/kes/: the five key
    stores, the configuration example, configuration, TLS proxy and
    concepts.
- **`docs/kms/IAM.md`:** the Getting Started link goes to the fork's site,
  and "KES (minio/kes)" becomes aursu/minio-kes.

## Why

- **The plan's D-K.** The fork's KES has had signed releases since
  2026-12-18. Note 176 built from source because there were none.
  - A signed binary is what users install, so the tests now run that
    binary.
  - The download takes seconds, where the build took 20 s; it needs no Go
    toolchain for KES and no git fetch.
  - The binary is fixed by tag and signature, not by a commit and a build
    environment.
- **The quick start did not work.** On 2026-12-23 `play.min.io:7373`
  accepted no TCP connection within 30 s, from the Mac and from media-gw.
  Port 443 of the same host answered in 0.2 s. Its root identity also came
  from the archived minio/kes. Every wiki link went to minio/kes, archived
  upstream.

## Alternatives rejected

- **The `minisign` CLI in the script.** Ubuntu runners do not have it, so
  every job would install a package. The Go library is already a
  dependency, and the scripts that call `install-kes.sh` need Go anyway:
  they build mc with `install-mc.sh`.
- **Check the signature only, not the trusted comment.** Any binary the
  fork ever signed would pass: another release, or the other architecture.
  With the check, the signed arm64 binary served as `kes-linux-amd64` is
  refused.
- **A pinned SHA-256 per binary in the script.** The signature with the
  fork key already fixes the content; a second pin would have to be
  updated with every KES release and protects nothing more.
- **Keep the source build as a fallback** for other platforms. Two paths
  to one tool, and the CI runs only Linux. On another OS the script says
  so; a developer can put a `kes` binary at the destination, which the
  callers' `[ -f ./kes ]` check accepts.
- **Only replace the links in the quick start** and keep `play.min.io`:
  the guide's first command would still fail.

## Limits

- Linux amd64 and arm64 only, the platforms the releases carry.
- The README pins the release in its commands. A newer KES release does
  not change the guide, which links the releases page.

## Tests

Home repo `workspace/minio-fork/tools/aursu20-phase0/dk/`, media-gw,
`golang:1.27.5`, uid 1000:

| Check | Result |
|---|---|
| the pinned release | installed; `kes --version` = `2025-03-12T09-35-18Z.aursu.1` |
| a tag that does not exist | "cannot download", exit 1, no file |
| served locally, genuine (control) | installed |
| binary changed by one byte | "signature verification failed", exit 1, no file |
| signed arm64 binary served as amd64 | "signed as kes-linux-arm64 …", exit 1, no file |
| amd64 binary with the arm64 signature | "signature verification failed", exit 1, no file |
| mutation: trusted-comment check removed | the arm64 case installs: caught |

The functional run, `dk-functional.sh`:

| Check | Result |
|---|---|
| `shfmt -s -d buildscripts/install-kes.sh` (v3.12.0) | clean |
| `pbac-tests.sh` with the signed KES | exit 0 in 24 s |
| `decom-encrypted-kes.sh` with the signed KES | exit 0 in 96 s, no `BUG` line |
| README quick start, step by step | MinIO starts on the dev KES; `kes.crt` is `CN=localhost`, SAN `127.0.0.1` |
| `mc admin kms key status` | `my-minio-key`: encryption ✔, decryption ✔ |
| a bucket with `mc encrypt set sse-s3` | the object reads back; `mc stat` shows SSE-S3 |
