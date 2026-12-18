# 23 — Release RELEASE.2026-12-18T14-49-06Z.aursu.18

Date: 2026-12-18.

| | |
|---|---|
| Tag | `RELEASE.2026-12-18T14-49-06Z.aursu.18` (annotated) on `master` `5d58d9455`, the merge of #255 |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-12-18T14-49-06Z.aursu.18`, also tagged `:latest` |
| Digest | `sha256:305c5b5f8905aad097b13cf3abe8246d1dba37a2770707ee18aae63045d76355`, the same for both tags |
| Package | public: the manifest is served to an anonymous token (HTTP 200). Image size 244 MB |
| `minio --version` | `minio version RELEASE.2026-12-18T14-49-06Z.aursu.18 (commit-id=5d58d945597c87e9cb9b1448671826aacd8fd187); go1.27.5 linux/amd64` |
| Workflow | "Release image" run `50319428425`, started by the tag push at 14:49:12 UTC; every job green on the first attempt (build, check, publish; GitHub Release; Release binaries) |
| GitHub Release | created by the run from `fork/releases/aursu.18.md`; published 2026-12-18 14:57:29 UTC; the latest release |
| Binaries | `minio-linux-amd64` (122 876 064 bytes) and `minio-linux-arm64` (114 426 016 bytes), each with `.sha256sum` and `.minisig` |
| Since `aursu.17` | #244–#255 (#247 closed unmerged); #256 after the tag |
| Console | `aursu/console` `941bb7f6c314` (console #44), was `3538596a5f4d` |
| `mc` | `aursu/mc` `RELEASE.2026-12-15T01-27-25Z.aursu.9` / `fb598dfc`, unchanged |

## What is in it

A security release: three public CVEs, one P0 found by an outside review,
and the class of defects behind them. Two of the four security PRs (#246,
#248, #250, #251) came from an outside contributor, OxCom: #248 and #251.

- **#248 (OxCom), notes 177–181.**
  - Presigned Signature V2: the signature was checked with the last
    `AWSAccessKeyId`, the identity taken from the first. Any user acted as
    root with only the name of root's key; measured on aursu.17 (a user with
    no policy read a private object and listed every bucket). Unsigned V2
    query parts and `x-minio-*` headers are refused too.
  - Unsigned client `x-minio-*` headers on V4 and repeated `x-amz-*` /
    `x-minio-*` headers are refused.
  - POST policy uploads take no option from the query or the headers.
  - Object Lock: keys ending in `/` keep their locked version; a write that
    names a version honours GOVERNANCE; an archive entry honours every lock.
- **#246, note 184 — CVE-2026-55801.** Every POST fan-out entry needs
  `s3:PutObject` on its own key and tags and must meet the signed policy's
  conditions. Exploit `fork/test/exploits/fanout-put-deny/`.
- **#251 (OxCom), notes 185–186.**
  - CVE-2026-113466: the Console's session and SSO state keys derive from the
    root credentials (Argon2id + HKDF).
  - CVE-2026-150417: a self-update binary must be signed for its asset and
    tag, newer than the running release, from the default feed or a listed
    HTTPS mirror; operations are bound by an ID; nothing commits unless every
    node verified.
  - #247, the earlier fix of CVE-2026-113466 here, was closed for #251: its
    HMAC derivation gave anonymous visitors a cheap offline test of the root
    password through the SSO `state`.
- **#250, note 182.** Internode RPC accepts only a node token. An STS session
  token whose `sub` was the root access key, and a Prometheus bearer that
  `mc admin prometheus generate` writes for a root alias, passed before.
- **#249, note 183:** `github.com/gobwas/ws` 1.6.0 (GO-2026-7150, in
  `wsflate`, not imported).
- **#252, note 187:** the console pinned to console #44, `semver` 7.8.6 in
  the web app's build tooling (GHSA-rfgr-cjwv-66j6); the served UI does not
  change.
