# 105 — The ubi-micro digest is served for a week: bumped again

Date: 2026-12-06.

## What

- `Dockerfile.release`: the runtime base
  `quay.io/rockylinux/rockylinux:9-ubi-micro` moves from
  `sha256:223e4ec8…` (note 57) to `sha256:56beb2865c39f46979f2f200b44001d285ca082c6ef677cd9be87d59217df681`,
  the digest the tag names since 2026-12-06 08:37 UTC. A comment at the
  `FROM` line says why the pin goes stale.
- `fork/releases/README.md`, checklist item 5: the digest is served for a
  week only; check it right before the tag.

## Why

Note 57 took the rebuild of 2026-11-29 for a one-off. Quay's tag history
shows a weekly cadence, and each time the replaced digest stops being
served:

| digest | named by `9-ubi-micro` | served on 2026-12-06 |
|---|---|---|
| `9d483f0d…` | 2026-11-22 07:50 – 2026-11-29 08:23 UTC | no |
| `223e4ec8…` | 2026-11-29 08:23 – 2026-12-06 08:37 UTC | no |
| `56beb286…` | since 2026-12-06 08:37 UTC | yes |

There is no versioned `ubi-micro` tag (only `8-`, `9-` and
`10-ubi-micro`). aursu.9 was built at 05:45 UTC that day, three hours
before the rebuild, and is not affected. The first build after it, the
release of `aursu/operator` `v7.1.1-aursu.6` with the same pin, failed
with "not found" (operator note 18). Without this change, the next pull
request here that runs `release-image.yml` and the next release fail the
same way.

## Alternatives rejected

- **Unpin**, or a versioned Rocky image instead of ubi-micro: as in note
  57.
- **A copy of the base images in the fork's own registry**, which would
  not disappear: still the long-term answer (note 57), now with a weekly
  reason; part of the registry work planned after the current release
  wave.

## Tests

- `docker buildx imagetools inspect` on 2026-12-06: `223e4ec8…` and
  `9d483f0d…` "not found"; `56beb286…` is a manifest list with
  `linux/amd64`; the `9.9-minimal` pin of the CA stage still resolves.
- This pull request changes `Dockerfile.release`, so `release-image.yml`
  builds the image, checks the version stamp and logs in to the console
  through Keycloak on it.

## Re-pins since this note

Each re-pin is only a new digest in `Dockerfile.release`; this list keeps
them in one place.

| Date | Old digest | New digest | Found by |
|---|---|---|---|
| 2026-12-13 | `56beb286…` (not found at 22:48 UTC) | `sha256:5a63da5cd911d7d257180778b664e5dc6af2cda4d6c97488be4c3c5a70216a99` (amd64 `37990d8a…`, arm64 `19419ae7…`) | checklist item 5 before aursu.16 |
| 2026-12-20 | `5a63da5c…` (not found on 2026-12-20, checked before 10:30 UTC) | `sha256:22b48076e45725b6502b11d2ac2e474834bc8eca002777119cffd8c54c7d8edf` (amd64 `7803d688…`, arm64 `ada6e561…`) | the digest check before aursu.19 |
| 2026-12-27 | `22b48076…` (not found at 08:37 UTC) | `sha256:087c70b72ef83355bcedc07da6538722ba8d7338a0bd2626484428e61356e366` (amd64 `73cd093f…`, arm64 `a6ca9463…`) | the digest check before aursu.21 |

aursu/mc `Dockerfile.release` has the same stale pin; it is bumped with
the next aursu/mc release.
