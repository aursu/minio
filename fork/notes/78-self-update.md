# 78 — Self-update from the fork: aursu.github.io and GitHub Releases, minisign

Date: 2026-12-01.

## What

`mc admin update ALIAS` and the server's start-up update check work again,
against the fork's releases:

| Step | Before | Now |
|---|---|---|
| release information | `dl.min.io/server/minio/release/<os>-<arch>/minio.sha256sum` | `https://aursu.github.io/server/minio/release/<os>-<arch>/minio.sha256sum`, same format: `<sha256> minio.<release tag>` |
| binary | next to the information file, `minio.<release tag>` | the release asset `https://github.com/aursu/minio/releases/download/<tag>/minio-<os>-<arch>` |
| signature | next to the information file, `minio.<release tag>.minisig`, MinIO Inc.'s key | binary URL + `.minisig`, the fork's key (minisign key ID `2E3AFDFB5DE980EF`) |
| start-up notice on Docker | `podman pull quay.io/minio/minio:RELEASE.<time>` | `docker pull ghcr.io/aursu/minio:<full release tag>` |
| start-up notice, binary | `dl.min.io/…/minio` | the release asset of the new tag |

- `cmd/build-constants.go`: `MinioReleaseBaseURL` is the site;
  `MinioReleaseDownloadURL` the GitHub release downloads.
- `cmd/update.go`: `releaseBinaryURL` gives the binary of a release: for the
  default information file the release asset (the tag must look like
  `RELEASE.<time>[.<suffix>]`, so the information file cannot steer the
  path); for any other information URL (a mirror passed to
  `mc admin update ALIAS <url>`) the file next to it, as on `dl.min.io`.
  `verifyBinary` takes the signature at the binary's URL + `.minisig`; for a
  mirror that is the same path as before. `defaultMinisignPubkey` is the
  fork's key; `MINIO_UPDATE_MINISIGN_PUBKEY` still overrides it.
  `getLatestReleaseTime` also returns the release tag, so the start-up
  notice names the real tag (`.aursu.N` included).
- `cmd/admin-handlers.go`: both update handlers use `releaseBinaryURL`.

The other two parts are outside this repository's code:

- **Signatures**: `release-binaries.yml` signs `minio-linux-<arch>` and
  attaches `minio-linux-<arch>.minisig` (note 76; secret
  `MINISIGN_SECRET_KEY`).
- **Information files**: the Pages workflow of `aursu/aursu.github.io`
  writes `server/minio/release/linux-<arch>/minio.sha256sum` for the newest
  release that carries both checksums and signatures; it runs on every push,
  by hand and daily.

## Why

`dl.min.io` answers 410, so every fork server's update check failed
silently and `mc admin update` could not work; the documentation had to say
so (aursu/docs note 03). The binaries are on GitHub Releases (note 76); the
site only holds the small pointer files, because the binaries (~120 MB each)
would weigh on GitHub Pages' size and traffic limits. The signature keeps
the update as safe as upstream's: the checksum alone comes from the same
place as the binary's pointer.

## How a mirror works

An air-gapped deployment hosts `<dir>/minio.sha256sum`,
`<dir>/minio.<tag>` and `<dir>/minio.<tag>.minisig` (the release assets
renamed) and runs `mc admin update ALIAS https://<mirror>/<dir>/minio.sha256sum`.

From note 183 on, every node must list the mirror in
`MINIO_UPDATE_MIRROR_URLS` (an HTTPS prefix such as `https://<mirror>/<dir>/`),
or the server refuses the URL before any request.

## Tests

- Unit: `TestReleaseBinaryURL` (asset URL for the default information file,
  a tag with a path in it refused, the mirror layout unchanged),
  `TestDownloadURL` (GitHub asset, ghcr.io pull hint).
- End to end on the build server: a server built from this branch with
  version `RELEASE.2026-11-01T00-00-00Z.aursu.0`, a local mirror in the
  dl.min.io layout holding the real aursu.6 binary signed with the fork's
  key: `mc admin update local <mirror>/…/minio.sha256sum --yes` fetched the
  information file, the binary and the `.minisig`, and the server came back
  as `minio version RELEASE.2026-11-30T13-28-00Z.aursu.6 (commit-id=708d299bd…)`.
  With the signature of another file in the mirror the update stopped with
  `selfupdate: signature verification failed` and the server stayed on its
  version.
- The signature written by `minisign` 0.11 (prehashed) verifies with
  `aead.dev/minisign` v0.3.0, the server's library; a binary with one bit
  changed does not.

## Not changed

- Servers on aursu.7 or older look at `dl.min.io` and cannot update
  themselves: they need one manual binary replacement to a release with
  this change.
- `mc update` (aursu/mc) uses its own URLs; its own change.
- Windows/macOS information files: the fork publishes Linux binaries only.
