# 14 — Release RELEASE.2026-12-06T05-43-55Z.aursu.9

Date: 2026-12-06.

| | |
|---|---|
| Tag | `RELEASE.2026-12-06T05-43-55Z.aursu.9` (annotated) on `master` `9cbb8cadd` (#152's merge) |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-12-06T05-43-55Z.aursu.9`, also `:latest` |
| Digest | `sha256:094a9f3cf4ca71802a4409044344687b6e48b06dc3a48c7127fa30b59edfc5de` (both tags) |
| Package | public: the manifest is served to an anonymous token (HTTP 200) |
| `minio --version` | `RELEASE.2026-12-06T05-43-55Z.aursu.9 (commit-id=9cbb8caddff0bade5e3186702f1495b41fb7cfb5)`, `go1.27.4 linux/amd64` |
| Workflow | "Release image" run `47614483522`, started by the tag push: build, version stamp, checks, publish, GitHub Release, then "Release binaries" (build, check on arm64, sign, attach); all green on the first attempt |
| GitHub Release | created by the run, title and text from `fork/releases/aursu.9.md`; latest |
| Binaries | `minio-linux-amd64` (122 564 768 bytes), `minio-linux-arm64` (114 098 336 bytes), each with `.sha256sum` and `.minisig` |
| Since `aursu.8` | #125–#128, #133–#152 |
| Console | `aursu/console` `5fffb7b1d` (was `e5e512c34`) |
| `mc` | `aursu/mc` `RELEASE.2026-12-05T17-47-52Z.aursu.5` / `f10820c7`, both `/usr/bin/mc` and the mc code linked into `minio` (was aursu.4 / `80b0637a`) |

## What is in it

The release text (`fork/releases/aursu.9.md`) has the details; in short:

### Security

- **The servers of a cluster count failed logins together** (#137, #145,
  #151; notes 92, 99, 104). Shared every 100 ms, best effort.
- **Lockouts kept, old failures forgotten** (#141, #145; notes 97, 99);
  **limiter tables bounded** at 50000 entries (#138, note 96).
- **FTP refuses temporary (STS) credentials at login** (#136, note 88).
- **PostPolicy fan-out keeps to what a plain upload may do** (#149, note
  102): metadata by allowlist, `s3:PutObjectFanOut` per entry, a list of
  about 20 MiB at most. Upstream has the same code.
- **Memory follows the data received, not the lengths peers and drives
  declare**: msgpack decoders of the server and madmin-go, the hand-written
  `xl.meta`, listing and grid decoders (#140, #142–#144, #147, #150; notes
  93, 98, 100, 103), the storage REST handlers (#126, note 85), the grid
  frame (#146, note 94).

### Fixed

- `mc admin heal` deletes dangling objects only with `--remove`, never in a
  dry run (#125, note 84).
- The dangling-deletion audit record names each drive's error (#127, note
  86).
- A panic on the server's own goroutines fails the request, not the server
  (#128, note 87).
- A server no longer exits when a peer starts while it saves `pool.bin`
  (#139, note 95).

### Changes users see

- The `.sha256sum` files name the asset (#134, note 90).
- Bundled `mc` aursu.5 (#152, note 101).

### Dependencies and build

- `aursu/msgp` v1.6.5-aursu.2 and `aursu/minio-madmin-go` v3.0.110-aursu.1
  replace upstream (#140, #143, #144).
- Console `5fffb7b1d`, its `mc` requirement at aursu.5; console code and
  UI unchanged (#152).
- `verify-build.sh`: a bounded wait for ready (#135, note 91).
- Chart and docker-compose at aursu.8 (#133); docs brought up to date
  (#148).

## Reviews

A review of #139–#149, before #149 merged: every claim was reproduced on
`master` before a fix was written. Accepted and fixed:

- fan-out: internal metadata and response headers through entries, a
  `COMPLIANCE` retention even root could not remove, the permission checked
  for the form's key only, an unbounded list, `Content-Type` lost —
  #149's second commit, note 102;
- `metacacheReader.forwardTo` (4.3 GB reserved, a panic near 2^32),
  `ListVersions` (146x), the legacy prefix (57.8x), `URLValues` (64 MiB) —
  #150, note 103;
- the shared login batch recycled by the grid pool (a data race under
  `-race`), a slow attempt that lost the failures before it — #151, note
  104.

Not applied, with the reasons in the notes: the POST policy's `$key`
conditions on every entry (would refuse the SDKs' fan-out; note 102),
default retention and hard quota on POST (upstream behaviour; note 102),
pooled maps kept at their largest size (note 103), log-line items (note
104).

Of the regressions found, #137 (fixed in #151), #145 (fixed in #151) and
a marginal one in #147 (fixed in #150) were ours; none of them was in
aursu.8. The rest are inherited from upstream.

## Checklist before the tag (`fork/releases/README.md`)

Run on `master` `9cbb8cadd`, the tagged commit.

| Check | Result |
|---|---|
| 1. `govulncheck` v1.10.0 `./...`, Go 1.27.4 | **No vulnerabilities found** |
| 2. UI audit, `yarn npm audit --recursive --environment production --no-deprecations`, `aursu/console` `5fffb7b1d` `web-app/` (Node 26.13.1, corepack 0.36.0, yarn 4.18.1) | **No audit suggestions** |
| 3. OSV, `github.com/minio/minio` | 28 entries, 15 CVEs, the same as at aursu.8; newest published 2026-06-25 |
| 3. OSV, all 278 `go.mod` modules and the four `replace` targets | none |
| 4. Libraries moved since aursu.8 | only the `replace` targets: console, mc, `aursu/msgp`, `aursu/minio-madmin-go`; no `require` line changed. No advisories for `tinylib/msgp`, `minio/madmin-go`, `philhofer/fwd`. GitHub global Go advisories published since 2026-12-03: none for a module in `go.mod` or `go.sum` |
| 5. Base images | the three pinned digests in `Dockerfile.release` resolve in their registries |
| 6. Release text | `fork/releases/aursu.9.md` in `master` (#152); the merge commit has no `[skip ci]` |
| 7. `mc` | aursu/mc aursu.5 (`f10820c7`), `govulncheck`: no vulnerabilities found |

## CI on the way

- #149: "Test Decom" failed on the `bucket2` ILM transition check, the
  flaky upstream test (report 05); rerun passed.
- #150, #151, #152: all jobs green.
- On the build server, `go test ./cmd/...` hangs in the endpoint tests
  when `/.dockerenv` exists (upstream treats the container as
  orchestrated and waits for DNS), and seven permission tests
  (`TestReadDirFail`, six `TestXLStorage*`) fail as root. Both happen on
  `master` before these changes as well; the runs remove `/.dockerenv`
  and run as uid 1000.

## Check of the published release

On the build server, everything downloaded from GitHub and ghcr:

- `:<tag>` and `:latest` resolve to the same digest; the manifest is served
  to an anonymous token. Image size 244 MB.
- `minio --version` prints the tag and `9cbb8cadd`; `mc --version` prints
  aursu/mc aursu.5 and `f10820c7`.
- **Binaries**, downloaded by
  `https://github.com/aursu/minio/releases/latest/download/minio-linux-<arch>`
  and kept under their asset names: `sha256sum -c minio-linux-<arch>.sha256sum`
  OK for both (the format of note 90; the check script of report 13, which
  saved the binary as `minio`, fails on these files, as intended);
  `minisign -V` with the public key
  `RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16`: "Signature and
  comment signature verified", trusted comment `minio-linux-<arch> RELEASE.2026-12-06T05-43-55Z.aursu.9`
  for both. `minio-linux-amd64` is byte-identical to `/usr/bin/minio` of
  the image (sha256 `720f42ad…`) and prints the tag and the commit.
- **Update information:** after the Pages run (`47615878388`),
  `aursu.github.io/server/minio/release/linux-<arch>/minio.sha256sum`
  names this release with the binaries' hashes.
- **Self-update from aursu.8:** the aursu.8 binary from its GitHub Release,
  four tmpfs drives, run as uid 1000 from a writable directory; `mc admin
  update` (mc aursu.5) reports "upgraded server from 2026-12-03T07:45:06Z to
  2026-12-06T05-43-55Z", the server restarts on aursu.9, the binary on disk
  is the aursu.9 one (`720f42ad…`); no panic or fatal line.
- **The image as uid 1000, two servers of two drives each:** a bucket, a
  3 MB object written through one server and read back through the other
  with the same SHA-256; all four drives `ok`.
- **Login failures counted by the cluster**, on the same two servers:
  `identity_builtin login_max_failures=3 login_backoff=0s
  login_lockout=1h` set by `mc admin config set` without a restart, a
  built-in user with `readwrite`. The right password over SFTP works on
  server 2; three wrong ones to server 1 from one address; then the right
  one is refused from that address on server 2 as well as on server 1,
  and accepted from another address on both. Server 1 logs
  `SFTP login limits: … locked out for 1h0m0s after 3 failures`, server 2
  `identity_builtin login limits: … after 3 failures (failures shared by
  the other servers)`; no panic or fatal line.

## After the tag

- The chart (`helm/minio`, version 5.4.5) and the docker-compose example
  default to this release.
- The site's install instructions follow the new checksum format (note
  90): pull request in `aursu.github.io`.
- `aursu/operator`: `DefaultMinIOImage` to this release.
