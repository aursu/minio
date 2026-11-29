# 56 — GitHub Release objects for the release tags

Date: 2026-11-29.

## What

- **`.github/workflows/github-release.yml`** creates the GitHub Release of
  a published release tag:
  - title: the first line of the annotated tag's message;
  - text: the rest of the message, then the image, its digest (read from
    `ghcr.io/aursu/minio:<tag>` with `docker buildx imagetools inspect`),
    a `docker pull` line and a pointer to `fork/reports/`;
  - `--latest` as requested.

  It runs in two ways:
  - **called** by `release-image.yml`, as a job after the image job, for a
    tag push only, with `latest: true`;
  - **by hand** (`workflow_dispatch`, inputs `tag` and `latest`, default
    false) for a tag that has no Release yet.
- **`release-image.yml`** gets the job `github-release` (`needs: image`,
  `if: github.ref_type == 'tag'`).

## Why

The Releases page of aursu/minio was empty through `aursu.5`
(2026-11-29): `release-image.yml` builds, checks and pushes the image, but
creates no Release object. Note 18 left it for later. The tags are only
under Tags, and the README (#86) sends readers to the Releases page to
pick a tag.

## How

- **The Release is made only from a published image.** The job runs after
  the image job succeeded, and it refuses a tag that has no image in ghcr,
  so a Release never names an image that is not there.
- **The text is the tag message**, the one place a release is written
  down at tagging time. The tag must be annotated; a lightweight tag is
  refused.
- **The release report is not linked by name.** It is written after the
  image is out, in a later pull request; the Release points to
  `fork/reports/`.
- **Idempotent.** An existing Release is left as it is, so a re-run of a
  release workflow does not fail or overwrite text edited by hand.
- **Permissions.** Only this job has `contents: write`; the image job keeps
  `contents: read` and `packages: write`. The workflow uses `GITHUB_TOKEN`.

## Alternatives rejected

- **Create the Releases from the workstation with `gh`.** The project's
  token cannot (HTTP 403, it has no Contents write), and widening it for
  this is not needed: the workflow's own token can.
- **A step inside the image job.** That job would then need
  `contents: write` for all its steps, including the build of untrusted
  pull-request code. A separate job, and a reusable workflow so that the
  same code fills in old tags by hand.
- **Release text written in the workflow, not the tag.** It would repeat
  what the tag message already says and drift from it.

## Tests

- `actionlint` 1.7.12 (with its shellcheck pass) on both workflows: no
  findings.
- The tag check is the one from note 18.
- After merge: run `github-release.yml` by hand for `aursu.1`–`aursu.5`
  (`latest` true only for `aursu.5`); the Releases page then lists all
  five. The next tag exercises the called path.

## Follow-up 2026-11-29: release texts written for outside readers

The first Releases (created from the tag messages) carried the internal
plan's vocabulary in their titles: "phase 4 items 3-6", "phase 4 item 7",
"plan 04 step 2.4". The Releases page is public; that vocabulary means
nothing outside the project.

- **`fork/releases/aursu.<N>.md`** holds the public text: a summary line
  (the title becomes `<tag> — <summary>`), then the text. The workflow
  prefers it to the tag message (README in that directory).
- **The file is named by the release number, not the tag**, because the
  tag's time is chosen only when tagging.
- **`update` input**: rewrites the title and text of an existing Release
  (`gh release edit`), for a text corrected after the fact. Without it an
  existing Release is still left as it is.
- **The checkout uses the triggering ref**: the tag's commit when called
  for a tag push, the default branch when run by hand, so the backfilled
  texts are read from `master`.
- The tag messages of `aursu.1`–`aursu.5` stay as they are: rewriting a
  pushed tag would rerun the image workflow under the same name.

Tests: the text step run in bash against `aursu.5` (file) and a tag
number without a file (tag message); `actionlint` 1.7.12 with shellcheck:
no findings.
