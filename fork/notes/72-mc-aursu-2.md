# 72 — mc pinned to aursu/mc aursu.2: support commands without SUBNET

Date: 2026-11-30.

## What

`buildscripts/install-mc.sh`: the default pin moves from
`RELEASE.2026-11-30T08-55-22Z.aursu.1` (`564e9111`) to
**`RELEASE.2026-11-30T20-44-49Z.aursu.2`** (`e95ae707`). The build method
is unchanged (note 69). `fork/memory/minio-images-removed.md` names the new
`ghcr.io/aursu/mc` image.

The server image (`Dockerfile.release` installs `/usr/bin/mc` with this
script) and every test script that builds `mc` through it get the new
client.

## Why

The aursu.6 release check (report 11) found that `mc support perf drive`
in the published server image refused to run: "Please register the
cluster first by running 'mc license register l'". That registration
gate for SUBNET, MinIO's commercial support service, has been upstream's
since 2022. It closed `mc support perf`, `top`, `diag`, `profile` and
`inspect` to every user of the fork. The serial drive speedtest that
note 66 fixed was out of reach without the hidden `--dev --airgap` flags.

aursu/mc #10 (its note 09), released as aursu.2:

- without SUBNET credentials, the support commands run like any other
  command and save their reports locally;
- `inspect` hands the user a decryption key instead of encrypting for
  MinIO;
- SUBNET-only commands and flags are hidden from help and completion;
- with credentials, everything is as before.

## Alternatives rejected

- **Ship aursu.2 only in the image, keep aursu.1 in tests**: the tests
  would not test the client users get (as in note 69).

## Tests

On the build server, `golang:1.27.4`, this branch's `install-mc.sh` with
its default pin:

- `mc version RELEASE.2026-11-30T20-44-49Z.aursu.2
  (commit-id=e95ae707b0ec…)`, the same line as the published
  `ghcr.io/aursu/mc:RELEASE.2026-11-30T20-44-49Z.aursu.2`;
- `vcs.revision=e95ae707…`, `vcs.modified=false`;
- `mc --help`, `mc support --help`, `mc support perf --help`: no line
  about SUBNET, `--airgap`, `--api-key`, callhome, register or the
  `license` command.

The behaviour against an aursu.6 server (perf, top, diag, profile,
inspect without registration) is measured in aursu/mc's note 09.

The CI of this pull request runs every suite that installs `mc` with this
script, and the `Release image` job builds the server image with it.
