# 143 — ServerInfo and the debug print show variable names, not values

Date: 2026-12-12.

## What

- **ServerInfo** (`getLocalServerProperty`, `cmd/admin-server-info.go`)
  still names every `MINIO*` and `_MINIO*` variable that is set. Every
  value is now `*** EXISTS, REDACTED ***`. HealthInfo copies the same field,
  so it changes with it.
- **The debug print at start-up** (`_MINIO_SERVER_DEBUG=on`,
  `cmd/server-main.go`) writes only variable names.

## Why

Leads A083 and A464 of the AIStor release notes, rechecked on aursu.14.
`admin:ServerInfo` is in the built-in `diagnostics` policy. The old code
redacted only a fixed list (root credentials, SUBNET API key, KMS secret
key) and names containing `password` or ending in `key`. A `diagnostics`
user got, in clear:

- the auth tokens of audit and logger webhooks;
- the NATS token;
- a Postgres connection string with its password.

The debug print wrote the same values to the log, which is read by more
people than the environment: `kubectl logs`, log shipping.

The Operator passes the tenant's configuration to the server as
environment variables, so these values are there in any Operator
deployment that configures notifications or webhooks this way.

## Alternatives rejected

- **Redact by the config metadata** (the `Sensitive`/`Secret` flags of
  each sub-system's help): more code, and it still fails open for a
  variable the metadata does not describe (legacy names, `_MINIO*`
  variables, misspellings an admin set by hand). The values of the
  remaining variables (storage class, drive counts) are in `mc admin
  config get` for those who may read the configuration.
- **A longer list of suffixes** (`token`, `connection_string`, `secret`,
  …): the list the old code had was such a list, and it missed three kinds
  of secret.
- **Drop the field.** The names are still useful in a diagnostics report:
  which features are configured by environment.

## Tests

- `TestServerPropertyEnvNamesOnly`. Dummy webhook and NATS tokens, a DSN
  with a password, the root password, a storage class, a `_MINIO`
  variable and a non-MINIO variable. Every MINIO variable must be named
  with its value redacted, and the non-MINIO one must be absent. It passes
  here; with master's code six values come back in clear.
- Live: `fork/test/exploits/serverinfo-env/` (README has the table): four
  dummy secrets in `mc admin info --json` as `diag` and in the debug log
  on aursu.14, none with this change.
