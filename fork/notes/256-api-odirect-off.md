# 256 — `api odirect=off` turns O_DIRECT off

Date: 2026-12-24. aursu.21 S8; Karl 9 (aursu.17 plan).

## What

`api.LookupConfig` (`internal/config/api/api.go`) sets
`EnableODirect: enableODirect && !disableODirect`: either `odirect=off`
(`MINIO_API_ODIRECT=off`) or the older `disable_odirect=on`
(`MINIO_API_DISABLE_ODIRECT=on`) turns O_DIRECT off. `odirect` is read
with its default (`on`) when the stored configuration lacks it, so the
default stays on.

## Why

It was `enableODirect || !disableODirect`: with `disable_odirect` unset,
`!disableODirect` is true, so `odirect=off` did nothing; and
`disable_odirect=on` did nothing while `odirect` kept its default `on`.
O_DIRECT went off only with both switches set, and `disable_odirect`
could not be set with `mc admin config set` at all (note 255). Live,
aursu.20: after `odirect=off` an 8 MiB PUT still opened its 4 part files
with O_DIRECT.

Upstream since 2023 (73edd5b8f, which introduced `odirect`).

## Alternatives rejected

- **Drop `disable_odirect`:** stored configurations that set it would be
  refused as unknown on upgrade.
- **Keep `kvs.Get(apiODirect)`:** with `&&`, a configuration without the
  key would turn O_DIRECT off; the stored configuration is merged with the
  defaults today, but the default must not depend on that.

## Limits

- O_DIRECT is still used only where the drive supports it (checked at
  start) and not on a single-drive deployment, as before.

## Tests

- `internal/config/api/odirect_test.go`, `TestLookupConfigODirect`:
  default on; `odirect` not stored on; `odirect=off`, `disable_odirect=on`,
  both, `MINIO_API_ODIRECT=off` off; the variable `on` over a stored `off`
  on. On `master` (`62e8c38fa`) three cases fail ("O_DIRECT on, want off").
- Mutation, caught: `kvs.Get` instead of `GetWithDefault`.
- Live (home repo `workspace/minio-fork/tools/s8-aursu21/odirect-and-keys.sh`):
  4 drives on xfs volumes, strace of `openat` during an 8 MiB PUT, part
  files opened with O_DIRECT. aursu.20: default 4, after `odirect=off` 4.
  Branch: default 4, after `odirect=off` 0 of 4, after `odirect=on` and
  `disable_odirect=on` 0 of 4.
