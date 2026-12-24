# 25 — Release RELEASE.2026-12-24T09-32-06Z.aursu.20

Date: 2026-12-24.

| | |
|---|---|
| Tag | `RELEASE.2026-12-24T09-32-06Z.aursu.20` (annotated) on `master` `86d26be82`, the merge of #299 |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-12-24T09-32-06Z.aursu.20`, also tagged `:latest` |
| Digest | `sha256:bc63fc690e550963f4665ed01e9095776e5ded9792a63006f241a6bce1235b52`, the same for both tags |
| Package | public: the manifest is served to an anonymous token (HTTP 200). Image size 245 MB |
| `minio --version` | `minio version RELEASE.2026-12-24T09-32-06Z.aursu.20 (commit-id=86d26be8212d3ac5891519e6db90befe1795153f); go1.27.5 linux/amd64` |
| Workflow | "Release image" run `51556323990`, started by the tag push at 09:32:11 UTC; every job green on the first attempt (build, check, publish; GitHub Release; Release binaries) |
| GitHub Release | created by the run from `fork/releases/aursu.20.md`; published 2026-12-24 09:37:40 UTC; the latest release |
| Binaries | `minio-linux-amd64` (123 007 136 bytes) and `minio-linux-arm64` (114 491 552 bytes), each with `.sha256sum` and `.minisig` |
| Since `aursu.19` | #275–#299; #273 and #274 were aursu.19's chart, report and text |
| Console | `aursu/console` `8e3e663ab` (was `941bb7f6c314`) |
| `mc` | `aursu/mc` `RELEASE.2026-12-23T23-53-53Z.aursu.11` / `08525c0d` (was aursu.9) |
| Policy library | `aursu/minio-pkg` `v3.1.3-aursu.4` (was `aursu.2`) |
| Runtime base | `9-ubi-micro` pin `22b48076…`, unchanged |

## What is in it

A security release: the P0 and P1 findings of review 17b, the Fable
backlog of aursu.18 (F), the review 16 backlog, public fixes of the
community forks, and the defects review 19 found before the tag. The
release text lists every item; in short:

- **Memory and replay.** #276 (note 204): a streaming upload that reset
  in its trailer no longer drives a node to 100% CPU and unbounded memory.
  #277 (note 205): every handler that parses a body reads it whole before
  it acts, so a captured request replayed with another body is refused;
  #298 (note 239) closed the two policy handlers left over HTTP/2.
  #298 (note 238): an anonymous DeleteObjects no longer makes a node hold
  204.8 MB per connection.
- **Object Lock.** #278 (note 206): batch expire keeps locked versions.
  #284 (note 219): a replica copy of a version onto itself keeps its
  metadata and time.
- **Identity.** #279 (notes 207–209): the certificate sign-in maps the
  leaf only; anonymous `response-*` overrides refused; removing group
  members needs its own action. #275 (notes 199–203): SFTP issues
  LDAP credentials after the handshake; a restricted credential manages no
  keys; POST forms with lock fields refused; Signature V2 can be switched
  off. #280 (note 210): FTP and SFTP sessions keep the identity their login
  proved. #281 (notes 212, 213): a PUT checks its signature before its
  permission; the audit records verified claims. #294 (note 232): the
  Keycloak purge asks about the token's subject; `aws:groups` and
  `sts:DurationSeconds` as AWS sets them.
- **Object paths and routes.** #283 (notes 215–218): `__XLDIR__` keys
  refused; fan-out fields must be named by the policy; DeleteObjects
  ignores client replication state. #295 (note 234): a bucket
  sub-resource request never creates or deletes the bucket (on aursu.19
  the route test's requests deleted 50 buckets and created 12).
- **Data and reliability.** #288 (note 227): events are not lost at
  startup. #292 (note 231): nested keys named like a UUID survive an exact
  delete. #291 (note 230) and #298 (note 240): key rotation filters select
  what they name, and the KMS context is used without a race. #290 (note
  228), #289 (note 229), #285 (note 224), #284 (notes 220–223): metrics,
  decommission, group members, redaction, `revoke-tokens`, listing
  markers, the DNS webhook token, JWKS timeout.
- **Dependencies.** #286 (note 225): minio-pkg aursu.4 (`admin:ForceUnlock`
  and `admin:InspectData` can be named in a policy), the console's master
  (documentation links, the AGPLv3 License screen, SSO state bound to the
  browser, OpenID session renewal, logout revoking the session). #287
  (note 226): KES from its signed release. #296 (notes 235, 236): mc
  aursu.11 and the SSO smoke test after console C5.
- **Withdrawn before the tag.** #281's refusal of signed header values with
  a tab or non-ASCII white space (note 211) was withdrawn by #298 (note
  237): minio-go signs such values folded, so it refused the server's own
  replication and `mc`. aursu.20 behaves as aursu.19 there.

## Independent review

