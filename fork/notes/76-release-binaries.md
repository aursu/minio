# 76 — Release binaries: minio-linux-amd64 and minio-linux-arm64

Date: 2026-12-01.

## What

Every release gets two server binaries on its GitHub Release page, with
checksum files:

| Asset | Content |
|---|---|
| `minio-linux-amd64`, `minio-linux-arm64` | static Linux builds (`CGO_ENABLED=0`, `-tags kqueue`, `-trimpath`, the image's ldflags and version stamp) |
| `minio-linux-<arch>.sha256sum` | `<sha256>  minio`, the format of upstream's `dl.min.io` files: the documented install saves the download as `minio` (aursu.7 and aursu.8; from aursu.9 `<sha256>  minio-linux-<arch>`, and the premise is corrected: note 90) |
| `minio-linux-<arch>.minisig` | minisign signature with the fork's release key (ID `2E3AFDFB5DE980EF`), which `mc admin update` checks (note 78) |

They are what `https://github.com/aursu/minio/releases/latest/download/<asset>`
returns, which the download page (`https://aursu.github.io/downloads/minio/`)
and the installation documentation link to.

- **`Dockerfile.release`**: the build stage compiles both architectures into
  `/out/dist/minio-linux-<arch>` and installs the native one as
  `/out/bin/minio`, as before; a new stage `dist` holds only the two
  binaries (`--target dist --output type=local,dest=…`). The image is
  unchanged: same `go build`, same `/usr/bin/minio`.
- **`.github/workflows/release-binaries.yml`** (new), after aursu/mc notes 11
  and 12:
  - *Build*: the recipe (`Dockerfile.release` and
    `Dockerfile.release.dockerignore`) is checked out from the run's ref
    into `recipe/`, the source from the tag into `src/`; `--target dist`.
  - *Check and checksum*: both files are static ELF of the right machine;
    the amd64 binary, run as `minio`, prints `minio version <tag>
    (commit-id=<tag commit>)`; checksum files written.
  - *Same as the release image*: `minio-linux-amd64` must be byte-identical
    to `/usr/bin/minio` of `ghcr.io/aursu/minio:<tag>`.
  - *Check on arm64* (`ubuntu-24.04-arm`): the arm64 binary's version line.
  - *Sign*: after that comparison, both binaries are signed with minisign
    (secret `MINISIGN_SECRET_KEY`; the caller passes `secrets: inherit`) and
    each signature is checked against the public key in the workflow.
  - *Attach*: uploads the six assets; an asset already attached is left
    alone when identical, and the run fails when it differs unless
    `replace` is set; then downloads each by its Release URL and checks it
    with `sha256sum -c` and `minisign -V`.
- **`release-image.yml`**: a tag push calls `release-binaries.yml` after the
  GitHub Release is created; a pull request that changes it runs the image
  build and checks.

## Why

The documentation's installation pages downloaded `minio` from `dl.min.io`,
which answers 410, and the fork published only a container image. A host
without a container runtime had no way to install the server.

The recipe is checked out apart from the source for two reasons (aursu/mc
note 12). A tag made before this change has no `dist` stage, yet gets
binaries from a run on that tag; and a recipe copied into the source tree
makes Go stamp `vcs.modified=true`, so the bytes differ from the release's.
The comparison with the published image proves that a binary attached to an
older tag is that release's own build.

`Dockerfile.release.dockerignore` is checked out with the recipe because
BuildKit looks for it next to the Dockerfile: it keeps `.git` in the build
context, which `gen-ldflags.go` needs for the commit stamp.

The server names itself after its file (`filepath.Base(args[0])` in
`cmd/main.go`), so the version checks run it under the name `minio`.

## Not changed

- `MinioReleaseBaseURL` (`dl.min.io`), which `minio update` uses: pointing
  it at these assets needs the update code to accept the checksum layout;
  a separate change.
- Other architectures and packages (RPM, DEB): Linux amd64 and arm64 only,
  as decided.

## Tests

On the build server, with the clean tag `RELEASE.2026-11-30T13-28-00Z.aursu.6`
(`708d299bd`) as the context and this recipe outside it, `--target dist`:
`minio-linux-amd64` sha256 `ca815549…`, byte-identical to `/usr/bin/minio`
of `ghcr.io/aursu/minio:RELEASE.2026-11-30T13-28-00Z.aursu.6`;
`minio-linux-arm64` `7247d8be…`. The amd64 binary prints
`minio version RELEASE.2026-11-30T13-28-00Z.aursu.6 (commit-id=708d299bd7941afc32339506677a8c797fdf767e)`.
actionlint 1.7.7: clean.

aursu.6 and aursu.7, tagged before this change, get their binaries from a
run of this workflow by hand on the tag.
