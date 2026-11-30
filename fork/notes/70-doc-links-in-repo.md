# 69 — Documentation links point at this repository

Date: 2026-11-30.

## What

The first of three passes over the links in the Markdown files inherited
from upstream; `fork/` is not touched (all its links work, and its files
are records). This pass changes only links whose target is in this
repository or in `aursu/mc`:

- **94 links to `github.com/minio/minio` files** (`blob/master`,
  `tree/master`, `raw.githubusercontent.com/.../master`, and one malformed
  `github.com/minio/minio/master/...`) in 34 files become relative links
  to the same file here. Every target exists in our tree (checked by the
  script that rewrote them). `helm/minio/README.md`, read outside the
  repository with the chart, has no such link.
- **Stale tables of contents**, whose anchors no longer match the
  headings:
  - `docs/tls/README.md`: the headings were numbered ("1. Install MinIO
    Server", "3.1 Use `certgen` …"); the list also named a section
    "3.3 Use OpenSSL (with IP address)" that no longer exists, and called
    GnuTLS 3.4, which is 3.3 now. Removed and renumbered.
  - `docs/multi-tenancy/README.md`: numbered headings.
  - `docs/bucket/notifications/README.md`: the target table linked
    `#AMQP`, `#Redis` …; the sections are "Publish MinIO events via …".
  - `docs/security/README.md`: acronyms (`#sse`, `#oek`, `#kek` …) were
    linked as if each had an anchor; they are entries of the "Acronyms"
    list, which has one. They now link to `#acronyms`.
- **`minio/mc` links**: the repository and image use `aursu/mc`
  (`buildscripts/install-mc.sh`), so `docs/batch-jobs`, `docs/ftp` and
  `docs/security` link there. The "mc admin complete guide"
  (`minio/mc/docs/minio-admin-complete-guide.md`) exists neither in
  `minio/mc` nor in `aursu/mc`; `docs/config` and `docs/security` now
  name the command without the link.
- `internal/ringbuffer/README.md` (vendored from smallnest/ringbuffer)
  showed `Circular_Buffer_Animation.gif`, which was never copied; the image
  line is removed.

## Why

Upstream archived `minio/minio` and `minio/mc`. Links to them still open,
but they show upstream's last state, not this fork's: a document changed
here would link to upstream's older copy of its neighbour. A relative link
always shows the file of the branch being read.

## Alternatives rejected

- **Absolute links to `github.com/aursu/minio/blob/master/…`** everywhere:
  they pin `master`, so a reader on a release tag or a branch gets
  `master`'s file. Relative links follow the branch; GitHub renders them,
  images included.
- **Keep the upstream links, since they still resolve**: see "Why".

## Next passes

- External links that are dead or now lead elsewhere: docs.min.io (it
  redirects to AIStor; the community documentation is mapped to
  `aursu/docs`), Slack and Docker Hub badges, `quay.io/minio/minio`
  images, WSO2 documentation, and others.
- `aursu/console`'s own documents.

## Tests

- Every link in the Markdown files of the branch's tree, outside
  `fork/`, extracted and checked by a script: every relative link resolves
  to an existing file, and every anchor to a heading or `<a name>` of its
  target (GitHub's anchor rules). Before this change the same check found
  55 broken anchors and one missing file.
- `grep`: no `github.com/minio/minio/(blob|tree|raw)`,
  `raw.githubusercontent.com/minio/minio` or `github.com/minio/mc` link is
  left outside `fork/`.
- No code changes.