- #253: #251's notes renumbered (182, 183 → 185, 186). #244 (note 176), merged
  after the aursu.17 tag: the CI's KES built from `aursu/minio-kes` at a
  pinned commit. #245: aursu.17's chart and report 22. #254, #255: the
  release text and its correction.

## Independent review

One Fable 5.2 pass over `aursu.17..37685434e` (Alexander, 2026-12-18). Its
input was the code, notes 177–187, the CVE descriptions and the exploit E1,
not the authors' conclusions. Its stopping rule was fixed in advance: only a
regression confirmed by a run, a High issue in the changed lines, or a false
claim in the release text blocks the tag; everything else goes to the next
release's backlog; no second round.

- **Verdict:** no regression, no High in the changed lines; **one false
  claim** in the release text. It said a self-update "commits on all nodes
  or on none"; only the verification is all-or-none (`cmd/update-fanout.go`,
  note 186 "Limits"). Fixed by #255 before the tag. #255 also added a trigger
  the review pointed out (the Prometheus bearer for a root alias, verified in
  aursu/mc `getPrometheusToken`) and made the repeated-header wording precise.
- **Runs:**
  - the full `./cmd` suite;
  - a client matrix of aursu.17 against the candidate (boto3 1.35.99 and
    1.45.3, Signature V2 and V4, presigned, multipart, checksums, versioning,
    Object Lock): only the intended refusals differ;
  - bucket replication in all four version pairs;
  - a two-node rolling upgrade 17 → candidate (34 of 34 checks);
  - E1 on all four axes;
  - V2 root impersonation before and after;
  - folder markers;
  - Console sessions across nodes and restarts.
- **The class question:** where is the signature or the policy checked over
  one reading of the request while the handler acts on another? Signature
  V2, POST, STS and internode RPC were found consistent; Signature V4 had no
  High.
- **Backlog:** 19 items, the highest Medium (the Console SSO `state` is not
  bound to a browser; the node token is a static bearer; REPLICA-marked
  writes skip the lock check on a named version, by design). They go to
  aursu.19.