- **Before the plan:** review 17 (Fable over aursu.16–19) and the broad
  independent pass 17b supplied S28–S32 (#276, #277, #278, #291, #292).
- **Before the tag:** review 19, one extended Fable 5.2 pass over every
  changed file since aursu.19, tests excluded, on `1ec29bf72` (the merge
  of #297). **Verdict: do not tag.** Each blocking finding was verified by
  Hans by code and by Fable's PoC:
  - **B1** (regression of #281): a target running the candidate refused
    the replication of objects with a tab or U+3000 in signed metadata;
  - **B2** (in #277's lines, also aursu.19): four anonymous DeleteObjects
    connections killed a 1 GiB server;
  - **B3** (false claim of note 205 and the text, also aursu.19): over
    HTTP/2 `PutBucketPolicy` and `add-canned-policy` stored a body the
    signature did not cover;
  - **B4** (false claim in the text): `admin:*` could already force-unlock
    and inspect;
  - **N1** (High, from #291): a data race in key rotation.
- **The fix (D61):** #298 for B1, B2, B3 and N1, each with a test that fails
  on `1ec29bf72`, mutations and a live re-run of Fable's PoC; #299 for the
  text. Fable's replication-only exemption for B1 was not taken: it left
  `mc cp --attr` and batch jobs refused.
- **Backlog:** N2–N6 (Medium: FTP/SFTP timing, three console session
  findings, the shared STS listing without a context) go to aursu.21.
- **No second pass;** the planned Gemini pass was cancelled by Alexander.
- **Cost:** the reviewer about 0.46 M tokens, its helpers about 0.51 M.

## Checklist before the tag (`fork/releases/README.md`)

Run on `86d26be82` (the merge of #299).

| # | Check | Result |
|---|---|---|
| 1 | `go mod verify`, `go build ./...`, govulncheck v1.10.0 (go1.27.5) | verified, built; **no vulnerabilities** |
| 2 | console production audit, `8e3e663ab` | **no audit suggestions** |
| 3 | OSV `github.com/minio/minio`; every module of `go.mod` | 28 entries, 15 CVEs, newest 2026-06-25: unchanged; 279 modules, none with a vulnerability |
| 4 | GitHub Go advisories since 2026-12-20 vs `go.sum` | 7 published, none a dependency of ours |
| 5 | base digests of `Dockerfile.release` | all three resolve; `9-ubi-micro` `22b48076…` valid until the Sunday 2026-12-27 rebuild |
| 6 | release text | #297 and #299 merged; the tagged merge commit carries no CI-skip marker |
| 7 | `mc` aursu.11, govulncheck | no vulnerabilities; released and checked before the server |

- **Other forks** since 2026-12-20: pgsty/silo #440 (bucket sub-resources
  falling through to DeleteBucket and CreateBucket): here and wider, fixed
  by #295. relvo-labs/granary and chainguard-forks/minio: no new commit.
- **CVE feeds:** CVE-2026-156782 (GHSA-pw87-fjp6-4j8m, published
  2026-12-21) is the POST fan-out authorization issue fixed by #246 in
  aursu.18; it gets its row on the security page. No other new record.

## CI on the way

- Every PR from #275 to #299 ended green.
- #281: `TestPostPolicyFanOutSignedList` failed when a second boundary fell
  between the policy and the form; the test was fixed in #282 (note 214).
- `make test-decom` failed on #282 and #292 where a stopped server still
  answered `mc ready`; the scripts now wait for it (#293, note 233).
- #290: the first attempt of the healing functional tests failed; the
  rerun passed.
- #295: the spelling check read a plural of DELETE in note 234 as a typo; reworded.
- #296: the image workflow's SSO smoke test failed against console C5 (no
  state cookie, an undecoded `%3D`); fixed in the same PR (note 236).
  #286, which brought C5, never ran this workflow (path filter): without
  #296 the tag's release workflow would have failed.
- #298: "Advanced Tests" failed in `sio-error.sh`: two of eight servers
  started at once picked the same random console port and one exited
  (`FATAL Unable to initialize console server: Specified port is already
  in use`). Upstream script, unrelated to the change; the rerun passed.

## Check of the published release

- `:<tag>` and `:latest` have the same digest; anonymous manifest 200; the
  bundled `mc` is aursu.11.
- The amd64 and arm64 binaries pass sha256 and minisign, trusted comment
  `minio-linux-<arch> <tag>`. The amd64 binary equals `/usr/bin/minio` in
  the image:
  `0ebb0fb5c10504836378bebb59d3caff945e9c08dbb0df36349cda7fe3ee5184`.
- The release's fixes against the published image: 20 runs of the phase 0
  scripts, review 17's PoCs and the S34 checks, each compared with the log
  of its fix image. All match; the rows of the withdrawn white-space
  refusal answer as on aursu.19. Review 17's key rotation PoC shows the
  encryption type only and cannot show a rotation; the KMS-context run
  rotates 200 of 200 objects with the context.
- Pages (`aursu/aursu.github.io`): run `51563665721` published the update
  information; it names aursu.20 with the sha256 above.
- Self-update through the default feed: an aursu.19 server, four drives,
  was updated by `mc admin update` to aursu.20. It was online after the
  restart, and the binary on disk equals the release's.

## Mistakes

- **#281 refused honest minio-go requests** (Hans, note 211). It weighed
  AWS SDKs and the server's canonical form, not the client that signs
  with the same form: minio-go, which the server's own replication uses.
  Review 19 found it before the tag.
- **Note 205 and the release text claimed every body was checked**
  (Hans). The bucket policy reads `Content-Length` bytes, which is the end
  only over HTTP/1.1. Review 19 found it (B3).
- **#291 introduced a data race** (Hans). Making `Validate` keep the
  context made a per-object call write shared state; the tests ran one
  worker.
- **The text said only root could force-unlock or inspect** (Hans): `admin:*`
  could. Review 19, B4.
- **Wrong counts** in drafts: "24 of 24" sub-resource DELETE requests
  (23 kinds plus one unknown parameter), "0 gaps" in the usage-metrics
  measurement; both corrected before merge. Note 228 counts its table rows
  inconsistently; a small PR after the release.

## After the tag

- The chart (`helm/minio`, version 5.4.16) and the docker-compose example
  default to this release: the PR of this report.
- The security page gets the row for CVE-2026-156782
  (aursu/aursu.github.io #32).
- `aursu/operator` and `aursu/docs`: this release becomes the default
  MinIO image there, with the upgrade notes of the release text: request
  bodies over a limit, anonymous `response-*`, `__XLDIR__` keys,
  restricted credentials' access keys, 503 at startup with notification
  targets.
