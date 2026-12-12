# 147 — minio-pkg `replace` on the tag `v3.1.3-aursu.1`

Date: 2026-12-12.

## What

In `go.mod`, the `replace` of `github.com/minio/pkg/v3` now points at
`github.com/aursu/minio-pkg/v3 v3.1.3-aursu.1`. Before, it pointed at the
pseudo-version `v3.1.4-0.20261212102903-1b2574ab1c08` that note 141 set.
`go.sum` changes to match.

The tag is the merge of aursu/minio-pkg PR #1 (`677664c` on `aursu/v3.1.3`).

## Why

The fork names each dependency by a tag; see `msgp` and `madmin-go` in
`go.mod`. A tag says what was released, while a pseudo-version only names a
commit on a branch. Note 141 announced this move.

## What changes in the build

Nothing in `wildcard/`: `git diff 1b2574a 677664c -- wildcard` is empty.
Between the pseudo-version and the tag, aursu/minio-pkg changed only these:

- `Makefile`: the golangci-lint install script now comes from its tag.
- `.golangci.yml`: two exclusion patterns now match the newer staticcheck
  wording.
- `ldap/validation.go`: gofmt, whitespace only.
- `go.mod`: the `toolchain` line is now `go1.27.5`. A dependency's
  `toolchain` line is ignored by the importing module, which is why the
  `go.mod` hash in `go.sum` changes but the build does not.
- `go.yml`: CI now runs on Go 1.27.5.

None of these alter compiled code. Its note 01 gives the details.

## Why not the obvious alternative

- **Keep the pseudo-version.** It builds the same code. But it names a
  branch commit rather than a release, and the next reader cannot tell
  from `go.mod` which fork release the server carries.

## Checked

On media-gw with golang 1.27.5, 2026-12-12:

- `go mod tidy` and `go mod verify`: `all modules verified`.
- `go list -m github.com/minio/pkg/v3` prints
  `v3.1.3 => github.com/aursu/minio-pkg/v3 v3.1.3-aursu.1`.
- `go build` passes.
- `TestBucketPolicyWildcardBounded`: `ok`.
