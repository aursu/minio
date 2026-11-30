# Pull Request Guidelines (`aursu/minio`)

These guidelines keep commits and reviews clear and maintainable in the [`aursu/minio`](https://github.com/aursu/minio) fork. See also [`CONTRIBUTING.md`](CONTRIBUTING.md) and [`CLAUDE.md`](CLAUDE.md).

## Why Pull Requests?

Pull Requests (PRs) drive quality in this repository by:
- Enabling peer review and automated verification before merging to `master`.
- Documenting why changes were made for future upgrades and audits.
- Preserving a clean, traceable history alongside upstream tags.

## Crafting a Quality PR

A strong PR:
- Delivers one small, focused, reviewable change (bug fix, security patch, dependency update, or feature).
- Has a clear title (for example, `cmd: validate BlockSize bounds in FileInfo.IsValid`) and fills out [`.github/PULL_REQUEST_TEMPLATE.md`](.github/PULL_REQUEST_TEMPLATE.md).
- Separates mechanical edits (vendored files, generated assets, `go.sum` updates where practical) into dedicated commits so diffs stay readable.
- Preserves upstream commit attribution (`git cherry-pick -x`) when backporting or porting fixes.
- Adheres to Go and repository coding conventions, includes regression tests, and keeps upstream `docs/` untouched.

## Submitting PRs

1. **Base Branch & Title**:
   - Target `aursu/minio:master` (never upstream `minio/minio`).
   - Use a concise title summarizing the subsystem and change.
   - Mark work-in-progress PRs as GitHub Draft PRs or prefix with `[WIP]`.

2. **Commits & Notes**:
   - Explain *what* changed and *why* in commit messages.
   - Tidy messy work-in-progress commits (`git rebase -i master`) before review, while keeping logical commits distinct.
   - Include a brief note in `fork/notes/` for code changes covering alternatives considered and verification scope.
   - Merge PRs using a merge commit or rebase — do **not** squash.

3. **Testing & Verification**:
   - Include unit or regression tests for bug fixes and new behavior (for security fixes, show a test that fails without the fix).
   - Run `make verifiers`, `make build`, and relevant `go test` / `make test` checks, and document what actually ran in the PR description.
   - Never commit secrets, keys, client secrets, or production credentials.

## Reviewing PRs

Reviewers check:
1. **Scope & Provenance**: Is the PR focused on one unit, correctly targeting `aursu/minio:master`, with source/cherry-pick attribution clearly noted?
2. **Correctness & Edge Cases**: Are error paths, concurrency, bounds, and backward compatibility handled cleanly?
3. **Tests & Verification**: Do new regression tests cover the change, and are reported test results reproducible?
4. **Code Style**: Does the change follow existing codebase conventions, Go idioms, and English-only documentation/comments?

## Resources

- [Contribution Guide](CONTRIBUTING.md)
- [Fork Orientation & Conventions](CLAUDE.md)
- [Effective Commit Messages](https://mislav.net/2014/02/hidden-documentation/)
- [GitHub PR Tips](https://github.blog/developer-skills/github/how-to-write-the-perfect-pull-request/)
