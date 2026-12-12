# 131 — `minio server --check-config`

Date: 2026-12-10. For the aursu/operator check pod (#31 part 5, Operator
`.9`): before it restarts a tenant's servers all at once, the Operator runs
the new configuration through MinIO's own checks in a pod of its own. The
contract was agreed with the Operator's maintainers and approved by the
project owner the same day.

## What

`minio server --check-config <the same arguments and environment as a real
start>` reads the configuration as a start does, reports what is wrong, and
exits without starting.

- **Steps**, in `serverMain`'s order: the `*_FILE` secrets and
  `MINIO_CONFIG_ENV_FILE`; `MINIO_BROWSER`; the drive layout
  (`buildServerCtxt`: arguments with or without ellipses, `--config`,
  `MINIO_ERASURE_SET_DRIVE_COUNT`); the host:port syntax of `--address` and
  `--console-address`, each a step of its own so that a finding names its
  flag; `handleCommonArgs`; TLS and root CAs from `--certs-dir`;
  `serverHandleEnvVars`; KMS; root credentials; then every configuration
  subsystem, as the environment sets it over the defaults, the storage class
  against each pool's drives per set.

  Corrected 2026-12-12 (note 146, review 09): "KMS" was a static key only.
  KES and MinIO KMS values were not parsed. The storage class was checked
  per pool with that pool's own default, while a real start takes one
  parity from the first pool and validates it against every pool, sets of
  one or two drives included. A distributed setup's endpoint scheme against
  TLS, its API port 0, and `--ftp`/`--sftp` were not checked. Note 146
  adds all of these.
- **No side effects.** It opens no drive, binds no port, creates no
  directory, resolves no name and connects to nothing. It stops before
  `createServerEndpoints`, whose `UpdateIsLocal` retries name resolution
  forever on Kubernetes until an endpoint names the pod's own host. A check
  pod with a hostname of its own would hang there.
- **Result**: one JSON line on stdout, the last thing written, at most 1536
  bytes:

  ```json
  {"check":"config","result":"valid"}
  {"check":"config","result":"invalid","findings":[{"subsystem":"storage_class","keys":["MINIO_STORAGE_CLASS_STANDARD"],"effect":"fatal"}]}
  ```

  - `keys` holds names only: environment variables, flags (`--address`), or
    `args` for the drive arguments. Never a value, never an error text:
    error texts quote values (`Unknown value '<domain>'`, strconv errors),
    and the line ends up in a pod's status.
  - When a whole subsystem fails, `keys` lists every `MINIO_<SUBSYS>_*`
    variable that is set. For a start-up step, it lists the step's variables
    that are set, narrowed to those the step's message names (the message
    itself is never printed).
  - `effect`: `fatal` means a real start exits; `ignored` means it logs the
    error and runs without the setting.
  - Findings that do not fit are cut, and the line gets `"truncated":true`.
- **Exit codes**: 0 valid, 2 invalid, 1 the check did not run. An image
  without the flag answers "Incorrect Usage: flag provided but not defined:
  -check-config" on stdout with exit 1, so exit 1 never means invalid.

Files:

- `cmd/server-check-config.go` (new): the check. A `logger.Fatal` in a step
  becomes a finding: during the check `logger.ExitFunc` panics with a marker
  that the step recovers, and `logger.Output` goes to a buffer that is read
  only to name keys.
- `cmd/server-main.go`: the flag; `serverMain` branches to the check
  first.
- `cmd/common-main.go`, five branches taken only while the check runs:
  - `newConfigDir` and `handleCommonArgs` create no directory;
  - `handleCommonArgs` binds no free port: with no console address there is
    no console address to check, and API port 0 stays 0;
  - `serverHandleEnvVars` checks a host name in `MINIO_PUBLIC_IPS` with
    `xnet.ParseHost` instead of resolving it.
- `internal/config/identity/ldap/config.go`: `ParseConfig`, `Lookup`
  without the connection; both call `lookup(..., connect)`. It applies only
  the checks `ldap.Config.Validate` makes before it connects.
- `internal/config/notify/parse.go`, `internal/config/lambda/parse.go`:
  `ParseSubSysTargets`, the parsing of `fetchSubSysTargets` without creating
  targets.
