# 15 — Release RELEASE.2026-12-08T14-23-01Z.aursu.10

Date: 2026-12-08.

| | |
|---|---|
| Tag | `RELEASE.2026-12-08T14-23-01Z.aursu.10` (annotated) on `master` `4a5c87ae0` (#162's merge) |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-12-08T14-23-01Z.aursu.10`, also `:latest` |
| Digest | `sha256:66d2a6f133d007996bff00f0fc09e98f91369be1a3c7622b82dd901092662233` (both tags) |
| Package | public: the manifest is served to an anonymous token (HTTP 200) |
| `minio --version` | `RELEASE.2026-12-08T14-23-01Z.aursu.10 (commit-id=4a5c87ae03882310507fd0854b0252b71c8c8df6)`, `go1.27.4 linux/amd64` |
| Workflow | "Release image" run `48080791321`, started by the tag push: build, check, publish; GitHub Release; "Release binaries" (build, check on arm64, attach); all green on the first attempt |
| GitHub Release | created by the run, title and text from `fork/releases/aursu.10.md`; latest |
| Binaries | `minio-linux-amd64` (122 552 480 bytes), `minio-linux-arm64` (114 098 336 bytes), each with `.sha256sum` and `.minisig` |
| Since `aursu.9` | #153–#164 |
| Console | `aursu/console` `35e17aadd7bfc5f034900ff5b0fc5613795a06c1` (was `5fffb7b1d`) |
| `mc` | unchanged: `aursu/mc` `RELEASE.2026-12-05T17-47-52Z.aursu.5` / `f10820c7` |

## What is in it

The release text (`fork/releases/aursu.10.md`) has the details; in short:

### Fixed

- **IAM, built-in users, service accounts and the console come up without
  the OpenID provider** (#159, note 111; console #38, console note 26).
  OpenID is retried in the background; STS answers 503 until it answers,
  with or without a `RoleArn` (#164, note 114); the console's SSO button
  returns without a restart.
- **The IAM start-up works on a copy of the server configuration** (#164,
  note 114): the identity lookups wrote into the live map while admin
  requests read it.
- **Servers restarted together serve again in seconds, not 15 s** (#160,
  note 110).
- **A peer's cancellation at start-up is retried** (#157, note 108).

### Security

- **The fan-out list is decoded after authentication**, at most 10000
  entries, at least one (#155, #163; notes 106, 113).
- **A shared login limit batch is counted while it is decoded** (#156,
  note 107).
- **The reserved-metadata check covers every internal key** (#158, note
  109).

### Changes users see

- `/minio/health/cluster` answers 200 while the OpenID provider is down
  (#159).
- Credentials issued through OpenID with a role policy get 403, not 503,
  from a server whose provider has not answered since it started (#159;
  stated in the release text, see Reviews). Claim-based credentials keep
  working (corrected 2026-12-08, see Reviews).

### Dependencies and build

- `aursu/msgp` `v1.6.5-aursu.3` and `aursu/minio-madmin-go`
  `v3.0.110-aursu.2` (#161, note 112): no generated file of the server
  changes.
- Console `35e17aadd7bfc5f034900ff5b0fc5613795a06c1` (#159).
- `9-ubi-micro` re-pinned after its weekly rebuild (#154, note 105).
- Report 14 and the chart at aursu.9 (#153).

## Reviews

Two reviews of #155–#162 before the tag, each claim checked against the
code before anything was changed.

The first, before #162 merged:

- accepted and fixed: a fan-out list `}` or `]` decoded to no entry and
  was stored as a plain upload without `s3:PutObject` — new in #155, never
  released (#163, note 113, exploit `fork/test/exploits/fanout-empty-list/`:
  204 and 64 MiB written on `master`, 403 on aursu.9, 400 with the fix);
  the IAM start-up wrote the live configuration (#164; 8 race reports under
  `-race` on `master`); STS with a `RoleArn` got 400 while OpenID was
  pending (#164, measured live);
- rejected: a CPU spin in `grid.Connection.WaitForConnect` on
  `StateShutdown` (that state is set only by a debug hook), the order of
  `watchPeerConnects` (the sets already hold the drives the server reached),
  and "a rolling restart was not affected" (note 110 explains it).

The second, independent of the first (given only the code and the
question): found the three defects above again (the configuration race
also as a process exit, `concurrent map iteration and map write`, in a
stress test), and one more behaviour: credentials issued through OpenID,
and service accounts created from them, get 403 from a server whose
provider is pending, where aursu.9 answered a retriable 503. Kept for
this release and stated in the release text and note 111; loading the
role ARNs and the claim name from the configuration, without the
provider, is planned next. **Corrected after the release** (live check,
note 115): only credentials with a role policy, and their service
accounts, get 403; claim-based credentials keep working, because their
policy is stored as the parent user's mapping when they are issued. The
release text was corrected the same day; reading the role ARNs from the
configuration is #166. Also planned, both inherited from upstream: the
POST form's memory budget is per part, not per form (about 1 GiB before
the signature check), and POST uploads skip the hard bucket quota.

## Checklist before the tag (`fork/releases/README.md`)

Run on `master` `8213e161e`. #163, #164 and #162, merged after it, change
neither `go.mod`, `go.sum` nor `Dockerfile.release`.

| Check | Result |
|---|---|
| 1. `govulncheck` v1.10.0 `./...`, Go 1.27.4 | **No vulnerabilities found** |
| 2. UI audit, `yarn npm audit --recursive --environment production --no-deprecations`, `aursu/console` `35e17aadd7bfc5f034900ff5b0fc5613795a06c1` `web-app/` (Node 26.13.1, corepack 0.36.0, yarn 4.18.1) | **No audit suggestions** |
| 3. OSV, `github.com/minio/minio` | 28 entries, 15 CVEs, the same as at aursu.9; newest published 2026-06-25 |
| 3. OSV, all 278 `go.mod` modules and the `replace` targets | none |
| 4. Libraries moved since aursu.9 | only the `replace` targets (console, `aursu/msgp`, `aursu/minio-madmin-go`); `golang.org/x/net` became a direct requirement at the same version. GitHub global Go advisories published since 2026-12-03: none for a module in `go.mod` or `go.sum` |
| 5. Base images | the three pinned digests in `Dockerfile.release` resolve; checked again on `4a5c87ae0` right before the tag |
| 6. Release text | `fork/releases/aursu.10.md` in `master` (#162); the merge commit has no skip-ci marker |
| 7. `mc` | aursu/mc aursu.5 (`f10820c7`), unchanged; `govulncheck`: no vulnerabilities found |

## CI on the way

- #162: "Spell Check with Typos" read the console's short commit hash
  as a misspelling; the text names the full hash.
- #163: "runner / shfmt" asked for single quotes in the exploit's
  `e2e.sh`; changed as `shfmt -s` writes it.
- Every other job of #162, #163 and #164 green.

## Check of the published release

On the build server, everything downloaded from GitHub and ghcr:

- `:<tag>` and `:latest` resolve to the same digest; the manifest is served
  to an anonymous token. Image size 244 MB.
- `minio --version` prints the tag and `4a5c87ae0`; `mc --version` prints
  aursu/mc aursu.5 and `f10820c7`.
- **Binaries**, downloaded by
  `https://github.com/aursu/minio/releases/latest/download/minio-linux-<arch>`:
  `sha256sum -c minio-linux-<arch>.sha256sum` OK for both; `minisign -V`
  with the public key
  `RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16`: "Signature and
  comment signature verified", trusted comment
  `minio-linux-<arch> RELEASE.2026-12-08T14-23-01Z.aursu.10` for both.
  `minio-linux-amd64` is byte-identical to `/usr/bin/minio` of the image
  (sha256 `26a918c4…`) and prints the tag and the commit.
- **Update information:** after the Pages run (`48091760198`),
  `aursu.github.io/server/minio/release/linux-<arch>/minio.sha256sum`
  names this release with the binaries' hashes.
- **Self-update from aursu.9:** the aursu.9 binary from its GitHub Release,
  four drives, run as uid 1000 from a writable directory; `mc admin
  update` (mc aursu.5) reports "upgraded server from 2026-12-06T05:43:55Z
  to 2026-12-08T14-23-01Z", the server restarts on aursu.10 with 4/4
  drives OK, the binary on disk is the aursu.10 one (`26a918c4…`); no panic
  or fatal line.
- **The image as uid 1000, two servers of two drives each, the OpenID
  provider unreachable** (`config_url` refuses connections): both servers
  answer 200 on `/minio/health/live` and `/minio/health/cluster`; a 3 MB
  object written through one server and read back through the other with
  the same SHA-256; a built-in user writes through the second server; all
  four drives `ok`; no panic or fatal line.
- **STS while OpenID is pending**, one server: `AssumeRoleWithWebIdentity`
  answers 503 `STSIAMNotInitialized` without and with a `RoleArn`.
- **The fan-out exploit** (`fork/test/exploits/fanout-empty-list/e2e.sh`):
  a user allowed only `s3:PutObjectFanOut` gets 400 `MalformedPOSTRequest`
  for the lists `}` and `]`, nothing written; the controls answer 403 (no
  list) and 200 (one entry).

## After the tag

- The chart (`helm/minio`, version 5.4.6) and the docker-compose example
  default to this release (this pull request).
- `aursu/operator`: `DefaultMinIOImage` to this release is left to the
  operator's own work.
