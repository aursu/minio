# aursu/minio — fork orientation

Fork of `minio/minio` (upstream archived, maintenance mode). Goal: run
**RELEASE.2025-10-15T17-29-55Z** (the last server release) with the **full web
console** of RELEASE.2025-04-22T22-12-26Z, SSO/OIDC login above all, for use as
a test object store.

State as of 2026-11-29: the fork publishes its own releases,
`RELEASE.<time>.aursu.<N>` images in `ghcr.io/aursu/minio` (workflow
`release-image.yml`, note 18; one report per release in `fork/reports/`).
They carry the fixes for the server advisories that upstream fixed only in
AIStor, further fixes found along the way, and dependencies kept current
within their majors. The plan is `fork/reports/04-plan-final-build.md`.
2026-12-05: from aursu.7 each release also attaches signed Linux binaries
(note 76), and from aursu.8 servers update themselves from the fork's
releases with `mc admin update` (note 78).

## Repos

| Local path | GitHub | Role |
|---|---|---|
| `/Users/aursu/workspace/code/minio` | `aursu/minio` (GitHub fork of `minio/minio`) | server; holds the server's notes, the fork memory and the release reports |
| `/Users/aursu/workspace/code/console` | `aursu/console` | web console, Go module `github.com/minio/console`; full console restored from `v1.7.6`; own `fork/notes` |
| `/Users/aursu/workspace/code/mds` | `aursu/mds` | UI component library, `v1.0.4` pinned, no changes planned |
| `../mc` | `aursu/mc` (GitHub fork of `minio/mc`) | client; its own releases (`RELEASE.<time>.aursu.<N>`), bundled in the server image and linked into the server (`replace`); own `fork/notes` |
| `../msgp` | `aursu/msgp` (GitHub fork of `tinylib/msgp`) | MessagePack generator and runtime with bounded allocations; branch `aursu/v1.6.5`, tags `v1.6.5-aursu.<N>` (`replace`, note 93); `fork/notes` on that branch |
| `../minio-madmin-go` | `aursu/minio-madmin-go` (GitHub fork of `minio/madmin-go`) | madmin-go regenerated with aursu/msgp; branch `aursu/v3.0.110`, tags `v3.0.110-aursu.<N>` (`replace`, note 98); `fork/notes` on that branch |
| `../operator` | `aursu/operator` (GitHub fork of `minio/operator`) | Kubernetes Operator; tags `v7.1.1-aursu.<N>`, images `ghcr.io/aursu/minio/operator` and `operator-sidecar`; own `fork/notes`, install guide `fork/install.md` |

Paths starting with `../` are siblings of this repository's clone.

Upstream `console` and `mds` no longer exist on GitHub; their original history
is in these repos (see [fork/memory/](fork/memory/)).

## Branches and pull requests

- `master` is the only long-lived branch in every repo. Exception
  (2026-12-05): aursu/msgp and aursu/minio-madmin-go take PRs into the
  branch of the upstream version they patch (`aursu/v1.6.5`,
  `aursu/v3.0.110`).
- Every change reaches `master` through a PR from a short-lived branch,
  deleted after merge. No direct pushes to `master`.
- `aursu/minio` is a GitHub fork: PRs must target `aursu/minio:master`, not
  `minio/minio`.
- Cherry-pick original commits with `-x`; merge PRs with a merge commit or
  rebase, never squash.

The notes, memory, reports and rules for the server live **in this repo**,
under [fork/](fork/); each of the other forks above keeps the notes of its
own changes in its own `fork/notes/`. Read
[fork/memory/MEMORY.md](fork/memory/MEMORY.md) at the start of every session.

## Layout of fork material

| Path | Holds |
|---|---|
| [fork/memory/](fork/memory/) | one fact per file, indexed in `MEMORY.md` |
| [fork/reports/](fork/reports/) | numbered reports: what was found, what was done, which option lost |
| [fork/notes/](fork/notes/) | one development note per code change: what, why, why not the obvious alternative |

Upstream's own `docs/` changes only where the fork changes behaviour (for
example `docs/config/README.md` for trusted proxies, `docs/sts/ldap.md` for
the LDAP login limits) or where its test scripts and tools must work in
this fork (twenty `docs/**/*.sh` install `mc` through
`buildscripts/install-mc.sh`; the resiliency setup waits longer, note 11;
`docs/debugging/xl-meta` is formatted for the fork's linter).
Everything else stays as upstream, so it can still be diffed against
upstream; the fork's own documents go under `fork/`.

## Rules

- **Reviewable increments.** One unit of change per step, small enough to read
  in one sitting. A mechanical import (vendored source, generated files) goes in
  a commit of its own, with nothing else in it, and says how to verify it.
- **Measure, don't infer.** Every premise is checked against code, a tag, or a
  build before it is acted on. Facts carry an absolute date.
- **Upstream tags are the reference.** Compare against
  `RELEASE.2025-04-22T22-12-26Z` (full console) and
  `RELEASE.2025-10-15T17-29-55Z` (target), never against memory.
- **No secrets** in the repo: no keys, client secrets, tokens. Test IdP
  credentials are throwaway and generated at test time.
- **Language.** Dialogue may be in Russian; everything written into the repo
  (docs, notes, commits, comments) is in English.
- Builds and tests run in Docker on the build server `media-gw`
  (`DOCKER_CONTEXT=media-gw`, image `golang:1.27.4`), not on the
  workstation, whose own Go is not used for checks. Names and networks
  there are prefixed per working session, so parallel runs do not collide.
