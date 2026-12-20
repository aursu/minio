# 24 — Release RELEASE.2026-12-20T17-23-16Z.aursu.19

Date: 2026-12-20.

| | |
|---|---|
| Tag | `RELEASE.2026-12-20T17-23-16Z.aursu.19` (annotated) on `master` `edbdc038b`, the merge of #272 |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-12-20T17-23-16Z.aursu.19`, also tagged `:latest` |
| Digest | `sha256:36e098bfa8b359c87c52c23a292ff3f4e913dccf9c3e76f2239f30e4d7fde5e5`, the same for both tags |
| Package | public: the manifest is served to an anonymous token (HTTP 200). Image size 244 MB |
| `minio --version` | `minio version RELEASE.2026-12-20T17-23-16Z.aursu.19 (commit-id=edbdc038b58b54cf3137ff915600c4182d24465b); go1.27.5 linux/amd64` |
| Workflow | "Release image" run `50656271050`, started by the tag push at 17:23:23 UTC; every job green on the first attempt (build, check, publish; GitHub Release; Release binaries) |
| GitHub Release | created by the run from `fork/releases/aursu.19.md`; published 2026-12-20 17:29:57 UTC; the latest release |
| Binaries | `minio-linux-amd64` (122 904 736 bytes) and `minio-linux-arm64` (114 426 016 bytes), each with `.sha256sum` and `.minisig` |
| Since `aursu.18` | #258–#272; #256 and #257 were aursu.18's chart and report |
| Console | `aursu/console` `941bb7f6c314`, unchanged |
| `mc` | `aursu/mc` `RELEASE.2026-12-15T01-27-25Z.aursu.9` / `fb598dfc`, unchanged |
| Runtime base | `9-ubi-micro` re-pinned to `22b48076…` after the 2026-12-20 rebuild (#269) |

## What is in it

A security release: every P0 and P1 of the aursu.19 plan, server only, and
three defects the independent review found before the tag.

- **#264, note 194 — policy condition values.** A condition saw the value
  as the request spelled it, the handler acted on the value as it parsed
  it. Another spelling of the lock mode, legal hold, version ID, SSE
  algorithm or KMS key passed a `Deny`; retention set by header skipped
  `s3:object-lock-remaining-retention-days`; DeleteObjects never put an
  entry's version into the conditions; OpenID claims replaced server
  values. Each condition value is now the value the handler acts on.
- **#261, note 191 — replica writes and Object Lock.** A write marked as a
  replica, with `s3:ReplicateObject` (in `s3:*` and `readwrite`), replaced,
  unlocked or deleted a version under COMPLIANCE, GOVERNANCE or legal hold.
- **#270, note 197 — a replica copy of a version onto itself is
  metadata-only.** Replication sends a lock or tag change as such a copy;
  the target wrote the data again. SSE-KMS data was stored in plain text
  on the target (upstream code since 2023, aursu.18 too), SDK checksums
  and the multipart layout were lost, and SSE-C changes never arrived. It
  also fixes B1 and B3 of the review (below) and B2 in the IAM refresh.
- **#265, note 195 — revoked STS sessions on every node.** Peers are told
  of every revoked session, and the IAM refresh drops cached sessions no
  longer on disk. `revoke-tokens` for LDAP users checks the permission
  first: no recovered panic and no user enumeration. An access key expiry
  out of range is a 400.
- **#271, note 198 — `revoke-tokens` reads the sessions on disk.** It went
  over the receiving node's cache only; after a restart it answered 204
  and revoked nothing the node had not used since (aursu.18 too).
- **#267, note 196 — an OpenID session keeps the policy it was issued
  with.** Every session of a user took the policy of the user's latest
  login.
- **#260, note 190 — replication source headers.** Any signed writer could
  date a version in the future and hide every later write. The headers
  now need a replication right, and their times are bounded.
- **#258, note 188 — Signature V2 in the header** refuses the parts its
  signature does not cover, as presigned V2 does since aursu.18.
- **#262, note 192 — the OpenID key set** is replaced on each fetch and
  fetched again when older than 5 minutes: a removed key stops working.
- **#259, note 189 — tier listings** no longer return an Azure service
  principal secret (aursu/minio-madmin-go `v3.0.110-aursu.3`).
- #263, note 193: the help of `mc admin config set` for AMQP `mandatory`
  and the OpenID claim keys. #266: README links to aursu.github.io.
  #268, #272: the release text and its corrections. #269: the
  `9-ubi-micro` re-pin.

## Independent review

One Fable 5.2 pass over `aursu.18..9f78e3b17` (review 16, Alexander's
decision D14), one thread with one Sonnet helper for the Signature V2
client matrix. Stopping rule fixed in advance, as for aursu.18.

- **Verdict: do not tag.** Three findings, each verified by Hans on his own
  images:
  - **B1** (regression of #261): lock changes of a multipart version
    stopped replicating after the first; the target kept the old
    retention and hold for good;
  - **B2** (regression of #265): a valid new STS session got 403 while the
    IAM refresh ran (14 of 3.48 million requests);
  - **B3** (false claim in the release text, also in aursu.18): a replica
    copy of a locked version onto itself with the caller's SSE-C key made
    the version unreadable to anyone else.
- **Backlog:** 10 items. Item 1 (High, `revoke-tokens` after a restart) went
  into this release as #271 (D26); items 2–10 go to aursu.20.
- **Release text:** 7 corrections, all applied by #272.
- **The fix:** Fable's own fix for B1 (keep the ETag on the rewrite) was
  not taken (D29): with it SSE-KMS data stayed in plain text on the target
  for good, and the ETag was truncated when the target re-encrypted. #270
  makes the replica self-copy metadata-only instead. Its phase 0 measured
  13 versions across 7 steps on aursu.18, master, Fable's fix and #270:
  only #270 had no difference.
- **No second pass** (D28): Hans's verification plus Fable's PoCs on the
  final image.
- **Cost:** the reviewer 475 000 tokens, the Sonnet helper 161 000: about
  0.64 M against an estimate of 0.6–0.8 M.

## Checklist before the tag (`fork/releases/README.md`)

Run on `edbdc038b` (the merge of #272).

| # | Check | Result |
|---|---|---|
| 1 | `go mod verify`, `go build ./...`, govulncheck v1.10.0 (go1.27.5) | verified, built; **no vulnerabilities** |
| 2 | console production audit, `941bb7f6c314` | **no audit suggestions** |
| 3 | OSV `github.com/minio/minio`; every module of `go.mod` | 28 entries, 15 CVEs, newest 2026-06-25: unchanged; 279 modules, none with a vulnerability |
| 4 | GitHub Go advisories since 2026-12-18 vs `go.sum` | one published, not a dependency of ours (control query: 15 since 2026-12-10) |
| 5 | base digests of `Dockerfile.release` | all three resolve; `9-ubi-micro` `22b48076…` valid until the Sunday 2026-12-27 rebuild |
| 6 | release text | #268 and #272 merged; the tagged merge commit carries no CI-skip marker |
| 7 | `mc` aursu.9 `fb598dfc`, govulncheck | no vulnerabilities |

- **Other forks** since 2026-12-18: relvo-labs/granary and
  chainguard-forks/minio have no new commit. pgsty/silo has two:
  - #436, an access key expiry out of range is a 400: ours since #265;
  - #435, notifications: a read of a bucket's notification configuration
    during startup can drop its cached rules, so events after readiness
    are lost. A reliability defect, triaged for aursu.20.
- **CVE feeds** (NVD, GitHub advisories reviewed and unreviewed, VulDB):
  no new record for MinIO. No advisory is fixed by this release, so the
  security page gets no row.

## CI on the way

- Every PR from #258 to #272 ended green.
- Reruns: #265 (an STS test, AccessDenied right after AssumeRole) and #269
  (`sts-handlers_test.go:371`, Access Denied): both were B2, fixed by #270.
  #271: the known `internal/grid` `testGenericsStreamRoundtripSubroute`
  flake under `-race`, the third time.

## Check of the published release

- `:<tag>` and `:latest` have the same digest; anonymous manifest 200.
- The amd64 and arm64 binaries pass sha256 and minisign, trusted comment
  `minio-linux-<arch> <tag>`. The amd64 binary equals `/usr/bin/minio` in
  the image:
  `fbffc365f7dd20b49135c9be10f0b46efe0fb1c90762b7c523820c10378006bc`.
- The release's fixes against the published image: 16 runs of the phase 0
  scripts and the review's PoCs, each compared with the log of the fix
  image. All match; aursu.18 → aursu.19 replication now also carries the
  ETag of multipart versions unchanged.
- One observation for aursu.20: with one of four nodes paused,
  `revoke-tokens` took 89 s, against 49 s before #271. It now lists the
  sessions on disk, and one drive is on the paused node. The paused node
  dropped the session within one IAM refresh after it resumed.
- Pages (`aursu/aursu.github.io`): run `50663546215` published the update
  information; it names aursu.19 with the sha256 above.
- Self-update through the default feed: an aursu.18 server, four drives,
  was updated by `mc admin update` to aursu.19. It was online after the
  restart, and the binary on disk equals the release's.

## Mistakes

- **#261 introduced B1, and its release text claimed B3 away** (Hans). Our
  tests changed a lock on a replica once, never twice, and never with
  SSE-C. The review found both before the tag.
- **The CI failure of #265 was taken for a flake** (Hans). It was B2. The
  argument was that a removed session gives `InvalidAccessKeyId`; the
  authorization reads the cache only and gives `AccessDenied`.
- **A phase 0 measurement was void** (Hans). The `revoke-tokens` check after
  a restart ran on `tmpfs` drives, which a container restart empties; it
  reported "not reproduced". The review's run on a volume showed the
  defect, fixed by #271.

## After the tag

- The chart (`helm/minio`, version 5.4.15) and the docker-compose example
  default to this release: the PR of this report.
- `aursu/operator` and `aursu/docs`: this release becomes the default
  MinIO image there, with the upgrade notes of the release text: OpenID
  session policies, replication clock skew and rights, policy-condition
  changes.
