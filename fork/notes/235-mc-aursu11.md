# 235 — mc aursu.11 in the image and in go.mod

Date: 2026-12-24. aursu.20 (plan M-3, D47 #11).

## What

aursu/mc `RELEASE.2026-12-23T23-53-53Z.aursu.11` (`08525c0d`) replaces
aursu.9 (`fb598dfc`) in two places:

- `buildscripts/install-mc.sh`: the default release tag and commit. The
  release image's `/usr/bin/mc` and every test script take it from here.
- `go.mod`: the `replace` of `github.com/minio/mc`, which the console
  inside the server builds against. `go.sum` changes in its two lines.

aursu.11 is aursu.10 plus aursu/mc #44: aursu/minio-pkg
`v3.1.3-aursu.4`, the version this server uses since #286 (note 225).

## Why

mc parses an access key's policy itself, with its own copy of
minio-pkg, before it sends it. Up to aursu.10 that copy did not know
`admin:ForceUnlock` and `admin:InspectData` and refused such a policy:
"Resource must not be empty". The server accepts these actions since
#286. With aursu.9 in the image, `mc admin user svcacct add --policy` from
that image refused what the server accepts.

aursu.10 adds the access-key `--expiry-duration` in days, LDAP
`sts-revoke` by login name, and `retention` and `legalhold` through a
Signature V2 alias (mc notes 24–27). The image has shipped aursu.9 until
now.

The console's `replace` (console note 35) does not reach the server's
build: there the server's own `replace` applies, so it moves too. The
server, its image and the console then use one mc release (console
note 22).

## Alternatives rejected

- **Only `install-mc.sh`.** The console inside the server would stay
  built against aursu.9 while the image ships aursu.11.
- **Pin aursu.10.** The image's mc would still refuse the two admin
  actions.

## Tests

- `go build ./...`, `go vet ./cmd/`.
- `buildscripts/install-mc.sh` builds `mc version
  RELEASE.2026-12-23T23-53-53Z.aursu.11
  (commit-id=08525c0d00148f848dcd9565a2b3a31fad694158)`.
- **Live** (home repo `workspace/minio-fork/tools/aursu20-phase0/s10/`,
  `mc-aursu11.log`): this branch's server and the mc from
  `install-mc.sh`, mounted over the aursu.19 image. `mc admin user
  svcacct add --policy` with both admin actions creates the key. With the
  image's aursu.9 it was refused (`mc-image-aursu9.log`).
