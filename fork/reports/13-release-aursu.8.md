# 13 — Release RELEASE.2026-12-03T07-45-06Z.aursu.8

Date: 2026-12-03.

| | |
|---|---|
| Tag | `RELEASE.2026-12-03T07-45-06Z.aursu.8` (annotated) on `master` `72d6321fc` (#132's merge) |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-12-03T07-45-06Z.aursu.8`, also `:latest` |
| Digest | `sha256:067bd8e3df51048de4e0dea6482982e9ef139a93ab1769645f9caea143bc090d` (both tags) |
| Package | public: the manifest is served to an anonymous token (HTTP 200) |
| `minio --version` | `RELEASE.2026-12-03T07-45-06Z.aursu.8 (commit-id=72d6321fcdcc39e70f403fb0203a6fcd5260636d)`, `go1.27.4 linux/amd64` |
| Workflow | "Release image" run `47060533059`, started by the tag push: build, version stamp, checks, publish, GitHub Release, then "Release binaries" (build, check on arm64, sign, attach); all green on the first attempt |
| GitHub Release | created by the run, title and text from `fork/releases/aursu.8.md`; latest |
| Binaries | `minio-linux-amd64` (122 286 240 bytes), `minio-linux-arm64` (113 901 728 bytes), each with `.sha256sum` and `.minisig` |
| Since `aursu.7` | #118, #120–#124, #129–#132 |
| Console | `aursu/console` `e5e512c34` (was `d967c7d09`) |
| `mc` | `aursu/mc` `RELEASE.2026-12-01T13-56-00Z.aursu.4` / `80b0637a`, both `/usr/bin/mc` and the mc code linked into `minio` (was aursu.3 / `19557a5c`) |

## What is in it

### Security

- **SFTP and FTP login limits for built-in accounts** (#124, note 82). The
  secrets of built-in users, service accounts and the root user could be
  guessed over SFTP and FTP without limit. New dynamic subsystem
  `identity_builtin`, the keys and defaults of `identity_ldap`; the
  limiter moved to `internal/loginlimit`, shared by both. Per server.
- **A very large `login_backoff_factor` turned the LDAP lockout off**: the
  wait overflowed `time.Duration`; `NaN` was accepted (#124). In the
  shared limiter since note 30.

### Fixed

- **Parallel LDAP logins of one account from one address were refused**
  while another was checked (#129, note 83): measured live over SFTP,
  aursu.7 refused 47 of 80, aursu.8 0 of 80. A per-pair queue,
  `login_max_waiting` (16), `login_max_wait` (5s).
- **An invalid value in one dynamic config subsystem could leave others
  unapplied at startup** (map order); every subsystem is now applied and
  the errors joined (#124).

### Changes users see

- `mc admin update` from the fork's site, minisign-verified (#118, note
  78).
- Bundled `mc` aursu.4: `mc update` (#123, note 81).

### Dependencies and build

- Console `e5e512c34`: #34, #35 (its mc `replace` at aursu.4), #36 (`tar`
  resolved to `^8.0.4`, audit clean); console code and UI unchanged
  (#130, note 89).
- mc code linked into the server at aursu.4 (#123).
- Debug tools and the S3 Zip example updated (#121).

## Reviews

#124: seven reviews, the valid findings and their fixes are listed in
note 82 (sections per review); an eighth found nothing to change. #129:
two reviews, follow-up `fcc28ef18`, note 83 "Reviews". #124 coverage
measured: 209 of 214 changed statement lines, 212 of 214 after #132.

## Checklist before the tag (`fork/releases/README.md`)

Run on `master` `3765567c2` (#131's merge). #132 is test-only; `go.mod`
and `go.sum` are the same after it.

| Check | Result |
|---|---|
| 1. `govulncheck` v1.10.0 `./...`, Go 1.27.4 | **No vulnerabilities found**, symbol and module level |
| 2. UI audit, `yarn npm audit --recursive --environment production --no-deprecations`, `aursu/console` `e5e512c34` `web-app/` (Node 26.13.1, corepack 0.36.0, yarn 4.18.1) | **No audit suggestions** (at `d967c7d09`: 20 `tar` advisories, fixed by console #36) |
| 3. OSV, `github.com/minio/minio` | 28 entries, 15 CVEs, the same as at aursu.7; newest published 2026-06-25 |
| 3. OSV, all 274 `go.mod` requires and the two `replace` targets | none |
| 4. Libraries moved since aursu.7 | only the fork's console and mc. GitHub global Go advisories published since 2026-12-01 (15): one for a module we require, `nats-server` GHSA-3g5q-cfh2-cq67, not applicable (affects < 2.11.17 and 2.12.0–2.12.7; we have v2.15.3, used by two test files only) |
| 5. Base images | the three pinned digests in `Dockerfile.release` resolve in their registries |
| 6. Release text | `fork/releases/aursu.8.md` in `master` (#131) |
| 7. `mc` | aursu/mc aursu.4 (`80b0637a`), `govulncheck` clean at symbol and module level |

## CI on the way

- #124: one `internal/grid` flake under `-race`
  (`TestStreamSuite/testGenericsStreamRoundtrip`, `context canceled`);
  rerun passed.
- console #36: "Permissions Tests Part 2" failed before its tests:
  firefox headless not ready within 6 min; rerun passed.
- #129, #130, #131: 22/22. #130 was force-pushed twice before merge (note
  renumbered 88 → 89, its heading).

## Check of the published release

On the build server, everything downloaded from GitHub and ghcr:

- `:<tag>` and `:latest` resolve to the same digest; the manifest is served
  to an anonymous token.
- `minio --version` prints the tag and `72d6321fc`; `mc --version` prints
  aursu/mc aursu.4 and `80b0637a`. Image size 243 MB.
- **Binaries**, downloaded by
  `https://github.com/aursu/minio/releases/latest/download/minio-linux-<arch>`:
  `sha256sum -c` OK for both, the binary saved as `minio`, the name the
  `.sha256sum` file gives (the `dl.min.io` layout, since aursu.7);
  `minisign -V` with the public key
  `RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16`: "Signature and
  comment signature verified", trusted comment `minio-linux-<arch> RELEASE.2026-12-03T07-45-06Z.aursu.8`
  for both. `minio-linux-amd64` is byte-identical to `/usr/bin/minio` of
  the image (sha256 `d64c1afb…`) and prints the tag and the commit.
- **Update information:** after the Pages run (`47062849892`),
  `aursu.github.io/server/minio/release/linux-<arch>/minio.sha256sum`
  names this release with the binaries' hashes, so servers from aursu.8 on
  find their updates there.
- **The image as uid 1000** (the chart's default `securityContext`), one
  node, four drives: the server starts, a bucket is created, a 3 MB object
  is written and read back with the same SHA-256.
- **SFTP and FTP login limits** on the image, `identity_builtin
  login_max_failures=3 login_backoff=0s login_lockout=1h` set by `mc admin
  config set` without a restart, a built-in user with `readwrite`: three
  wrong passwords over SFTP from one address, then the right one refused
  there and accepted from another address; the same over FTP. The log has
  one line per lockout (`SFTP login limits: …`, `FTP login limits: …`), no
  panic or fatal line.

## After the tag

- The chart (`helm/minio`, version 5.4.4) and the docker-compose example
  default to this release; `helm template` renders the image.
- #125–#128 (aursu.9) were held until this tag; they merge cleanly into
  `72d6321fc`.
