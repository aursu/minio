# 26 — Release RELEASE.2026-12-27T10-15-53Z.aursu.21

Date: 2026-12-27.

| | |
|---|---|
| Tag | `RELEASE.2026-12-27T10-15-53Z.aursu.21` (annotated) on `master` `421c32ce5`, the merge of #321 |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-12-27T10-15-53Z.aursu.21`, also tagged `:latest` |
| Digest | `sha256:284c68c9b7e4dc66165b3a805c2986e1b2744913be2f2965079bef51ccd7106d`, the same for both tags |
| Package | public: the manifest is served to an anonymous token (HTTP 200). Image size 245 MB |
| `minio --version` | `minio version RELEASE.2026-12-27T10-15-53Z.aursu.21 (commit-id=421c32ce52b4a8c42ea98bbc6f0587e6b2ce702e); go1.27.5 linux/amd64` |
| Workflow | "Release image" run `52093542083`, started by the tag push at 10:15:58 UTC, finished 10:29:27 UTC; every job green on the first attempt (build, check, publish; GitHub Release; Release binaries) |
| GitHub Release | created by the run from `fork/releases/aursu.21.md`; published 2026-12-27 10:24:16 UTC; the latest release |
| Binaries | `minio-linux-amd64` (123 044 000 bytes) and `minio-linux-arm64` (114 491 552 bytes), each with `.sha256sum` and `.minisig` |
| Since `aursu.20` | #301–#321; #300 was aursu.20's chart and report |
| Console | `aursu/console` `e69a7e637f2c` (was `8e3e663ab9d0`) |
| `mc` | `aursu/mc` `RELEASE.2026-12-23T23-53-53Z.aursu.11` / `08525c0d`, unchanged |
| Policy library | `aursu/minio-pkg` `v3.1.3-aursu.4`, unchanged |
| Runtime base | `9-ubi-micro` pin `087c70b7…` (was `22b48076…`; Rocky's rebuild of 2026-12-27, #321, note 105) |

## What is in it

A data and availability release: the phase 0 measurements of aursu.21
confirmed defects on paths ordinary deployments take, plus review 19's
backlog (N2–N6), two community-fork findings and the fixes review 20
asked for. The release text lists every item; in short:

- **Data that never arrived.** #303 (notes 247, 248): FTP and SFTP
  uploads, and any multipart upload with a `FULL_OBJECT` CRC32 or CRC32C
  checksum, replicate; so do multipart objects written with a checksum
  before 2023-04. #304 (notes 249, 250): one full drive no longer refuses
  writes to its set; buckets made before a pool expansion stay visible on
  a node whose new pool is larger than its older ones. #305 (notes 251,
  252): adding a tier no longer holds the tier lock during its probe, and
  a tier that is the deployment itself is refused.
- **Deletes and backlogs.** #302 (notes 244–246): a force delete without
  write quorum answers 503; reading the replication backlog keeps the
  retries; a copy into a compressed key stores the checksum of the plain
  bytes. #314 (note 262): a bucket delete counts its write quorum within
  each pool.
- **Security.** #301 (notes 241–243): FTP and SFTP no longer tell a
  locked-out key's right secret by the answer time; DeleteObjects without
  any right is refused before the body is read (D63); a stuck session
  listing no longer holds every later revocation. #310 (note 259) pins the
  console with its notes 38–41: a refresh cookie renews its own session
  only, a WebSocket request does not renew, a session is renewable only
  when it can be, an invalid SSO state answers 400. #317 (note 264):
  anonymous requests naming buckets that do not exist no longer grow
  memory.