- OpenID: `openid.LookupRoles` (note 115) already applies `LookupConfig`'s
  checks that need no provider. The identity and policy plugins and OPA get
  a transport whose dial fails with a marker error, which is then dropped.

## Measured

One bad value per subsystem, run once through `--check-config` and once as a
real start of the same binary, without network (maintainers' records,
`check-config-n131/effects-1.log`). Every result matched after one
correction: the contract had the storage class as `ignored`. It is `fatal`,
because `newErasureServerPools` reads it from the environment at every start
(`ecDrivesNoConfig`) and the start fails ("Unable to initialize backend:
Standard storage class parity 9 should be less than or equal to 2").

| Real start exits (`fatal`) | Real start runs (`ignored`) | Not a finding, and a real start runs |
|---|---|---|
| storage class (STANDARD, RRS), KMS conflict, `MINIO_BROWSER_REDIRECT_URL`, `MINIO_SERVER_URL`, `MINIO_FS_OSYNC`, `MINIO_ROOTDRIVE_THRESHOLD_SIZE`, `MINIO_BROWSER`, `MINIO_DOMAIN`, root credentials, `MINIO_KMS_AUTO_ENCRYPTION` without KMS | site, api, batch, compression, heal, scanner, etcd, OpenID (role policy and claim name both set), LDAP (bad SRV name), identity and policy plugin URLs, notify, lambda, logger and audit webhooks, subnet, callhome | an unreachable etcd, OpenID provider, LDAP server, plugin or webhook |

Also, in a read-only container with no network, as uid 1000: a 4 x 2
distributed layout with `KUBERNETES_SERVICE_HOST` set returns at once, and a
host name in `MINIO_ADDRESS` or `MINIO_PUBLIC_IPS` is not resolved.

## Not covered

- **The configuration stored on the drives** (`mc admin config set`): the
  check pod has no drives. Only the environment over the defaults is
  checked.
- **Reachability and name resolution**: an unreachable endpoint and an
  unresolvable host name are not findings. A real start resolves the host
  of `--address` and `MINIO_PUBLIC_IPS` and exits when it cannot.
- **Values the cli package parses** (`MINIO_IDLE_TIMEOUT` and the other
  flags' variables): it refuses a bad one before the command runs, with
  exit 1 ("the check did not run").
- **Layout checks after name resolution**: duplicate endpoints, the mix of
  local and remote drives, ports per host. They depend on the arguments the
  Operator generates, not on the configuration.

## Alternatives rejected

- **`validateSubSysConfig` as is** (the check behind `mc admin config set`):
  it connects to etcd, LDAP, the OpenID discovery URL, plugins and
  notification targets. A check pod would contact them, and an unreachable
  provider, which a real start tolerates, would refuse the configuration.
- **A copy of the start-up steps for the check:** two copies of the same
  validation drift apart. The check calls the start-up functions themselves,
  with five branches for side effects.
- **Splitting `serverHandleEnvVars` per variable** so that each finding
  names one key exactly: a refactor of shipped code for a better label.
  Narrowing by the names in the step's own message gets the same label in
  the cases tested.
- **Exit 1 for "invalid":** an older image exits 1 on the unknown flag, so
  the Operator could not tell "invalid" from "no check".

## Checks

On a Linux build host with `golang:1.27.4`:

- `go build ./...`, `go vet`, gofmt, golangci-lint v2.15.0, govulncheck
  v1.10.0;
- `TestCheckConfigResults` (18 cases: each `effect`, keys narrowed, from
  config.env, by flag and by variable, the distributed layout, names not
  resolved, `args`). Every case has a sentinel in the values that must not
  appear in the output or the log, and config and certs directories that
  must not be created;
- `TestCheckConfigNoConnection`: every endpoint points at a local listener,
  zero connections, result valid;
- `TestCheckConfigLineLimit`, `TestContainsName`;
- mutation check, 19 mutations, all killed (maintainers' records,
  `check-config-n131/mutate.log`). The first run left two alive (the
  directories were not created, because the default ones come from HOME at
  process start), so the tests now pass `--config-dir` and `--certs-dir`.
