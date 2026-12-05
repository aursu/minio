# 82 — SFTP and FTP login limits for built-in accounts (`identity_builtin`)

Date: 2026-12-01.

Security item 2, option A. Note 30 limited password guessing for LDAP
logins (CVE-2026-33419). The SFTP and FTP servers also check the secrets
of the accounts MinIO keeps itself (built-in IDP users, service accounts,
the root user), and nothing limited how often. This change gives them the
same limits, configured in a new subsystem, `identity_builtin`. aursu.8
waits for it. 2026-12-03: released in aursu.8 (#124, report 13).

## Why

On `aursu.7`, 5 wrong passwords in a row and then the right one, over SFTP
or over FTP, from one address: the right one logs in. Nothing stops a
guesser but the network. The root user logs in this way too:
`IAMSys.CheckKey` returns it by its access key.

Paths that compared a built-in secret without a limit:

- SFTP, `authenticateSSHConnection`: the internal path (`user=svc`, and
  the fallback after LDAP for a user without a suffix);
- SFTP, `processLDAPAuthentication`: the service-account branch (also
  reached with `user=ldap`);
- FTP, `CheckPasswd`: the service-account branch (LDAP on) and the
  built-in user branch (LDAP off).

## Design (agreed with Alexander, 2026-12-01)

All "Recommended, accepted".

- **The limiter of note 30, shared.** It moves from the LDAP package to
  `internal/loginlimit`, unchanged: key = account + client address, wait
  `login_backoff` doubling by `login_backoff_factor`, lockout after
  `login_max_failures` for `login_lockout`, plus the address limit and the
  account limit of PRs 6 and 7. A refused login looks like a wrong
  password; the start of a lockout is logged once.
- **A new subsystem, `identity_builtin`,** with the same eight keys and
  defaults as `identity_ldap`, so that an administrator learns one set.
  - The name: "builtin" is the term clients see (admin API
    `/idp/builtin/policy/…`, mc "builtin users", `docs/ftp/README.md`
    "Built-in IDP users"); "internal IDP" appears only in code comments.
  - Dynamic: `mc admin config set` applies at once. Changed limits start
    afresh, as a change of `identity_ldap` does; the same limits applied
    again keep the state.
  - `login_failure_delay` stays LDAP-only: it hides by timing whether an
    LDAP user exists. Built-in accounts are not given such a floor here;
    their lookup can tell by timing too, see "Found, not changed".
- **Every built-in account counts,** the root user included. The lockout
  is on SFTP and FTP only; S3 and the Console are untouched.
- **All three limits** (account + address, address across accounts,
  account across addresses).
- **The account is the access key; the address is the connection peer**
  (`remoteHost`), as for LDAP over SFTP and FTP.

## What

1. **`internal/loginlimit`** (moved from `internal/config/identity/ldap`):
   - `limiter.go`, `limiter_test.go`: `git mv`; the API is exported
     (`Limits`, `Limiter`, `New`, `Attempt`, `Failed`, `Succeeded`);
     comments no longer say LDAP. No change of behaviour.
   - `config.go`: the keys (`Key*`), `DefaultKVS`, `Help`, `Parse`,
     `ParseDuration`; `config_test.go` (4 tests).
2. **`identity_ldap`** uses them: its `Login*` constants alias the shared
   keys, its `DefaultKVS` and `Help` splice in the shared ones at the same
   place, `lookupLoginLimits` keeps only `login_failure_delay`.
3. **`identity_builtin`:**
   - `internal/config/config.go`: `IdentityBuiltinSubSys`. madmin-go's
     `SubSystems` is the set of valid names, and does not have it, so
     `config.SubSystems` becomes a new set, madmin-go's plus this one;
     madmin-go's set stays as it is. Also added to `SubSystemsDynamic`,
     `SubSystemsSingleTargets` and `resolvableSubsystems` (so that
     `ResolveConfigParam` reads `MINIO_IDENTITY_BUILTIN_<KEY>`). mc does not check subsystem names, so it
     needs no change.
   - `internal/config/identity/builtin`: `DefaultKVS`, `Help`, `Lookup`
     (environment, then the stored value, then the default; an empty
     value has the default).
   - `cmd/config-current.go`: defaults, help, validation, dynamic apply.
     `gofmt` realigned two map literals there (whitespace only).
   - Configurations stored before this change get the defaults:
     `Config.Merge` starts from `New()`.
4. **`cmd/builtin-login-limits.go`:** `globalBuiltinLoginLimiter`, which
   starts with the defaults, so that no login is unlimited before the
   configuration applies; `checkBuiltinSecret`, the one place that compares
   a built-in secret, inside `Limiter.Check` (see "Second review").
5. **SFTP and FTP** call `checkBuiltinSecret` on every path listed above.
   Two SFTP details:
   - **Public keys do not count.** Without a trusted CA, the internal path
     compared the secret with a nil password, which always fails. Clients
     offer their keys before a password, so counting them would lock out
     a client with a few keys in `~/.ssh`. A nil password now fails before
     the limiter.
   - **No double count.** With LDAP on, a user without a suffix whose name
     is a service account had its secret checked on the LDAP path and,
     after a refusal, again on the internal path: one wrong password would
     count twice. A refusal there is now final
     (`errSFTPServiceAccountRefused`, which wraps `errAuthentication`).
     The outcome of a login does not change: both paths compared the same
     secret of the same access key.
6. **Docs:** `docs/ftp/README.md` "Login limits for built-in accounts";
   a cross-link in `docs/sts/ldap.md`.

## Client-visible change (for the release notes)

- **New subsystem `identity_builtin`:** SFTP and FTP logins of built-in
  users, service accounts and the root user are limited per account and
  client address, with the defaults of `identity_ldap`: 10 failures in a
  row lock the account out for that address for 15 minutes.
- **During a wait or a lockout, even the right password is refused,**
  with the usual authentication failure.
- **Turn it off** with `login_max_failures=0 login_max_accounts_per_address=0
  login_max_failures_per_account=0`.
- **`identity_ldap` and `identity_builtin`:** `login_backoff_factor`
  refuses NaN, and a very large factor caps the wait at `login_lockout`
  instead of turning the lockout off.
- **LDAP parallel logins** of one account from one address could be
  refused while another was being checked; fixed in the same release by
  note 83 (the LDAP login queue). Built-in accounts were never affected
  (`Limiter.Check`).
- **Downgrade note:** a configuration exported from this release
  (`mc admin config export`) has an `identity_builtin` line; aursu.7 and
  upstream refuse to import it ("unknown sub-system") until that line is
  removed. A stored configuration downgrades without this: the server
  skips subsystems it does not know.
- **Upgrade note: SFTP and FTP behind a load balancer or NAT.** The
  client address is the TCP peer (no PROXY protocol). Behind source NAT
  all clients share one address, and failures on 10 accounts lock out
  every account, root included, for 15 minutes. Keep the client address
  (`externalTrafficPolicy: Local`, transparent proxying) or set
  `login_max_accounts_per_address=0`. LDAP logins over SFTP and FTP have
  behaved so since aursu.2.

## Alternatives rejected

- **Reuse the `identity_ldap` values for built-in accounts.** The limits
  would depend on an unrelated subsystem, and be undefined with LDAP off.
- **`--sftp`/`--ftp` flags.** Two sets for one rule, and a restart for
  every change.
- **A subsystem `login` with short keys** (`max_failures`). Shorter, but a
  second vocabulary next to `identity_ldap`'s, and vague for the later
  limits of S3, STS and the Console.
- **Leave the root user out.** It is the most valuable account to guess;
  the lockout does not reach S3, where it administers.
- **Share the state between the servers of a cluster.** As in note 30:
  each server counts on its own, so N servers allow up to N times the
  tries when connections are spread. Broadcasting the start of a lockout
  to the peers is possible, for LDAP and built-in accounts together, as
  separate work. **Done in note 92, sharing every failure instead: a
  lockout broadcast does not help when a load balancer spreads the
  tries.**

## Tests (media-gw, golang:1.27.4, `-tags kqueue,dev`)

- **Unit:** `internal/loginlimit` (19 limiter tests moved, 4 config tests),
  `internal/config/identity/builtin` (3: defaults, stored value and
  environment, invalid key and value), cmd `TestBuiltinLoginLimiterSet`
  and `TestCheckBuiltinSecret`. `-race` on the config packages.
- **`identity_ldap` unchanged:** a JSON dump of `ldap.DefaultKVS` and
  `ldap.Help` is byte-identical on master and on the branch (a one-off
  test, not committed).
- **Integration: `TestIAMBuiltinLoginLimits`** (all four server types,
  with `quay.io/minio/openldap` for the LDAP part; the etcd variants are
  left to CI; also under `-race`). Its name starts with `TestIAM` because
  the IAM integration workflow, the one CI job with an LDAP server, runs
  only `TestIAM*` (`make test-iam`): the LDAP part of
  `TestSFTPAuthentication` never runs in CI. The limits are set through
  the admin API without a restart.
  - `SFTPBuiltinLoginLimits`: 3 wrong passwords lock the account out for
    one address, the right password is refused there alike and accepted
    from another; 5 public-key attempts leave the password login open.
  - `FTPBuiltinLoginLimits`: the same over FTP with LDAP off.
  - `SFTPServiceAccountLoginLimitsWithLDAP`: 2 wrong passwords of an LDAP
    user's service account, then the right one, under a limit of 3.
  - `FTPServiceAccountLoginLimitsWithLDAP`: an LDAP user's service account
    over FTP, locked out for one address only.
  - Five mutations each fail their test: a limiter that never refuses
    ("right password during the lockout was not refused alike"); counting
    public keys ("right password after public key attempts was
    refused"); checking a service account twice ("right password after
    two failures was refused"); FTP without the limiter, and its
    service-account branch alone without it ("right password during the
    lockout was accepted").
- **Existing:** `TestSFTPAuthentication` (with LDAP), `TestServerConfig`,
  `TestServerConfigFile`, the config serialization tests,
  `TestFTPOpenObjectAt`.
- **Lint and build:** golangci-lint v2.15.0 reports 0 issues; `go build
  ./...` and `go vet` pass.
- **Live:** `aursu.7` and the same image with the branch binary,
  real `curl` clients over SFTP and FTP from two fixed addresses; on the
  branch `identity_builtin login_backoff=0s login_max_failures=3
  login_lockout=10m`, set with `mc admin config set` (applied without a
  restart; `aursu.7` answers "unknown sub-system").

  | step | `aursu.7` | this branch |
  |---|---|---|
  | A: 5 wrong SFTP passwords, then the right one | **logged in** | refused (curl 67), alike |
  | B: the right SFTP password | logged in | logged in |
  | A: 5 wrong FTP passwords, then the right one | **logged in** | refused (curl 67), alike |
  | B: the right FTP password | logged in | logged in |
  | lockouts in the server log | — | 2 |

  Setting the three `login_max_*` keys to 0 then let A log in at once.

## Review fixes (2026-12-01)

A review of the PR found two bugs in the limiter of note 30, now shared;
both affect `identity_ldap` too, since `aursu.2`:

- **`login_backoff_factor=NaN` was accepted.** `strconv.ParseFloat`
  parses `NaN` without an error, and `NaN < 1` is false. `Parse` now
  refuses it (`TestParseInvalid`: `NaN`, `nan`, `+Inf`, `-Inf`).
- **A huge factor ended every wait.** `waitAfter` converted the float
  wait to a `Duration` before capping it at `login_lockout`; beyond the
  int64 range (factor `1e10` with `login_backoff=1s`) the conversion
  gives `math.MinInt64` on amd64, so the next attempt saw the state as
  expired, and `login_max_failures` never locked anything out. The cap is
  now taken on the float (NaN included). `TestLoginLimiterWaitOverflow`
  (factors `1e10`, `1e308`, NaN): before the fix the wait after failure 2
  was `-2562047h47m16.854775808s`.
- The help of `login_max_failures` said "0 turns the login limits off";
  since the address and account limits it turns off only its own limit.
  The text of `identity_ldap` changes with it (and `docs/sts/ldap.md`).
- **FTP had no automated test.** An `ftp.Context` with a client address
  cannot be built outside the FTP server (`ftp.Session.conn` is
  unexported), so `CheckPasswd` now hands the address to
  `checkFTPPassword(username, password, clientAddr)`, which the tests call;
  `CheckPasswd` behaves as before. The integration tests moved from
  `TestSFTPAuthentication` to `TestIAMBuiltinLoginLimits`, with two FTP
  tests (see Tests).
- Not taken: writing the SFTP public-key check as
  `key != nil || pass == nil`. It is equivalent, and the current form
  mirrors the trusted-CA check just above it.

## Second review (2026-12-01)

A second review, checked against the code:

- **Parallel logins with the right password were refused.** `Attempt`
  reserves the wait at once (note 30), so that a parallel burst cannot
  reach the check before the first failure counts; it refuses the
  parallel logins of an honest client just the same until `Succeeded`.
  Measured with 8 simultaneous logins of one account from one address:
  4.15 % refused with an in-memory compare (built-in accounts), 87.5 %
  with a 2 ms bind (LDAP, so since `aursu.2`). SFTP clients such as
  rclone, lftp and sshfs open several connections at once.
  - **Built-in accounts (this PR):** `Limiter.Check(account, addr,
    verify)` runs the limits, the comparison and its result as one step
    under the limiter's lock; the comparison takes well under a
    microsecond. `TestLoginLimiterCheckConcurrent`: 0 of 16000 parallel
    right-password logins refused (723 with the old sequence), and a
    parallel burst of 8 wrong passwords reaches the comparison once.
  - **LDAP: fixed separately, in the same release (note 83).** A bind is
    a network call and cannot run under the lock. Note 83 queues the
    attempts of one account and address: a waiting attempt gets the result
    of the one in flight, so the limits of note 30 stay as they are.
- `user=ldap` returned the new `errSFTPServiceAccountRefused` for a
  refused service account; it returns `errAuthentication` again, as
  before this change (the text reaches the server log).
- The lockout log line names the protocol: `SFTP login limits: …` or
  `FTP login limits: …`.
- The tests reset the subsystem with `DelConfigKV` (`mc admin config
  reset`) and check that the defaults apply again; `comment=` is tested as
  a valid key.
- Not taken: passing `DefaultKVS` to `CheckValidKeys` (the method's second
  argument is the deprecated keys; it already allows `comment` and checks
  the environment); an `enable` key (the three `login_max_*` keys turn the
  limits off, as documented); the claimed FTP gaps (both secret
  comparisons in `checkFTPPassword` go through the limiter, the root user
  included via `GetUser`, which is `CheckKey`).

## Third and fourth reviews (2026-12-02)

Checked against the code; two points were real.

- **An invalid `MINIO_IDENTITY_BUILTIN_*` value stopped the other dynamic
  subsystems at startup.** `applyDynamicConfig` walks
  `SubSystemsDynamic` in map order and returns at the first error, and
  `globalAPIConfig.init` runs only inside that walk: an error of
  `identity_builtin` could leave `api` (request limits, CORS,
  `trusted_proxies`) and others unapplied. `identity_builtin` then logged
  the error and kept the limits in force; the seventh review showed the
  cost of that (below), and the walk itself is fixed there.
- **`TearDownSuite` was skipped** when a test skipped or failed: without
  an LDAP server (every plain `go test ./cmd`) `c.Skipf` left the test
  servers running until the process ended. `defer suite.TearDownSuite(c)`
  right after `SetUpSuite`, in `TestIAMBuiltinLoginLimits` and in
  `TestSFTPAuthentication`, whose pattern it copied (the etcd variants
  skip inside `SetUpSuite` before a server starts).
- Verified, no change: `mc admin config export` and `import` carry
  `identity_builtin` (with `comment`) and apply it after the restart a
  full import asks for, like any subsystem; SFTP and FTP listen on TCP
  only (`minio/pkg/sftp`, `goftp`), so the client address is always an
  IP.
- Not taken: building no state in `Check` for a successful login (well
  under a microsecond, against milliseconds of SSH handshake); the reset
  check depending on `MINIO_IDENTITY_BUILTIN_*` in a developer's shell
  (the limit tests themselves would fail with such variables too).

## Fifth and sixth reviews (2026-12-02)

- **Fifth: building no state in `Check` because a sweep would run on
  honest logins.** Not taken. `sweepLocked` returns at once unless the
  maps have doubled since the last sweep. Measured with an attack and an
  honest `Check` every 10 attacker attempts: 32 768 attempts, 7 sweeps
  (longest 7 ms); about 1 million, 10 sweeps (longest 89 ms, 155 ms in
  all); none triggered by an honest login. Not building the state moves
  the same sweeps to other callers. `failedLocked` without a sweep is a
  gap only for that refactor: today it always follows `attemptLocked`.
  The fifth review's other points: `validateConfig` runs in admin
  handlers only, so an invalid variable never blocks startup, and a full
  import refuses it loudly; `api` with an invalid variable logs and goes
  on as well.
- **Sixth: the time was read before the lock** (`Attempt`, `Check`,
  `Failed`): a caller could record an earlier time after a later one,
  so with `login_backoff=0s` an attempt beside a failure could be
  refused, and account failures could be stored out of order. Read under
  the lock now.
- **Sixth: SFTP and FTP behind a load balancer or NAT** share one client
  address: documented in `docs/ftp/README.md` and in the release notes.
- **Sixth: the limiter kept its state across the test servers of one
  run** (`set` keeps it for the same limits, as it must): `-count=3` of
  `TestSFTPAuthentication` failed, 10 accounts having failed from the
  mock's empty address. `UnstartedTestServer` now starts each server with
  a fresh limiter; the review's place, `resetTestGlobals`, runs once per
  process. `-count=3` passes.
- **Sixth: "an environment override hid an unparsable stored value": not
  real.** Taken at first (`builtin.CheckStored`, `6032059c8`) on the
  evidence that `Lookup` with the environment on resolves the variable
  first. But `validateConfig` turns the environment off
  (`env.SetEnvOff`; `env.Get` then returns the default), so validation
  always sees the stored values and refuses an unparsable one. The check
  was redundant and was removed with the seventh review's commit.
- **Sixth: `0s` in a lockout window turns that limit off in effect.**
  The help and the docs say so now. Not refused: `identity_ldap` has
  accepted `0s` since note 30, and refusing it would stop an LDAP
  configuration with it from loading after an upgrade.
- Also from the sixth: `Check` on a disabled and a nil limiter is tested;
  the LDAP service-account test offers 5 public keys first (they pass
  the LDAP path and count nowhere). Not taken: reading `value(key)` once
  in `Parse` (cosmetic).

## Seventh review (2026-12-02)

It read `13d330050`; three of its points were already fixed in
`6032059c8` (the test state across servers, the time under the lock,
`Check` on a nil limiter).

- **`config set` answered "applied" while the limits stayed.**
  Validation runs with the environment off, applying with it on: with an
  invalid `MINIO_IDENTITY_BUILTIN_*` value, `13d330050` logged the error,
  kept the old limits, and still let `mc admin config set` answer
  `ConfigAppliedTrue`; a peer's reload reported nothing either, so
  servers could differ silently. Fixed at the root:
  `applyDynamicConfig` applies every dynamic subsystem and returns the
  errors joined (`errors.Join`), and `identity_builtin` returns its error
  again. Startup no longer depends on the map order (it logs the joined
  error), and the admin call and the peer reload report it.
  `TestApplyBuiltinLoginLimitsInvalidEnv`: the error is returned, the
  limits stay, and `api` (`MINIO_API_CLUSTER_DEADLINE`) is applied in 20
  walks; with the old stop-at-first-error loop it fails ("api was not
  applied after the identity_builtin error"). This also fixes, for every
  dynamic subsystem, what the third review found.
- **The LDAP-path check was not covered by a test:** without a suffix
  the internal fallback counts the failures anyway.
  `SFTPServiceAccountLDAPSuffixLoginLimits` logs in as `<key>=ldap`, which
  has no fallback, and requires exactly `errAuthentication` (the internal
  `errSFTPServiceAccountRefused` wraps it, so `errors.Is` cannot tell).
  Two mutations fail it: the LDAP path without the limiter (no lockout),
  and `=ldap` returning the internal error.
- **Root and a built-in user without `=svc`** are tested
  (`SFTPRootAndPlainUserLoginLimits`).
- **Note fixes:** a built-in lookup can tell by timing (see below); the
  `resolvableSubsystems` wording; a downgrade note for exported
  configurations (release notes).
- Not taken: refusing `0s` windows (see the sixth review); reading
  `value(key)` once in `Parse` (cosmetic).

## Found, not changed

- **Built-in account lookups can tell unknown accounts by timing:**
  `IAMSys.CheckKey` reads the storage (`LoadUser`) when an access key is
  not in memory, so a miss takes longer than a cached hit. As before this
  change; the limits do not count unknown accounts, so they neither add
  nor hide this.
- **With LDAP on, built-in users cannot log in over FTP:** `CheckPasswd`
  then tries a service account and LDAP only, where SFTP falls back to
  built-in users. As before this change.
- **FTP with LDAP off does not refuse temporary (STS) credentials;** SFTP
  does (`ui.Credentials.IsTemp()`), and `docs/ftp/README.md` says
  rotating credentials may not log in. Outside this change; for a
  separate one. Refuse them there before `checkBuiltinSecret`, as
  SFTP does, so that they never count against the limits. **Fixed in
  note 88.**

## Coverage (2026-12-03)

Measured on `master` `23f87f19e` with `-coverpkg` over `cmd`,
`internal/loginlimit`, `internal/config` and the identity packages,
OpenLDAP present, against every non-test line this change added: 209 of
214 statement lines covered. Two tests close three of the five:

- `BuiltinLoginLimitsInvalidValue`: `mc admin config set` refuses invalid
  `identity_builtin` values (not a number, not a duration, NaN, an unknown
  key), the limits in force stay, and the value is not stored. Without the
  `identity_builtin` case in `validateSubSysConfig` the request still
  fails, at apply time, but `login_max_failures=abc` is stored: the test
  checks the stored configuration for that reason.
- `FTPLDAPUserLogin`: an LDAP user logs in over FTP with the right
  password and gets the LDAP login failure with a wrong one (the
  `LDAPConfig.Bind` call this change gave the client address).

Now 212 of 214. Left: the `CheckPasswd` wrapper (two lines), which only a
live FTP server reaches; its body is `checkFTPPassword`, covered.
`internal/loginlimit` is at 97.6 %: `Failed` without `Attempt` and two
lockouts starting in one failure are not reached.