- **Startup and providers.** #312 (note 260, pgsty/silo #441): a JWKS key
  of an unsupported type is left out instead of turning OpenID off. #313
  (note 261, pgsty/silo #434): one failed metadata read at startup no
  longer silences a bucket's events and replication targets.
- **Settings.** #307 (notes 255–257) and #316 (note 265): whole-key
  parsing in `mc admin config set`, `api odirect=off` works and is read as
  a boolean, start warnings for settings without effect. #306 (note 254):
  NATS `ping_interval` reaches the client. #308 (note 258): an FTP session
  with LDAP keeps its STS credentials.
- **Withdrawn before the tag.** #305's use of a MinIO tier's stored
  `--region` (note 253) was reverted by #315 (note 263): a tier added on
  aursu.20 with a region other than the target's stopped working on the
  upgrade. aursu.21 behaves as aursu.20 there.

## Independent review

- **Before the tag:** review 20, one Fable 5.2 pass over every changed
  file since aursu.20, tests excluded, on `981b63cff` (D62 (a)).
  **Verdict: do not tag.** Each blocking finding was verified by Hans on
  his own build of `981b63cff` or against the code:
  - **B-1** (in #304): a bucket deleted while half of one pool's drives on
    a node could not write answered 204, stayed found and came back;
  - **D-1** (#305, note 253): a MinIO tier stored with a region other than
    the target's stopped working after the upgrade;
  - **T-1…T-4**: errors in the release text.
- **Also taken into aursu.21 (D66):** H-1 (anonymous requests naming
  buckets that do not exist grew memory until a node was killed, also in
  aursu.20), M-1 (full drives did not raise parity, new in #304), M-2
  (`odirect=true` turned O_DIRECT off, new in #307).
- **The fix (D66):** #314 (B-1), #315 (D-1), #317 (H-1), #319 (M-1),
  #316 (M-2), each with a test that fails on `981b63cff` and a live run;
  #320 for the text. D-1 reverts note 253 rather than keep the region for
  new tiers only (a configuration format change) or retry without it
  (hides the target's answer).
- **Backlog for aursu.22:** H-2 (a metadata-only self-copy with a new
  `Content-Type` under compression), H-3 (a copy of a `FULL_OBJECT`
  multipart object never replicates), M-3 (objects of
  `RELEASE.2023-04-20T17-56-55Z`; the text of aursu.21 says they still do
  not replicate). Signature V2 off by default (D64).
- **Cost:** 568 254 tokens, 157 tool calls, 71 minutes, no helpers.

## Checklist before the tag (`fork/releases/README.md`)

First pass on `7c26d6356` (the merge of #310), 2026-12-25; final pass on
`421c32ce5` (the merge of #321), 2026-12-27.

| # | Check | Result |
|---|---|---|
| 1 | `go mod verify`, `go build ./...`, govulncheck v1.10.0 (go1.27.5) | verified, built; **no vulnerabilities**, on both commits |
| 2 | console production audit, `e69a7e637` | **no audit suggestions** |
| 3 | OSV `github.com/minio/minio`; every module of `go.mod` | 28 entries, 15 CVEs, newest 2026-06-25: unchanged; 279 modules, none with a vulnerability |
| 4 | GitHub Go advisories since 2026-12-24 vs `go.sum` | none |
| 5 | base digests of `Dockerfile.release` | all three resolve at 10:06 UTC; `9-ubi-micro` re-pinned to `087c70b7…` by #321 after the 2026-12-27 rebuild removed `22b48076…` |
| 6 | release text | #311 and #320 merged; the tagged merge commit carries no CI-skip marker |
| 7 | `mc` aursu.11, govulncheck | no vulnerabilities; unchanged since aursu.20 |

- **Other forks** since 2026-12-24: pgsty/silo #441 (JWKS key types) and
  #434 (notification rules after a failed startup read): here, fixed by
  #312 and #313. silo's later commits change only its READMEs.
  relvo-labs/granary and chainguard-forks/minio: no new commit.
- **CVE feeds:** MinIO's advisories MSA-2026-002…012 (CVE-2026-55801,
  55802, 55813, 55815–55821) were published 2026-12-27 06:18 UTC. Nine
  are fixed here since aursu.2–aursu.18 (notes 26–34, 132–135, 145, 184,
  186); CVE-2026-55818 concerns S3 Tables, which this tree does not have.
  Read from the code and the notes, not re-measured. No code change
  followed; the security page gets their rows.

## CI on the way

- Every PR from #301 to #321 ended green.
- #302: a real `-race` failure in the compressed-copy change (note 246);
  fixed in a fourth commit of the same PR.
- #314: two test races; explained, and fixed by #318 (note 266), after
  which #314's re-runs passed: Go 3041 passed, 0 failed, 14 skipped; LDAP
  74/0/16 three times; OpenID 119/0/16 twice.
- #315–#319: 22 of 22 checks; Go 3039–3041 passed, 0 failed, 14
  skipped; LDAP 74/0/16 three times; OpenID 119/0/16 twice.
- #321 (the base re-pin): 23 checks passed, 2 skipped by their path
  filters.

## Check of the published release

- `:<tag>` and `:latest` have the same digest; anonymous manifest 200; the
  bundled `mc` is aursu.11.
- The amd64 and arm64 binaries pass sha256 and minisign, trusted comment
  `minio-linux-<arch> <tag>`. The amd64 binary equals `/usr/bin/minio` in
  the image:
  `1fbd70bebfa5e0b11eb351a967e3adfa0a25fbfe2c95ae7553653dfa0c1d7ba9`.
- The release's fixes against the published binary and image: 28 runs of
  the live checks of #301–#319 and review 20's PoCs, each compared with
  the log of its branch. All match. Three lines differ, each explained:
  - B-1: one of eight objects was placed on the other pool, so three
    objects instead of two survived the refused delete; the answer (503),
    the bucket and its drives are as on the branch.
  - The compressed copy: the destination's `xl.meta` is 473 bytes instead
    of 469. A release build stores its release time in each version
    (`WrittenByVersion`, here `0x6b30e559`, 2026-12-27 10:15:53 UTC); a
    development build stores 0. The parts, checksums and sizes are equal.
  - The tier region check: the target sees one more `GetBucketLocation`,
    signed for `us-east-1`, as on aursu.20. The branch log of #305 was
    taken with note 253, which #315 reverted.
- Pages (`aursu/aursu.github.io`): run `52095279039` published the update
  information; it names aursu.21 with the sha256 above.
- Self-update through the default feed: an aursu.20 server, four drives,
  was updated by `mc admin update` to aursu.21. It was online after the
  restart, and the binary on disk equals the release's.

## Mistakes

- **#304 let a deleted bucket come back** (Hans, B-1). Note 250 counted
  a bucket's read quorum per pool and left the delete's quorum over all
  the node's drives, so a delete that answered 204 could leave the bucket
  at one pool's read quorum. Review 20 found it.
- **Note 253 broke stored tiers** (Hans, D-1). It signed with a tier's
  stored region, which aursu.20 had accepted with any value and never
  used. Review 20 found it; #315 reverted it.
- **#304 left a full drive out of a write without raising the object's
  parity** (Hans, M-1), as an offline drive does: with as many full drives
  as the parity, an object had no redundancy. **#307 counted `odirect` as
  on only when it equals `on`** (Hans, M-2), so `true`, `1` or `enabled`
  turned O_DIRECT off. Review 20 found both.
- **The release text** had four errors (T-1…T-4), corrected by #320
  before the tag.

## After the tag

- The chart (`helm/minio`, version 5.4.17) and the docker-compose example
  default to this release: the PR of this report.
- The security page gets rows for CVE-2026-55801, 55802, 55813,
  55815–55817 and 55819–55821 (aursu/aursu.github.io #47).
- `aursu/operator` and `aursu/docs`: this release becomes the default
  MinIO image there, with the upgrade notes of the release text:
  `api odirect=off` now takes effect, force and bucket deletes without
  quorum answer 503, DeleteObjects without any right answers 403, a tier
  that is the deployment is refused, console sessions from before the
  upgrade are not renewed, and Signature V2 goes off by default in
  aursu.22.
