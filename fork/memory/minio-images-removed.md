---
name: minio-images-removed
description: MinIO's public server and mc images are gone from Docker Hub and Quay; use Alexander's copies in ghcr.io/aursu/minio/* (public) — last official server, mc, Dex/OpenLDAP test images, Operator v7.1.1 and its sidecar; the fork's own releases are ghcr.io/aursu/minio:RELEASE.*.aursu.*.
metadata:
  type: reference
---

Upstream state, checked 2026-11-19: `minio/minio`, `minio/mc` on Docker Hub
return 404; `quay.io/minio/minio`, `quay.io/minio/mc` are not pullable.
Anything that pulls them — upstream workflows, the console's `Makefile` test
targets — must be pointed at the copies below.

Copies in Alexander's registry, all public, amd64, verified 2026-11-19:

| Image | Digest | Notes |
|---|---|---|
| `ghcr.io/aursu/minio/minio:RELEASE.2025-03-12T18-04-18Z` | `sha256:fe066789…` | last official server image MinIO published; embeds console **v1.7.6** — the reference for how the restored console behaves |
| `ghcr.io/aursu/minio/mc:RELEASE.2025-08-13T08-35-41Z` | `sha256:bdfae21c…` | last official `mc` image; use it for tests instead of building `mc` |
| `ghcr.io/aursu/minio/dex:latest` | list `sha256:d166f4d4…` → `sha256:2faa1449…` | identical to `quay.io/minio/dex:latest` (original manifest inside the list) |
| `ghcr.io/aursu/minio/openldap:latest` | list `sha256:072da886…` → `sha256:45afc9fa…` | identical to `quay.io/minio/openldap:latest` |
| `ghcr.io/aursu/minio/operator:v7.1.1` | list `sha256:cd587f60…` | MinIO Operator, last release (2025-04-23); same digest as `quay.io/minio/operator:v7.1.1` and Docker Hub; amd64, arm64, ppc64le, s390x. Copied 2026-11-30 |
| `ghcr.io/aursu/minio/operator-sidecar:v7.0.1` | list `sha256:ccc4fb79…` | the sidecar Operator v7.1.1 uses by default (`pkg/resources/statefulsets/minio-sidecar.go`); there is no `v7.1.1` sidecar tag in any registry. Same digest as quay and Docker Hub. Copied 2026-11-30 |

Copied with `docker buildx imagetools create`, which wraps the original
single manifest in a manifest list: compare the inner digest, not the top one.
A source that already is a manifest list (the two Operator images) is copied
as is, with its original digest.

The Operator copies are the upstream images unchanged, not rebuilt from
source: they carry the dependencies of `aursu/operator` `master` (Go 1.23;
13 reachable `govulncheck` findings on 2026-11-30). The default MinIO and KES images the Operator names
(`quay.io/minio/minio:RELEASE.2025-04-08T15-41-24Z`, `quay.io/minio/kes`)
are not pullable: a Tenant must set `spec.image` to a fork release.
2026-12-05: the fork builds its own Operator, aursu/operator tags
`v7.1.1-aursu.<N>`, images `ghcr.io/aursu/minio/operator` and
`ghcr.io/aursu/minio/operator-sidecar` at the same tag (`v7.1.1-aursu.5`
checked); its new Tenants default to a fork release. Install guide:
aursu/operator `fork/install.md`. The copies above stay the reference for
the upstream Operator.

**The fork's own server releases** (since 2026-11-24) are a different
repository path: `ghcr.io/aursu/minio:RELEASE.<time>.aursu.<N>` and
`:latest`, public, amd64, built and pushed by
`.github/workflows/release-image.yml` on a release tag (note 18), with the
full console and `mc` inside. Releases and their digests are in the
per-release reports (`fork/reports/06`–`13` for `aursu.1`–`aursu.8`, 2026-12-05). Use
them, not the copy above, wherever the fork's server is meant; the copy
above stays the reference for the last official upstream image.

**The fork's own mc releases** (since 2026-11-30):
`ghcr.io/aursu/mc:RELEASE.<time>.aursu.<N>` and `:latest`, public, amd64,
built by aursu/mc's `release-image.yml` (its note 08). First:
`RELEASE.2026-11-30T08-55-22Z.aursu.1`, digest `sha256:3e6678ef…`.
aursu.2 `RELEASE.2026-11-30T20-44-49Z.aursu.2` (support commands without
SUBNET), digest `sha256:8391b563…`. aursu.3 `RELEASE.2026-12-01T08-16-46Z.aursu.3`
(etcd client 3.6.17), digest `sha256:25cd4fc7…`. aursu.4
`RELEASE.2026-12-01T13-56-00Z.aursu.4` (`mc update` from the fork, signed
binaries), digest `sha256:5af95936…`. aursu.5
`RELEASE.2026-12-05T17-47-52Z.aursu.5` (madmin-go and msgp forks, the
`--json` metrics panic fixed), digest `sha256:5450d29a…`. aursu.6
`RELEASE.2026-12-09T11-44-12Z.aursu.6` (one-line `mc --version`, `support
inspect` without `SHELL`, madmin-go and msgp as the server's), digest
`sha256:6ae4a2f1…`. aursu.7 `RELEASE.2026-12-10T01-45-37Z.aursu.7` (the
version flags take no command; `-vv`, `-vvv`, `--copyright` need no
writable home), digest `sha256:fc76f42c…`. Current:
`RELEASE.2026-12-11T18-12-32Z.aursu.8` (Go 1.27.5, x/net v0.64.0),
digest `sha256:cd01a3c6…`. Use them where a
released `mc` image is needed; `buildscripts/install-mc.sh` pins the same
release (notes 69, 72, 75, 81, 101, 124, 130, 139). The server binary links mc's code from the same commit (note 75).

Related: [[aistor-not-usable]], [[console-source-go-proxy]].
