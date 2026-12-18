# 187 — console pinned to the commit with the semver advisory fixed

Date: 2026-12-18.

## What

`go.mod`: `replace github.com/minio/console => github.com/aursu/console
v1.7.7-0.20261218095027-941bb7f6c314`, the merge of aursu/console #44 (its
note 31). Before: `3538596a5f4d`, the merge of console #43 (note 174).
`go mod tidy` moves nothing else; `go.sum` changes only in the two console
lines.

Between the two pins the console changes in three files:
`web-app/package.json` (the `semver` resolution `^7.5.2` → `^7.8.6`),
`web-app/yarn.lock` (`semver` 7.6.3 → 7.8.6) and its note.

## Why

GHSA-rfgr-cjwv-66j6, a ReDoS in `semver` before 7.8.6, sat in the web app's
build tooling at the old pin. As with the `tar` advisories (note 89), the
release should point at a console whose audited dependency tree no longer
has it (Alexander, 2026-12-18: the `semver` bump goes into aursu.18).

**The server binary does not change in substance.** No Go source and no
file of the committed UI bundle (`web-app/build/`) differ between the two
commits; `semver` is not in the bundle. What changes is the console module
version recorded in the binary's build information.

## Why not the obvious alternative

**Leave the pin, since nothing built changes:** the release checks audit
the console at the commit the server pins (note 89); at the old pin they
would keep reporting an advisory that is fixed in the console repository.

## Tests

- `go mod tidy` and `go build .` on media-gw: ok.
- CI of this PR.
