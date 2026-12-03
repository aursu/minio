# 90 — release checksum files name the asset

Date: 2026-12-03.

## What

- `.github/workflows/release-binaries.yml`: `minio-linux-<arch>.sha256sum`
  holds `<sha256>  minio-linux-<arch>`, the output of `sha256sum` on the
  asset, instead of `<sha256>  minio`. The "Check the download" step saves
  the downloads under their asset names and runs `sha256sum -c` on the
  checksum file as published.
- Note 76's table row points here.

From the first release built with this workflow (aursu.9). The assets of
aursu.7 and aursu.8 are not changed.

## Why

With `<sha256>  minio`, the usual check of a GitHub Release asset fails:

```sh
curl -fLO …/minio-linux-amd64
curl -fLO …/minio-linux-amd64.sha256sum
sha256sum -c minio-linux-amd64.sha256sum   # minio: No such file or directory
```

It passes only after renaming the binary to `minio`, which the release
text never said (aursu.7, aursu.8: "each with a `.sha256sum` file"); the
release check of aursu.8 tripped on it too (report 13).

Note 76's premise was wrong. It took `<sha256>  minio` to be "the format
of upstream's `dl.min.io` files". Upstream's `minio.sha256sum` is the
update information, `<sha256> minio.<release tag>` (`Makefile`,
`docker-buildx.sh`, `parseReleaseData` in `cmd/update.go`: "The second
word must be `minio.` appended to a standard release tag"); after a
download saved as `minio`, `sha256sum -c` on it fails as well. There was
no upstream format to keep.

Nothing automated reads the name in these files:

- the site (`aursu.github.io`, `pages.yml`) takes the first field, the
  hash, and writes its own `<sha256> minio.<tag>` update information;
- `mc admin update` reads the site's file, not the Release's (note 78);
- only this workflow's download check renamed the file to `minio`.

## Consequences

- **The site's install instructions** (`downloads/minio/index.md`) rename
  the binary before `sha256sum -c`; they follow the newest release, so
  they change in a pull request to `aursu.github.io` merged after the
  aursu.9 tag: download, `sha256sum -c`, then rename.
- **Running this workflow by hand on aursu.7 or aursu.8** now produces
  checksum files that differ from the published ones, and the run fails
  unless `replace` is set; set it only to rewrite those files on purpose.
- The same change in aursu/mc (its note 14).

## Client-visible change (for the release notes)

- **The `.sha256sum` files on the Release name the binary as published**
  (`<sha256>  minio-linux-<arch>`): `sha256sum -c minio-linux-<arch>.sha256sum`
  works right after the download. Up to aursu.8 they named it `minio`.

## Alternatives rejected

- **Keep `minio` and document the rename:** it keeps a check that fails
  by default, for a format nothing needs.
- **Rewrite the aursu.7 and aursu.8 checksum files:** the hashes are
  right, and the site's instructions for those releases rename first;
  changing published files would break them.

## Tests

The workflow runs only on a tag. Its two changed steps, run on stand-in
files in `golang:1.27.4`: the checksum lines name the assets;
`sha256sum -c` passes on the files as downloaded and in the download
check's directory; the first field is still the hash the site takes; the
old format fails the same check ("1 listed file could not be read").
