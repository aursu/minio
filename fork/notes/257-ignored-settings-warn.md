# 257 — the server warns at start about old settings it no longer reads

Date: 2026-12-24. aursu.21 S8; Karl 10–12 (aursu.17 plan), new shape
decided by Alexander on 2026-12-22: the old names are not honoured again;
the server says so.

## What

- `ignoredSettingsWarnings` (`cmd/config-ignored-settings.go`) returns
  "X no longer has any effect, use Y" for each of these that is set;
  `serverMain` adds them to the warnings printed after the start banner:
  - `MINIO_REGION_NAME` → `MINIO_SITE_REGION`;
  - `MINIO_COMPRESS_EXTENSIONS` → `MINIO_COMPRESSION_EXTENSIONS`;
  - `MINIO_SCANNER_DELAY`, `MINIO_CRAWLER_DELAY`, `MINIO_SCANNER_MAX_WAIT`,
    `MINIO_CRAWLER_MAX_WAIT`, `MINIO_SCANNER_CYCLE` → `MINIO_SCANNER_SPEED`;
  - stored `scanner delay`, `max_wait`, `cycle` → `scanner speed`.
- The code that only looked as if it read them is removed:
  - `LookupSite` (`internal/config/config.go`): `env.Get(EnvRegionName, "")`,
    whose result was dropped;
  - `compress.LookupConfig`: the `MINIO_COMPRESS_EXTENSIONS` branch, which
    parsed the new variable's value again, not its own;
  - `scanner.LookupConfig`: `lookupDeprecatedScannerConfig`, whose
    values the `speed` switch right after it always overwrote.

## Why

Each setting is accepted and does nothing, so an operator believes it is
active (reevaluation of 2026-12-17, P2 #26). Measured: aursu.20 with
`MINIO_REGION_NAME=eu-west-9` reports a new bucket's location as
`us-east-1`; on `master`, stored `delay=5 max_wait=3s cycle=10m` give the
`speed=default` pace (2, 1s, 1m). The removed branches could still fail a
configuration for a setting without effect: on `master`, an invalid
`MINIO_SCANNER_DELAY` failed the scanner configuration, and
`MINIO_COMPRESS_EXTENSIONS` with no stored extensions failed compression
("extension/mime-type cannot be empty").

`cycle` is in the list though the plan names `delay` and `max_wait`: it
is deprecated with them and overwritten the same way.

## Alternatives rejected

- **Honour the old names (the aursu.17 plan):** Alexander's decision of
  2026-12-22.
- **Refuse to start:** a setting without effect is no reason to stop a
  server that ran with it.
- **Keep the dead parsing, add only the warning:** the server would warn
  "no effect" and still fail a configuration on such a value.
- **Warn on every configuration reload:** the plan says at start; the
  start banner is where the other start warnings are.

## Limits

- `mc admin config set scanner delay=…` is still accepted (the keys stay
  valid so stored configurations load); the warning comes at the next
  start.
- The other legacy compression variables (`MINIO_COMPRESS_ENABLE`,
  `MINIO_COMPRESS_MIMETYPES`, `MINIO_COMPRESS_MIME_TYPES`,
  `MINIO_COMPRESS_ALLOW_ENCRYPTION`) and `MINIO_REGION` are still read;
  they are not in the list.

## Tests

- `cmd/config-ignored-settings_test.go`, `TestIgnoredSettingsWarnings`:
  nothing set, no warning; three variables and stored `delay`, their four
  warnings in order.
- `internal/config/scanner/scanner-deprecated_test.go`,
  `TestLookupConfigIgnoresDeprecated`: stored values keep the default
  pace; an invalid `MINIO_SCANNER_DELAY` or `MINIO_CRAWLER_MAX_WAIT` does
  not fail it. On `master` (`62e8c38fa`) the two invalid cases fail.
- `internal/config/compress/compress-legacy-extensions_test.go`,
  `TestLookupConfigIgnoresLegacyExtensions`: stored extensions kept;
  none stored, no error. On `master` the second case fails.
- Mutations, caught: one variable dropped from the list; stored scanner
  keys not checked.
- Live (home repo
  `workspace/minio-fork/tools/s8-aursu21/ignored-settings-warnings.sh`,
  logs `ignored-settings-warnings-{aursu20,branch}.log`): five variables
  set, `scanner delay=5 max_wait=3s` stored, restart. aursu.20: no
  warning. Branch: five warnings at the first start; seven after the
  restart. Both report the bucket location `us-east-1`.
