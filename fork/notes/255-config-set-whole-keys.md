# 255 — `mc admin config set` finds keys only as whole keys

Date: 2026-12-24. aursu.21 S8; Karl 7 (aursu.17 plan), M6.

## What

`kvFields` (`internal/config/config.go`), which splits the `k1=v1 k2=v2`
of `mc admin config set` into fields, finds each key with `kvKeyIndex`:
`key=` counts only at the start of the input or after white space (space,
tab, CR, LF). It looked for the first `key=` anywhere, so a key was found
inside a longer key or inside a value.

## Why

M6 (2026-12-24, a throwaway test over every registered subsystem, 33 of
them): two pairs where one key ends with another, `api disable_odirect` /
`odirect` and `scanner idle_speed` / `speed`. Neither long key could be
set: `scanner idle_speed=off` was split into `idle_` and `speed=off` and
refused with "key 'idle_', cannot have empty value". Live, aursu.20: both
`api disable_odirect=on` and `scanner idle_speed=off` refused that way.

The same search found a key inside a value: `endpoint=http://h/?auth_token=x`
on a webhook target was split into `endpoint=http://h/?` and
`auth_token=x`.

Upstream since 2020 (318420551).

## Alternatives rejected

- **Look the longer keys up first:** fixes the two pairs M6 found but not
  a key inside a value, and depends on the key list.
- **A quoting-aware tokenizer:** values may hold unquoted spaces today
  (`connection_string=" host=… "` is quoted, but a comment need not be);
  changing how values are split is a wider change than the defect.

## Limits

- A value that holds white space followed by another key and `=` is still
  split there, as before (`comment=a speed=x`).

## Tests

- `internal/config/config-whole-keys_test.go`: `TestKVFieldsWholeKeys`
  (long key alone, short or long key first, the odirect pair, a key inside
  a value, a key after a tab) and `TestSetKVSWholeKeys` (`scanner
  idle_speed=off` sets idle_speed, leaves speed). On `master` (`62e8c38fa`)
  four `kvFields` cases and `TestSetKVSWholeKeys` fail ("key 'idle_',
  cannot have empty value").
- Mutations, caught: only the start of input counts; only a space counts
  (not a tab).
- Live (home repo `workspace/minio-fork/tools/s8-aursu21/odirect-and-keys.sh`,
  logs `odirect-and-keys-{aursu20,branch}.log`): aursu.20 refuses
  `api disable_odirect=on` and `scanner idle_speed=off` ("key 'disable_'",
  "key 'idle_'"); the branch stores both.
