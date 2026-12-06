# Release texts

One file per release, `aursu.<N>.md`, for the GitHub Release page of the
tag `RELEASE.<UTC time>.aursu.<N>` (`.github/workflows/github-release.yml`,
note 56):

- line 1: a short summary; the Release title is `<tag> — <summary>`;
- the rest: the Release text, Markdown. The workflow appends the image,
  its digest and a `docker pull` line.

These texts are for people outside the project: say what changed for a
user (CVE, component, behaviour, PR number). The internal plan's
vocabulary — phases, items, steps, groups — stays in `fork/reports/` and
`fork/notes/`.

**Order.** The file goes into `master` by pull request **before** the tag:
the workflow reads it from the tagged commit. Without it the Release text
falls back to the tag message. A text changed later is applied with the
workflow run by hand, `update: true`.

**`[skip ci]` on the tagged commit.** GitHub skips every push-triggered
workflow, the push of a tag included, when the commit the tag names has
`[skip ci]` in its message, and the release text's own pull request is
usually merged with it. Then the tag push starts nothing: run "Release
image" by hand on the tag (`gh workflow run release-image.yml --ref
<tag>`); on a tag ref it publishes and creates the Release as a tag push
would (`aursu.6`, report 11).

## Before the tag

Each result goes into the release report (`fork/reports/NN-release-aursu.<N>.md`).

1. **Server Go code:** `govulncheck` v1.10.0 `./...` with Go 1.27.4 on
   the commit to be tagged: no vulnerabilities.
2. **Console UI:** `yarn npm audit --recursive --environment production
   --no-deprecations` in `web-app/` of the `aursu/console` commit the
   server's `replace` names (Node 26.13.1, corepack 0.36.0, the yarn of
   `packageManager`). **Every release, even when the console did not
   change:** npm advisories appear for code that did not move.
3. **Server advisories:** the OSV query for `github.com/minio/minio`
   (`fork/memory/server-cves-aistor-only.md`); every CVE fixed or
   stated.
4. **Library advisories outside OSV:** for each dependency moved since the
   last release, its repository's advisories and release notes (notes 43,
   53).
5. **Base images:** every pinned digest in `Dockerfile.release` resolves
   in its registry (`docker buildx imagetools inspect`), not only from a
   local cache (note 57). The `9-ubi-micro` digest is served for a week
   only: Rocky rebuilds the tag on Sundays at about 08:30 UTC and quay
   drops the old digest (note 105). Check right before the tag; a tag
   pushed after a Sunday rebuild with the old pin fails to build.
6. **Release text:** `fork/releases/aursu.<N>.md` is in `master`.
7. **`mc`:** the commit `buildscripts/install-mc.sh` pins, and its
   `govulncheck` state.
