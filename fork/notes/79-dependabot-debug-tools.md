# 79 — Dependabot: the debugging tools' modules and the s3zip JS example

Date: 2026-12-01.

## What

GitHub reported 34 open Dependabot alerts on `master` (14 critical, 6
high, 13 moderate, 1 low). All of them are outside the server's module:

| Manifest | Alerts | Packages |
|---|---|---|
| `docs/debugging/inspect/go.mod` | 16 | `golang.org/x/crypto` 0.35.0 (`ssh`, `ssh/agent`), `klauspost/compress` 1.17.11 (`s2`) |
| `docs/debugging/s3-verify/go.mod` | 17 | the same, and `golang.org/x/net` 0.38.0 (`html`) |
| `docs/extensions/s3zip/examples/aws-js/package.json` | 1 (low) | `aws-sdk` v2: region parameter validation; no fixed v2 release, the SDK is end of life |

The server (`go.mod`), the release image and the release binaries have
none.

- **`inspect`, `s3-verify`**: their requirements move to the server's
  versions (`klauspost/compress` 1.20.5, `madmin-go` 3.0.110, `minio-go`
  7.4.1, `minio/pkg` 3.1.3, `msgp` 1.6.5, `x/crypto` 0.59.0, `x/net`
  0.63.0, `x/sys` 0.50.0, `x/text` 0.44.0), `go 1.26.0` / `toolchain
  go1.27.4` like the root module, then `go mod tidy`. No code changes.
- **s3zip example**: rewritten for the AWS SDK for JavaScript v3
  (`@aws-sdk/client-s3` 3.1170.0, Node ≥ 20). The `x-minio-extract`
  header is added by a middleware in the `build` step, before signing,
  where v2 used the request's `build` event. The README names SDK v3.

## Why

`govulncheck` v1.10.0 on both tools before the change: "Your code is
affected by 0 vulnerabilities" (22 and 38 vulnerabilities in required
modules, none called). The critical alerts are in `x/crypto/ssh`, which
neither tool uses. So nothing was exploitable through them, but 34 open
alerts, 14 critical, hide any real one that appears; and `make build`
builds these tools (`docs/debugging/build.sh`).

The example could have been deleted; the s3zip README links it as the
JavaScript way to use the extension, so it was moved to the maintained
SDK instead.

## Tests

On the build server (Go 1.27.4):

- both tools build; `govulncheck` v1.10.0: "No vulnerabilities found" for
  each (none in required modules either);
- `s3-verify` against a sandbox (`ghcr.io/aursu/minio` aursu.7) compared a
  bucket with itself: "all readable"; `inspect -h` runs.
- The example (Node 26.13.1, `npm install`): against the same sandbox, with
  a ZIP holding `data.csv` and `other.txt` at
  `your-bucket/path/to/file.zip`, it listed both files inside the archive
  and wrote `/tmp/data.csv` with the archived content.

## Not changed

The other debugging tools (`pprofgoparser`, `reorder-disks`, `xattr`) have
no requirements with alerts.
