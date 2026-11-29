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
