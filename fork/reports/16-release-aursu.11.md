# 16 — Release RELEASE.2026-12-09T01-05-51Z.aursu.11

Date: 2026-12-09.

| | |
|---|---|
| Tag | `RELEASE.2026-12-09T01-05-51Z.aursu.11` (annotated) on `master` `d0a117102` (#176's merge) |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-12-09T01-05-51Z.aursu.11`, also `:latest` |
| Digest | `sha256:061031423f2c7ad89c4beba97169d31bf2b3b8ab6ddbdbdbdfc8b1dd7d180dbb` (both tags) |
| Package | public: the manifest is served to an anonymous token (HTTP 200) |
| `minio --version` | `RELEASE.2026-12-09T01-05-51Z.aursu.11 (commit-id=d0a117102e94fe85ca7e0f565d074b9dfb561d74)`, `go1.27.4 linux/amd64` |
| Workflow | "Release image" run `48201863655`, started by the tag push: build, check, publish; GitHub Release; "Release binaries" (build, check on arm64, attach); all green on the first attempt |
| GitHub Release | created by the run, title and text from `fork/releases/aursu.11.md`; latest |
| Binaries | `minio-linux-amd64` (122 568 864 bytes), `minio-linux-arm64` (114 163 872 bytes), each with `.sha256sum` and `.minisig` |
| Since `aursu.10` | #165–#176 |
| Console | unchanged: `aursu/console` `35e17aadd7bfc5f034900ff5b0fc5613795a06c1` |
| `mc` | unchanged: `aursu/mc` `RELEASE.2026-12-05T17-47-52Z.aursu.5` / `f10820c7` |

## What is in it

The release text (`fork/releases/aursu.11.md`) has the details; in short:

### Fixed

- Credentials issued through OpenID keep working on a server restarted
  while the provider is down: role ARNs (#166, note 115) and the policy
  claim name (#172, note 120) are read from the configuration.
- OpenID configured by environment variables is no longer lost when an
  administrator's configuration command meets the background retry
  (#174, note 121).
- Reading the server configuration through the admin API no longer races
  with a dynamic configuration change (#171, note 119).

### Security

- One memory budget for an unauthenticated POST form's fields (#168, note
  116): about 1 GB per request before, about 25–30 MB now.
- PostPolicy uploads obey the bucket's hard quota (#169, note 117).
- PostPolicy uploads get the bucket's default retention (#170, note 118),
  ~~with `s3:PutObjectRetention` required as for a PUT~~ (**corrected
  2026-12-09**: a PUT does not require it; note 125 removes the requirement
  from POST).

### Other

- Small fixes (#175, note 122): `LookupRoles` handles the removed
  `jwks_url` key itself; the unsupported-vendor message names the vendor;
  form-field buffers return to the pool without `Reset`; the fan-out docs
  describe a blank list.
- The aursu.10 release text corrected twice (#167, #172); its GitHub
  Release text rewritten.
- Chart 5.4.6 and report 15 (#165); docs corrections by the parallel
  session (#173).

## Reviews

Two reviews after aursu.10, each claim checked against the code before
anything changed:

- An independent review of #155–#162 found the OpenID credential gap (F3),
  the POST form budget (F6) and the missing quota check on POST (F7b):
  #166 (after a live bench showed that only role-ARN credentials were
  affected — the claim-based ones keep their policy as a parent mapping),
  #168, #169. The default retention on POST, listed as "not covered" in
  note 102, became #170.
- A review of #162–#168 was verified claim by claim by a second,
  independent reviewer, who reproduced its central claims: the admin
  handlers' unlocked configuration copy ending the process (#171), the
  environment switched off by a validation while OpenID was pending (#174),
  claim-based service accounts on etcd IAM (#172); the small items went
  into #175. Its two-phase OpenID refactor, `Token` tail check and
  transport rework were not needed.

## Checklist before the tag (`fork/releases/README.md`)

Run on `master` `7bd99d4eb`; #176 (the release text) merged after it.
`go.mod`, `go.sum` and `Dockerfile.release` are unchanged since aursu.10.

| Check | Result |
|---|---|
| 1. `govulncheck` v1.10.0 `./...`, Go 1.27.4 (DB updated 2026-12-04) | **No vulnerabilities found** |
| 2. UI audit, `yarn npm audit --recursive --environment production --no-deprecations`, `aursu/console` `35e17aadd7bfc5f034900ff5b0fc5613795a06c1` `web-app/` (Node 26.13.1, yarn 4.18.1) | **No audit suggestions** |
| 3. OSV, `github.com/minio/minio` | 28 entries, 15 CVEs, unchanged; newest published 2026-06-25 |
| 3. OSV, all 278 `go.mod` modules and the `replace` targets | none |
| 4. Libraries moved since aursu.10 | none; GitHub global Go advisories published since 2026-12-08: 4 packages, none in `go.sum` |
| 5. Base images | the three pinned digests resolve; checked again right before the tag |
| 6. Release text | `fork/releases/aursu.11.md` in `master` (#176); the merge commit has no skip-ci marker |
| 7. `mc` | aursu/mc aursu.5 (`f10820c7`), unchanged; `govulncheck`: no vulnerabilities found |

## CI on the way

- #175 was retargeted to `master` by GitHub when #172's branch was deleted
  and merged without its own full CI; its code ran in #174's full CI (22 of
  22), which was updated with `master` after #175.
- Every other PR of this release: all jobs green.

## Check of the published release

On the build server, everything downloaded from GitHub and ghcr:

- `:<tag>` and `:latest` resolve to the same digest; the manifest is served
  to an anonymous token. Image size 244 MB.
- `minio --version` prints the tag and `d0a117102`; `mc --version` prints
  aursu/mc aursu.5 and `f10820c7`.
- **Binaries**, downloaded by
  `https://github.com/aursu/minio/releases/latest/download/minio-linux-<arch>`:
  `sha256sum -c` OK for both; `minisign -V` with the public key
  `RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16` verified,
  trusted comment `minio-linux-<arch> RELEASE.2026-12-09T01-05-51Z.aursu.11`
  for both. `minio-linux-amd64` is byte-identical to `/usr/bin/minio` of the
  image (sha256 `b852d9a8…`).
- **Update information:** after the Pages run (`48203997974`),
  `aursu.github.io/server/minio/release/linux-<arch>/minio.sha256sum` names
  this release. The Pages CDN serves that file with `max-age=600`: a
  self-update in the first minutes after the run still sees the previous
  release.
- **Self-update from aursu.10:** the aursu.10 binary from its GitHub
  Release, four drives, uid 1000; once the CDN served the new file, `mc
  admin update` reports "upgraded server from 2026-12-08T14:23:01Z to
  2026-12-09T01-05-51Z", the server restarts on aursu.11 with 4/4 drives
  OK, the binary on disk is the aursu.11 one; no panic or fatal line.
- **This release's fixes on the published image:**
  - hard quota 1 MiB (`fork/test/exploits/post-quota/`): a 2 MiB POST and
    a fan-out of 4 × 512 KiB get 400 `XMinioAdminBucketQuotaExceeded`,
    nothing stored; a 1 KiB POST stored;
  - default retention (`post-retention/`): plain POST and fan-out versions
    locked like a PUT version, deletes without bypass refused;
  - POST form budget (`post-form-budget/`): 990 fields of 1 MiB, +30.2 MB
    and 400 per request; four in parallel under 2 GB, +129.3 MB, running;
  - OpenID credentials across a restart with the provider down: role and
    claim credentials work, a new login gets 503, all work once the provider
    is back.

## After the tag

- The chart (`helm/minio`, version 5.4.7) and the docker-compose example
  default to this release (this pull request).
- `aursu/operator`: `DefaultMinIOImage` to this release is left to the
  operator's own work.
