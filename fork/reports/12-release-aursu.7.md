# 12 — Release RELEASE.2026-12-01T11-12-05Z.aursu.7

Date: 2026-12-01.

| | |
|---|---|
| Tag | `RELEASE.2026-12-01T11-12-05Z.aursu.7` (annotated) on `master` `c404cf5c2` (#119's merge) |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-12-01T11-12-05Z.aursu.7`, also `:latest` |
| Digest | `sha256:06a781cf6efea80d19074e37e20493c199d7336472a64a422dcd23b46c51ca2a` (both tags) |
| Package | public: the manifest is served to an anonymous token (HTTP 200) |
| `minio --version` | `RELEASE.2026-12-01T11-12-05Z.aursu.7 (commit-id=c404cf5c296b194e99fe139d6b723966363690b5)`, `go1.27.4 linux/amd64` |
| Workflow | "Release image" run `46634135319`, started by the tag push: build, version stamp, checks, publish, GitHub Release, then "Release binaries" (build, check on arm64, sign, attach); all green on the first attempt |
| GitHub Release | created by the run, title and text from `fork/releases/aursu.7.md`; latest |
| Binaries | `minio-linux-amd64` (122 253 472 bytes), `minio-linux-arm64` (113 836 192 bytes), each with `.sha256sum` and `.minisig`; the first release with binaries (#116, note 76) |
| Since `aursu.6` | #110–#117, #119 |
| Console | `aursu/console` `d967c7d09` (was `2466382726e0`) |
| `mc` | `aursu/mc` `RELEASE.2026-12-01T08-16-46Z.aursu.3` / `19557a5c`, both `/usr/bin/mc` and the mc code linked into `minio` (was aursu.1 for `/usr/bin/mc`, upstream `77f82e18` linked) |

## What is in it

### Security

- **A console user could claim any client address** (#112, note 74). The
  embedded console took its client's address from `X-Forwarded-For`,
  `X-Real-IP` or `Forwarded` as they arrived, from anyone, and passed it to
  the S3 API over loopback, which is trusted. A user limited by
  `aws:SourceIp` could get that access through the console by sending an
  allowed address, and the audit log recorded the claimed address. The
  server now rewrites the three headers in front of the console with the
  address the trusted proxy rules resolve. In upstream the S3 API itself
  trusted these headers from anyone (note 26), so this was the console's
  leftover path after #51, not a new upstream finding. Present in every
  earlier `aursu` release.

### Fixed

- With `api trusted_proxy_header` set to `x-real-ip` or `forwarded`,
  console users were seen as 127.0.0.1 (#112 with aursu/console #32, its
  note 20).
- **Before the release, a regression of #112 itself** (#117, note 77):
  rewriting `Forwarded` dropped its `proto=`, from which the console builds
  its single sign-on callback URL when `X-Forwarded-Proto` is absent.
  Behind a TLS proxy sending only `Forwarded`, the callback became
  `http://`. It was found in review and fixed before the tag. Measured with
  Keycloak: aursu.6 https, #112 http, #117 https.

### Changes users see

- The bundled `mc` runs `support perf`, `diag`, `profile`, `inspect` and
  `top` without SUBNET registration (#111, aursu/mc aursu.2).
- Links the server, the chart and the issue form show point at
  `aursu.github.io/minio` and `github.com/aursu/minio/issues` instead of
  `docs.min.io` and MinIO's Slack (#114, note 73).
- Linux binaries on the Release page (#116, note 76).

### Dependencies and build

- `replace github.com/minio/mc => aursu/mc` at aursu.3, so the mc code the
  console links into the server comes from the fork; `install-mc.sh` pins
  the same release (#111, #113, notes 72, 75).
- Console `d967c7d09`: #32 (forwarding headers) and #33 (its own `replace`
  of mc) (#112).
- `Dockerfile.release` builds both Linux binaries in its build stage and
  has a `dist` target; the image's `/usr/bin/minio` is unchanged by it
  (measured on aursu.6's tag, note 76).
- The chart's notes and values comments link to the fork's documentation
  (#114).

## Checklist before the tag (`fork/releases/README.md`)

Run on `master` `d3125a0f0` (#114's merge) and repeated on `0ef5ef446`
(#116's merge); the tagged commit `c404cf5c2` adds only release text.
`go.mod` and `go.sum` are the same on all three.

| Check | Result |
|---|---|
| 1. `govulncheck` v1.10.0 `./...`, Go 1.27.4 | **No vulnerabilities found**, none at module or package level (both runs) |
| 2. UI audit, `yarn npm audit --recursive --environment production --no-deprecations`, `aursu/console` `d967c7d09` `web-app/` (Node 26.13.1, corepack 0.36.0, yarn 4.18.1) | **No audit suggestions** |
| 3. OSV, `github.com/minio/minio` | 28 entries, 15 CVEs, the same as at aursu.6, all fixed or before the base; newest published 2026-06-25 |
| 3. OSV, all 274 `go.mod` requires | none |
| 4. Libraries moved since aursu.6 | only the fork's own console and mc; the mc `replace` moves no other module. GitHub global Go advisories published since 2026-11-29 (10): none for a module we require |
| 5. Base images | the three pinned digests in `Dockerfile.release` resolve in their registries |
| 6. Release text | `fork/releases/aursu.7.md` in `master` (#115, #119) |
| 7. `mc` | aursu/mc aursu.3 (`19557a5c`), `govulncheck` clean at every level (aursu/mc report 03) |

## Check of the published release

On the build server, everything downloaded from GitHub and ghcr:

- `:<tag>` and `:latest` resolve to the same digest; the manifest is served
  to an anonymous token.
- `minio --version` prints the tag and `c404cf5c2`; `mc --version` prints
  aursu/mc aursu.3 and `19557a5c`. Image size 243 MB.
- **Binaries**, downloaded by
  `https://github.com/aursu/minio/releases/latest/download/minio-linux-<arch>`:
  `sha256sum -c` of the `.sha256sum` file OK for both;
  `minisign -V` with the public key
  `RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16`: "Signature and
  comment signature verified", trusted comment
  `minio-linux-<arch> RELEASE.2026-12-01T11-12-05Z.aursu.7` for both.
  `minio-linux-amd64` is byte-identical to `/usr/bin/minio` of the image
  (sha256 `98d31e62…`) and prints the tag and the commit.
- **The image as uid 1000** (the chart's default `securityContext`), one
  node, four drives: the server starts, a bucket is created, a 3 MB object
  is written and read back with the same SHA-256; no panic or fatal line in
  the log.

The console checks were made on the branches before the merges (notes 74,
77): the client address matrix (forged headers 403, trusted proxies with
each header 200) and the SSO callback scheme behind a proxy.

## CI on the way

- #112: the first run failed `make lint` on gofumpt in the new test; fixed
  (`8ef8141d4`); 22/22.
- #117: "Go on ubuntu-24.04 - healing" failed once in `make verify`'s mc
  functional test `test_find` ("you already own it"): either a
  `mc-test-bucket-$RANDOM` name collision or a client retry; the mechanism
  was not shown. Rerun passed, 22/22. Recorded in the CI gotchas.
- #116: "Spell Check with Typos" failed twice downloading the typos binary
  (GitHub's asset CDN answered `618 jwt:expired`); the third attempt
  passed.
- #113: built on #112's branch to resolve a `go.mod`/`go.sum` conflict on
  neighbouring lines.
- #115, #119 (release text): green.

## After the tag

- The chart (`helm/minio`, version 5.4.3) and the docker-compose example
  default to this release.
- #118 (self-update from the fork's site with minisign, note 78) was merged
  after the tag and goes into aursu.8.
