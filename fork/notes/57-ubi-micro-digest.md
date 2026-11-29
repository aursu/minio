# 57 — Runtime base image re-pinned after quay deleted the old digest

Date: 2026-11-29.

## What

`Dockerfile.release` pins its runtime base
`quay.io/rockylinux/rockylinux:9-ubi-micro` by digest. The pin moves from
`sha256:9d483f0d…` to the tag's current list digest
`sha256:223e4ec87e98351ed4af2bc63c1f09a19332af2f6419b89f5a5e03aa4ead4208`
(Rocky Linux 9.9, image created 2026-11-29 08:22 UTC; amd64 manifest
`sha256:bd946298…`).

## Why

The release workflow of tag `RELEASE.2026-11-29T10-27-41Z.aursu.5` failed
in 22 s: `quay.io/rockylinux/rockylinux:9-ubi-micro@sha256:9d483f0d…: not
found`. Rocky rebuilt the `9-ubi-micro` tag at 08:22 UTC that day, and
quay deleted the manifest the tag no longer named. No image was published
for that tag. Builds on a host that still had the old image cached kept
working, which is why the break showed only in CI.

The other pinned base, `9.9-minimal@sha256:96aef884…` (the CA stage), still
resolves; its tag was not rebuilt.

## Alternatives rejected

- **Unpin** (`FROM …:9-ubi-micro`): the image would change under the same
  release name with every Rocky rebuild. A rotted pin is bumped, never
  removed.
- **Mirror the base images into `ghcr.io/aursu/…` and pin there**, so a
  rebuild upstream cannot delete what a release was built from. The
  better long-term answer, as for the other upstream images
  (`fork/memory/minio-images-removed.md`); a separate change with its own
  mirror workflow, not a fix for today's release.

## Tests

- `docker buildx imagetools inspect` of both pins on 2026-11-29: the old
  `9-ubi-micro` digest "not found", the new one and the `9.9-minimal` pin
  resolve.
- The new base runs: `cat /etc/rocky-release` prints "Rocky Linux release
  9.9 (Blue Onyx)".
- This pull request changes `Dockerfile.release`, so `release-image.yml`
  builds the image, checks the version stamp and logs in to the console
  through Keycloak on it.
