# 128 — Fixes from review 07

Date: 2026-12-10. Items of an external review of #181–#184 that an
independent check confirmed. The documentation items of the same review
are in note 129.

## What

1. **`Config.ResolvedTargets`** (`internal/config/config.go`, notes 121,
   127):
   - resolves the comment as `ResolveConfigParam` does:
     `MINIO_<SUBSYS>_COMMENT[_<TARGET>]` over the stored comment, also for a
     target named only by the environment. Before, the comment was copied
     as stored, so the environment's comment was lost, and the result read
     differently with the environment on and off. The function promises the
     opposite. A target with no comment in the environment or the store gets
     none.
   - refuses a subsystem whose defaults are not registered
     (`unknown subsystem`), as `GetResolvedConfigParams` does. For a
     single-target subsystem `GetAvailableTargets` does not look at the
     defaults, and the result was the stored keys, unresolved, with no
     error.

   Both are latent today: the only caller (`IAMSys.Init`) passes
   `identity_openid`, whose defaults are registered, and OpenID does not
   read the comment.
2. **Version flags** (`cmd/main.go`, notes 123, 126): `-v` and `--version`
   are now ours, like `-vv`, `-vvv` and `--copyright`. The app sets
   `HideVersion` and lists `--version, -v` among `versionFlags`. The cli
   package handled them itself, before `Before` ran. So `minio -v server
   /data` printed the version and exited 0 without starting the server,
   and so did `-v -vv server …`, `-v --copyright server …` and
   `-v -vvv bogus`. Each of these went around the check that refuses `-vv`,
   `-vvv` and `--copyright` with a sub-command. Now every version flag with
   a sub-command or argument is refused with exit 1:
   "‘server’: -v, -vv, -vvv and --copyright take no sub-command or
   argument". Without one, the output is unchanged (note 123's table).
   `--version, -v` moves from after `--help` to before it in `FLAGS:`.
   `VERSION:` is still printed.
3. **Unknown sub-command** (`cmd/main.go`): the app's action calls
   `CommandNotFound` itself instead of `cli.ShowCommandHelp`. The result is
   the same for a named sub-command. For an empty one (`minio ""`, as from
   `minio "$CMD"` with `CMD` unset), `ShowCommandHelp` printed the
   sub-command help template and exited 0. It now reports
   "‘’ is not a minio sub-command" and exits 1.
4. **Comment on lock form fields** (`cmd/bucket-handlers.go`): a POST
   carrying `x-amz-object-lock-*` fields is refused (403) when the policy
   does not name them, as any form field is. When the policy names them,
   they are ignored. The comment said only "not taken". No code change.

## Why

Review 07 items 1.1, 1.2, 1.3, 1.4 and 3.1, each confirmed by an independent
check that ran the code. The test cases are those of item 3.3.

## Alternatives rejected

- **Keep `-v` with the cli package** and only document the asymmetry: the
  check of note 126 would keep a way around it. The exit code of
  `minio -v server /data` changes from 0 to 1. That command never started
  a server, so a script relying on it got the version and no server.
- **Keep `cli.VersionFlag` / `cli.VersionPrinter` set**: with `HideVersion`
  the cli package neither registers nor checks them (`app.go:161`, `:228`),
  so they would be dead settings.
- **The review's `ResolvedTargets` as "an optimisation"**: the code is
  taken, but measured it allocates slightly more for a defaults-only
  configuration (215 against 210 allocations). It is a fix, not an
  optimisation.
- **A stricter version pattern in the release workflows** (review 3.4): the
  check already refuses more than one line, and the printer writes one
  formatted line. Not taken.

## Files

- `cmd/main.go` — `HideVersion`, `--version, -v` in `versionFlags`,
  `versionAsked`, `Before` and the action.
- `cmd/version-output_test.go` — `TestVersionFlagsWithArguments`: 17 cases
  (empty sub-command, no arguments, `-v` / `--version` with arguments, the
  combinations above). It records whether `CommandNotFound` is called and
  checks that a refusal prints only itself.
- `internal/config/config.go` — `ResolvedTargets`.
- `internal/config/resolved_targets_test.go` — `TestResolvedTargetsComment`,
  `TestResolvedTargetsUnregisteredDefaults`.
- `cmd/bucket-handlers.go` — the comment.
- `cmd/post-policy-retention_test.go` — the lock fields refused (not named)
  and ignored (named: the bucket's retention, no legal hold), and a lock
  bucket without a default retention (POST and fan-out, no retention).

## Tests

On a Linux build host with `golang:1.27.4`:

- `go test -race ./internal/config/...`: ok. `cmd` tests matching
  `OpenID|IAMInit|LookupRoles|ConfigClone|PostPolicy|Version` with `-race`:
  ok.
- Mutations, each caught:
  - the comment not resolved;
  - the defaults check removed;
  - `Before` without `-v`;
  - `ShowCommandHelp` back in the action;
  - `HideVersion` removed (the cli package prints its own version).
- The built binary:
  - `-v`, `--version`, `-vv`, `-vvv`, `--copyright` and `-v --copyright`
    print as before, exit 0;
  - the nine refused combinations exit 1;
  - `minio ""`, `bogus` and `servr /data` exit 1 through `CommandNotFound`;
  - the help shows `--version, -v` and `VERSION:`.
- `go vet`; golangci-lint v2.15.0 on `./cmd/...` and `./internal/config/...`:
  0 issues.
