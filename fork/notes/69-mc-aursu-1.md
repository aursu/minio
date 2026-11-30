# 69 — mc pinned to aursu/mc's first release

Date: 2026-11-30.

## What

`buildscripts/install-mc.sh`:

- the default pin moves from `RELEASE.2025-08-13T08-35-41Z` (`7394ce0d`,
  the last community release) to aursu/mc's first release,
  **`RELEASE.2026-11-30T08-55-22Z.aursu.1`** (`564e9111`);
- the version stamp drops the tag's suffix: `cmd.Version` gets the bare
  release time, the suffix stays in `cmd.ReleaseTag` only — as the server's
  `Dockerfile.release` does for `minio` (note 17) and aursu/mc's own
  `Dockerfile.release` for `mc`.

Every test script that builds `mc` through this script, and the server
image (`Dockerfile.release` installs `/usr/bin/mc` with it), get the new
client. `setup_3site_replication.sh` keeps its explicit 2021 client.
`fork/memory/minio-images-removed.md` lists the new `ghcr.io/aursu/mc`
images.

## Why

The pinned client carried 12 reachable `govulncheck` findings in its
dependencies, one of them a crash of `mc` by a crafted zstd response from
the server it talks to (GO-2026-6865). aursu/mc's first release fixes all
of them, builds with Go 1.27.4 and is published as an image
(`ghcr.io/aursu/mc`); its notes 01–08 and release page give the detail.

**The suffix.** The script computed the version as everything after
`RELEASE.`, then turned `-` into `:` after the `T`. For a fork tag that is
`2026-11-30T08:55:22Z.aursu.1`, not RFC 3339: `mc` parses `cmd.Version`
with `time.RFC3339` to learn its release time (`mcVersionToReleaseTime`,
`cmd/update-main.go`) and, failing, falls back to the binary's file
modification time. With the suffix cut, the binary carries the same
`Version` its release image carries.

## Alternatives rejected

- **Keep the 2025-08 client in tests, ship the new one only in the
  image**: the tests would no longer test the client users get.
- **Pin by tag only** (no commit): the script fetches by commit so that a
  moved tag cannot change what is built; tag and commit stay set together.

## Tests

- On the build server (`golang:1.27.4`), the edited script:
  - default pin: `mc version RELEASE.2026-11-30T08-55-22Z.aursu.1
    (commit-id=564e91119e03…)`, the same line as `ghcr.io/aursu/mc:<tag>`;
    `cmd.Version` in the binary is `2026-11-30T08:55:22Z`; `go version -m`
    build settings (flags, tags, `vcs.revision`, `vcs.modified=false`)
    equal the image binary's. The two binaries are not byte-identical.
  - the 2021 override (`MC_RELEASE_TAG`/`MC_COMMIT`): `mc version
    RELEASE.2021-03-12T03-36-59Z`, unchanged.
- CI of this pull request: every suite that installs `mc` runs it with the
  new client; the `Release image` job builds the server image with it.
