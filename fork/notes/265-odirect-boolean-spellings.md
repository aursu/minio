# 265 — The O_DIRECT switches take any spelling of a boolean

Date: 2026-12-26. aursu.21, review 20 M-2 (a regression of note 256).
Follows note 256.

## What

`api.LookupConfig` (`internal/config/api/api.go`) reads `api odirect` /
`MINIO_API_ODIRECT` and `api disable_odirect` /
`MINIO_API_DISABLE_ODIRECT` with `config.ParseBool`, through a new helper
`boolOr`:

- `true`, `1`, `on`, `enabled` and the other spellings `ParseBool`
  accepts count as on; `false`, `0`, `off`, `disabled` count as off;
- a value that spells no boolean keeps O_DIRECT on, as aursu.20 did.

## Why

Note 256 made `odirect` count as on only when it equals `on`. aursu.20
kept O_DIRECT on unless `disable_odirect=on`, whatever `odirect` said. So
`MINIO_API_ODIRECT=true` (or `1`, `ON`, `enabled`), set by a deployment
that meant it on, now turned O_DIRECT off without a word.

Measured (home repo
`workspace/minio-fork/tools/r20-aursu21/m2-odirect-spellings-*.log`, the
S8 stand: 4 drives, strace counts the part files of an 8 MiB PUT opened
with O_DIRECT):

| `MINIO_API_ODIRECT` | aursu.20 | `master` `981b63cff` |
|---|---|---|
| `on` | 4 of 4 | 4 of 4 |
| `true`, `1`, `ON`, `enabled`, `yes` | 4 of 4 | 0 of 4 |
| `off`, `false` | 4 of 4 | 0 of 4 |

## Decision by Hans, against the plan's first wording

The plan (D66) said "an unknown value is an error". The code does not
allow that safely: at start, `applyDynamicConfigForSubSys` only logs an
error of `api.LookupConfig` and then applies the configuration it
returned, and that configuration is empty at the point of the error. A
typo in `MINIO_API_ODIRECT` would reset every other `api` setting
(requests limits, CORS, trusted proxies). An unknown value therefore keeps
O_DIRECT on, which is what aursu.20 did with any value.

## Alternatives rejected

- **An error for an unknown value:** see above.
- **Only `on`/`off` documented, nothing changed:** the regression stays
  for deployments that used another spelling and had O_DIRECT on.

## Limits

- `mc admin config set api odirect=yes` is accepted and keeps O_DIRECT
  on, as in aursu.20.

## Tests

- `internal/config/api/odirect_test.go`, `TestLookupConfigODirect`, new
  cases:
  - `true`, `1`, `ON`, `enabled` (variable) and `true` (stored) keep it
    on;
  - `false`, `0` (variable), `disabled` (stored odirect) and `true`
    (stored disable_odirect) turn it off;
  - `yes` (variable odirect, stored disable_odirect) keeps it on.
- On `master` (`981b63cff`) seven of these cases fail.
- Mutations, each caught: an unknown `odirect` turning it off; an unknown
  `disable_odirect` turning it off.
- `-race` for the whole package; `go vet`; golangci-lint 2.15.0 on
  `./internal/config/...`: 0 issues.
- Live, the stand above with the branch binary: `on`, `true`, `1`, `ON`,
  `enabled`, `yes` — 4 of 4 part files with O_DIRECT; `off`, `false` — 0
  of 4.
