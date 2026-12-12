# 140 — the fan-out test client signs its list

Date: 2026-12-12.

## What

`fork/test/exploits/fanout-empty-list/fanout_empty.py`, the client of the
`fanout-empty-list`, `post-quota` and `post-retention` e2e tests. When it
sends a fan-out list, its POST policy now:

- names the list: `["eq", "$x-minio-fanout-list", <list>]`;
- allows any key under the form key's directory,
  `["starts-with", "$key", <directory>]`, instead of `["eq", "$key", <form key>]`.
  The directory is empty when the form key has none (`post-retention`'s
  `fanout-form.txt` with entries `fan/1`, `fan/2`).

A plain POST (list `-`) signs the same policy as before. The
README of `fanout-empty-list` names the change; the scripts are unchanged.

## Why

Since note 134 (#196, aursu.14) the server checks a fan-out list as a form
field: the signed policy must name it, and every entry's key must meet the
policy's `$key` conditions. The client named neither, so every fan-out
POST of the three tests got 403 "Each form field that you specify in a
form must appear in the policy" before the code they test ran:

- `fanout-empty-list`: the one-entry control was refused;
- `post-quota`: the fan-out over the quota was refused by the policy, not
  by the quota;
- `post-retention`: no fan-out object was written, and the script stopped
  at `mc stat` (exit 1).

Found in the check of the published aursu.14 (report 19), where the three
tests were run with a copy of the client.

**Why `eq` on the list and the directory, not `starts-with ""` for both.**
A client signs what it sends; the exact list and the narrowest `$key`
prefix that the tests' entries meet keep the policy as strict as the
request allows. Every test's entries share the form key's directory
(`entry/`, `fo/`) or the form key has none.

## Checks

media-gw, the three `e2e.sh` from this branch:

| Image | `fanout-empty-list` | `post-quota` | `post-retention` |
|---|---|---|---|
| aursu.14 (published) | one entry stored; `}`, `]` 400 `MalformedPOSTRequest` | fan-out 400 `XMinioAdminBucketQuotaExceeded`, none stored | both fan-out entries GOVERNANCE, delete refused |
| aursu.13 (published, before note 134) | as aursu.14 | as aursu.14 | as aursu.14 |
| the README's "before" image | aursu.9: as its column (403 for `}`, `]`) | aursu.10: **all four stored** | aursu.10: **no retention, both deleted** |

Every result matches the tests' README tables. The `master` build of note
106, the second column of `fanout-empty-list`'s table, was not rebuilt and
not run with the new client. aursu.9, aursu.10 and aursu.13, which
predate note 134 as that build does, accept the signed list.