- **Cost:** the reviewer itself 290 000 tokens, plus two read-only Opus
  sub-agents of about 380 000 (the reviewer's count): about 0.67 M against
  an estimate of 200 000–300 000. The sub-agents and the breadth of the runs
  made the difference.

## Checklist before the tag (`fork/releases/README.md`)

Run on `37685434e` (the merge of #254); #255 changes only the release text
and note 182.

| # | Check | Result |
|---|---|---|
| 1 | `go mod verify`, `go build ./...`, govulncheck v1.10.0 (go1.27.5) | verified, built; **no vulnerabilities** (GO-2026-7150 gone with #249) |
| 2 | console production audit, `941bb7f6c314` | **no audit suggestions** (GHSA-rfgr-cjwv-66j6 gone with #252) |
| 3 | OSV `github.com/minio/minio` | 28 entries, 15 CVEs, newest 2026-06-25: unchanged; none of the five CVEs of aursu.17 and aursu.18 listed yet |
| 4 | GitHub Go advisories since 2026-12-17 vs `go.sum` | none published (control query: 14 since 2026-12-10) |
| 5 | base digests of `Dockerfile.release` | all three resolve, again at 14:48 UTC right before the tag; `9-ubi-micro` `5a63da5c…` valid until the Sunday 2026-12-20 rebuild |
| 6 | release text | #254 and #255 merged; the tagged merge commit carries no CI-skip marker |
| 7 | `mc` aursu.9 `fb598dfc`, govulncheck | no vulnerabilities |

Two steps added from this release on, after the aursu.17 CVE had sat in our
list unwatched:

- **Other forks.** relvo-labs/granary, pgsty/silo and chainguard-forks/minio
  hold no commit newer than the last look (2026-12-17); their heads were
  `56a205952`, `8a313b667` and `5202b624a`. Chainguard's newest dependency
  bumps (`golang.org/x/net` v0.64.0, `github.com/pkg/sftp` v1.13.13) are
  already ours.
- **CVE feeds** (NVD, GitHub advisories, VulDB, OSV) for MinIO since
  2026-11-15. The one record for MinIO itself is CVE-2026-150417, fixed
  here. It had been missed by the fork watch and came in with #251.

## CI on the way

- Every PR from #246 to #255 ended at 22 of 22 green.
- Reruns of known flakes, all of them unrelated to their PR:
  - #246: "site replication with OIDC", "remote target is offline";
  - #249: "Test Decom", `bucket2` missing entries;
  - #252: "Test Decom", "original user count differs from expanded setup".
    This is a variant of the known third mode: `mc ready` answered before
    the server finished restarting, and the next `mc admin user list` was
    refused.
- #251: the lint job was red until the author pushed its fixes
  (`8682c143a`).
- The full `go test ./cmd/` of each security PR (#246, #248, #250, #251)
  passed on a separate build host, in a container with `/.dockerenv`
  removed; #249 ran the grid tests.

## Check of the published release

- `:<tag>` and `:latest` have the same digest; anonymous manifest 200.
- The amd64 and arm64 binaries pass sha256 and minisign. Their trusted
  comment is `minio-linux-<arch> <tag>`, the form the new update check
  requires. The amd64 binary equals `/usr/bin/minio` in the image:
  `68e6345d60e0672f8e31f6012da3f001ef42adca9644dda867f113b740271766`.
- Exploits against the published image:
  - E1 (fan-out, CVE-2026-55801): all four axes 403, nothing written;
    allowed plain and fan-out uploads still written;
  - aursu.17's exploit (`presigned-copy-source`, boto3 1.35.99): the four
    attacks answer 400 and write nothing; presigned V2 403; every boto3 and
    bundled-`mc` control passes;
  - V2 root impersonation: 400 `AuthorizationQueryParametersError` (200 on
    aursu.17); a legitimate presigned V2 URL of a readonly user answers 200.
- Self-update downgrade (CVE-2026-150417):
  - an HTTP mirror announcing a fake 2099 tag that serves aursu.16 is
    refused ("update URL must be an https URL…"); aursu.17 installed it;
  - a listed HTTPS mirror announcing aursu.16 as 2099 is refused: "signature
    does not name this release asset";
  - aursu.17 under its own tag: "server is running the latest version".
- Pages (`aursu/aursu.github.io`): the push-triggered run at 15:11 UTC,
  after the binaries were attached, published the update information; it
  names aursu.18 with the sha256 above. No further run was needed.
- Self-update through the default feed: an aursu.17 server, four drives, was
  updated by `mc admin update` to aursu.18. It was online after the restart,
  and the binary on disk equals the release's. A single-node coordinator:
  mixed clusters update by replacing binaries or images, as the release text
  says.

## Mistakes

- **The release text claimed an atomic self-update commit** (Hans). The
  independent review found it; it was corrected before the tag (#255).
- **The tag message lacks the commit hash.** It reads "aursu.17 plus master
  up to  (#244–#255)": the hash was not passed to the formatting command.
  The tag names the right commit (`5d58d9455`), and the Release text comes
  from `fork/releases/aursu.18.md`. The tag was not recreated, because that
  would have re-run the publication.

## After the tag

- The chart (`helm/minio`, version 5.4.14) and the docker-compose example
  default to this release: #256, merged at 15:33 UTC before its CI
  finished (6 of 22 green, 16 running when this report was written).
- `aursu/operator`: this release becomes the default MinIO image in the
  Operator's own release work. The behaviour changes go into its upgrade
  notes:
  - Console users sign in again after every node restarted;
  - fan-out forms need `s3:PutObject`;
  - unsigned client `x-minio-*` headers on V4 and most repeated headers are
    refused;
  - presigned V2 URLs with unsigned parameters are refused;
  - a self-update mirror must be listed in `MINIO_UPDATE_MIRROR_URLS`;
  - no `mc admin update` from an aursu.17 coordinator.
