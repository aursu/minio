# 68 — Upstream issue housekeeping workflows removed

Date: 2026-11-30.

## What

Removed `.github/workflows/lock.yml` ("Lock Threads") and
`.github/workflows/issues.yaml` ("Issue Workflow"). Report 04 is corrected
in place (marked).

## Why

- **`lock.yml`** runs `dessant/lock-threads@v3` daily to lock issues and
  pull requests inactive for 365 days. In the fork it failed on every run,
  all 11 since scheduled runs started on 2026-11-20:
  `"github-token" length must be less than or equal to 100 characters long`.
  v3 validates its input against a 100-character limit, and the
  `GITHUB_TOKEN` GitHub issues now is longer. v3 also targets Node 20,
  which the runners replace with Node 24, with a warning. actionlint had
  already flagged the action as too old (note 15).
- **`issues.yaml`** adds every newly opened issue to upstream's project
  `orgs/miniohq/projects/2` with `secrets.BOT_PAT`. The fork has neither the
  project nor the secret.
- Both serve an issue tracker. aursu/minio has issues disabled
  (`has_issues: false`): `issues.yaml` cannot trigger, and `lock.yml` would
  only lock the fork's own merged pull requests a year later, which nobody
  needs.

Report 04 planned to disable both in the Actions UI without file changes.
That was not done. Removing the files is preferred anyway: a workflow
disabled only in the UI stays in the tree, looks active to anyone reading
it, and the setting is easy to forget at the next upstream merge.

## Alternatives rejected

- **Upgrade to a current `dessant/lock-threads`**: fixes the failure, but
  keeps a job that has nothing to do in a repository without issues.
- **Disable in the Actions UI** (report 04's plan): see above.

`mint.yml` (needs a self-hosted `mint` runner) is not touched here: it was
disabled in the UI on 2026-11-19 (report 05) and is a test workflow, not
housekeeping.

## Tests

- `grep` over the tree: no other workflow, script or document depends on
  the two files; notes 15 and report 04 mention them as records.
- No CI run: the change removes two workflows that do not run on pull
  requests and touches no code (`[skip ci]`). The next scheduled midnight
  run of `lock.yml` no longer appears after the merge.
