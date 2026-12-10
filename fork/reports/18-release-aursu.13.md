# 18 — Release RELEASE.2026-12-10T11-34-10Z.aursu.13

Date: 2026-12-10.

| | |
|---|---|
| Tag | `RELEASE.2026-12-10T11-34-10Z.aursu.13` (annotated) on `master` `7c70ac21c` (#190's merge) |
| Image | `ghcr.io/aursu/minio:RELEASE.2026-12-10T11-34-10Z.aursu.13`, also `:latest` |
| Digest | `sha256:c24d90af29f4b7264a4aa8da5775d9228b3697295f5065d16fa444595e0c8a12` (both tags) |
| Package | public: the manifest is served to an anonymous token (HTTP 200) |
| `minio --version` | `minio version RELEASE.2026-12-10T11-34-10Z.aursu.13 (commit-id=7c70ac21cfc55f1d7f72b30f47fc4c6a54552e98); go1.27.4 linux/amd64` |
| Workflow | "Release image" run `48536723873`, started by the tag push: build, check, publish; GitHub Release; "Release binaries" (build, check on arm64, attach); all green on the first attempt |
| GitHub Release | created by the run, title and text from `fork/releases/aursu.13.md`; latest |
| Binaries | `minio-linux-amd64` (122 605 728 bytes), `minio-linux-arm64` (114 163 872 bytes), each with `.sha256sum` and `.minisig` |
| Since `aursu.12` | #181–#190 |
| Console | `aursu/console` `99b71a9d99f885ddc1bd7f2abc96dd880df58262` (console #40: its mc `replace` only) |
| `mc` | `aursu/mc` `RELEASE.2026-12-10T01-45-37Z.aursu.7` / `c07ce501` |

## What is in it

The release text (`fork/releases/aursu.13.md`) has the details; in short:

- `minio server --check-config` (#189, note 131): checks the configuration
  a start would use and exits without starting; one JSON line, names only,
  exit 0 / 2 / 1. Made for the aursu/operator check pod.
- A PostPolicy upload gets the bucket's default retention without
  `s3:PutObjectRetention` (#182, note 125).
- Unknown sub-commands exit 1 again, and every version flag with a
  sub-command exits 1, `-v` and `--version` included (#183, #185, notes 126,
  128).
- OpenID with a stored key it does not know fails again (#184, note 127).
- `Config.ResolvedTargets` resolves the comment and refuses an unregistered
  subsystem (#185, note 128); latent.
- Documentation corrections of reviews 06 and 07 (#184, #186, note 129).
- The bundled `mc` is aursu.7, console `99b71a9d` (#187, note 130).
- Chart 5.4.8 and report 17 (#181).

## Checklist before the tag (`fork/releases/README.md`)

Run on `master` `4c2831b11` (#189's merge); #190 (the release text) merged
after it. `go.mod` changed since aursu.12 only in the mc and console
`replace`s; `Dockerfile.release` is unchanged.

| Check | Result |
|---|---|
| 1. `govulncheck` v1.10.0 `./...`, Go 1.27.4 | **No vulnerabilities found** |
| 2. UI audit, `yarn npm audit --recursive --environment production --no-deprecations`, `aursu/console` `99b71a9d99f885ddc1bd7f2abc96dd880df58262` `web-app/` (Node 26.13.1, corepack 0.36.0) | **No audit suggestions** |
| 3. OSV, `github.com/minio/minio` | 28 entries, 15 CVEs, unchanged |
| 3. OSV, all 278 `go.mod` modules and the `replace` targets | none |
| 4. Libraries moved since aursu.12 | only the aursu/mc and aursu/console pins (own forks); GitHub global Go advisories published since 2026-12-09: 3 packages, none in `go.sum` |
| 5. Base images | the three pinned digests resolve (`9-ubi-micro@sha256:56beb286…`, valid until the Sunday 2026-12-13 rebuild); checked again right before the tag |
| 6. Release text | `fork/releases/aursu.13.md` in `master` (#188, #190); the merge commit has no skip-ci marker |
| 7. `mc` | aursu/mc aursu.7 (`c07ce501`); `govulncheck`: no vulnerabilities found |

## CI on the way

#181–#190: every check green on each pull request (22 checks; #184 and
#187, which touch the release workflows or `install-mc.sh`, 23 with
"Release image" building and checking the image). #181, #186, #188, #190
change texts only.

## Check of the published release

On the build server, everything downloaded from GitHub and ghcr:

- `:<tag>` and `:latest` resolve to the same digest; the manifest is served
  to an anonymous token. Image size 244 MB.
- `minio --version` prints the one line with the tag and `7c70ac21c`; the
  bundled `mc --version` names aursu/mc aursu.7 and `c07ce501`.
- **This release's command-line fixes on the published image:** `minio
  bogus` and `minio servr /data` exit 1 ("is not a minio sub-command");
  `minio -v server /data`, `-vv server /data` and `--copyright bogus` exit 1
  ("take no sub-command or argument").
- **`--check-config` on the published image**, no network, read-only root,
  uid 1000, `minio server --check-config '/data{1...4}'`: valid → exit 0;
  `MINIO_STORAGE_CLASS_STANDARD=EC:9` → `storage_class`, `fatal`, exit 2;
  `MINIO_API_REQUESTS_MAX=x` → `api`, `ignored`, exit 2; an OpenID provider
  that cannot be reached → valid, exit 0.
- **Binaries**: `sha256sum -c` OK for both; `minisign -V` with the public
  key `RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16` verified,
  trusted comment `minio-linux-<arch> RELEASE.2026-12-10T11-34-10Z.aursu.13`
  for both. `minio-linux-amd64` is byte-identical to `/usr/bin/minio` of
  the image (sha256
  `ded3f859f337ab6aed1c11fe09da3f06516b2a195c3ef8b1d63f581c130fb6ff`).
- **Update information:** after the Pages run (`48541002492`),
  `aursu.github.io/server/minio/release/linux-<arch>/minio.sha256sum` names
  this release for amd64 and arm64 (`x-cache: MISS`).
- **Self-update from aursu.12:** the aursu.12 binary from its GitHub
  Release, four drives (each a mount of its own), uid 1000: `mc admin
  update` reports "upgraded server from 2026-12-09T17:46:39Z to
  2026-12-10T11-34-10Z", the server is online again, the binary on disk is
  the aursu.13 one.

## After the tag

- The chart (`helm/minio`, version 5.4.9) and the docker-compose example
  default to this release (this pull request).
- `aursu/operator`: this release becomes the default MinIO image of `.9`,
  in the Operator's own release work.
