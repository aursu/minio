# 73 — What the server and the chart show users points at this fork

Date: 2026-12-01.

## What

Every address the program, the Helm chart or the issue form shows a user
moves from MinIO Inc.'s sites to this fork:

| Where | Before | Now |
|---|---|---|
| startup `Docs:` line (`cmd/server-startup-msg.go`) | `https://docs.min.io` | `https://aursu.github.io/minio/` |
| startup `CLI:` line | `docs.min.io/…/reference/minio-mc.html#quickstart` | `aursu.github.io/minio/reference/minio-mc.html#quickstart` |
| update notice on Kubernetes and DC/OS (`cmd/update.go`) | `…/operations/deployments/kubernetes.html` | same page under `aursu.github.io/minio/` |
| FS backend error (`cmd/format-erasure.go`) | `…/baremetal-migrate-fs-gateway.html` | same page under `aursu.github.io/minio/` |
| erasure-coding and TLS hints (`internal/config/errors.go`) | `…/erasure-coding.html`, `…/network-encryption.html` | same pages under `aursu.github.io/minio/` |
| "Unexpected error" (`internal/config/errors.go`) | "Please contact MinIO at https://slack.min.io" | "Please report this issue at https://github.com/aursu/minio/issues" |
| `errUnexpected` (`cmd/storage-errors.go`) | `github.com/minio/minio/issues` | `github.com/aursu/minio/issues` |
| chart `NOTES.txt`, `values.yaml` comments | `docs.min.io/community/minio-object-store/…` | `aursu.github.io/minio/…` |
| issue form contact links (`.github/ISSUE_TEMPLATE/config.yml`) | MinIO Slack, SUBNET pricing | the fork's documentation |

`https://aursu.github.io/minio/` is where the fork's documentation
(`aursu/docs`) is published as HTML; the paths are the documentation's own
(`<source path>.html`), so each link lands on the same page it did on
`docs.min.io`. The chart's "deploy-minio-multi-node-multi-drive" page is
`operations/deployments/baremetal-deploy-minio-server.html` there, as in
note 71.

## Why

Upstream took its community documentation off `docs.min.io` on
2025-10-10; every one of these addresses now redirects to the
documentation of AIStor, a different product (note 71). Notes 70 and 71
moved the Markdown links; the addresses compiled into the binary, printed
by the chart after `helm install`, and offered by the issue form were
left. A user starting the server was sent to another product's manual,
and an unexpected error told them to contact MinIO Inc. on Slack.

## Not changed

- **`MinioReleaseBaseURL`** (`cmd/build-constants.go`, `dl.min.io`):
  `minio update` downloads from it, and `dl.min.io` answers 410. It needs
  the fork's release binaries first; a separate change.
- **`internal/config/subnet`**: the SUBNET endpoint is what `mc license`
  and call-home talk to, not a link for a reader.
- **Comments citing upstream issues** (`github.com/minio/minio/issues/NNNN`):
  they explain where code came from; the issues stay readable upstream.
- **`play.min.io`** as the default endpoint of the `docs/debugging` tools.
- **Chart version**: the release's post-tag pull request bumps it with the
  new image, as for every release.

## Checks

On media-gw, Go 1.27.4: `go build ./...`, `go vet ./cmd/ ./internal/config/`,
`go test ./cmd/ -run 'DownloadURL|Update'` and `go test ./internal/config/`
pass; `helm lint` passes. Each target page and anchor (`#quickstart`,
`#third-party-certificate-authorities`, `#access-management`,
`#access-keys`) exists in an HTML build of `aursu/docs` with PR
aursu/docs#1. The site itself is not published yet: the links answer once
the documentation is on GitHub Pages.
