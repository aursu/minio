# MinIO Contribution Guide (`aursu/minio`)

Contributions to the [`aursu/minio`](https://github.com/aursu/minio) fork are welcome. Please read this guide and [`CLAUDE.md`](CLAUDE.md) before opening a pull request.

## Development Workflow

All changes reach `aursu/minio:master` through pull requests from short-lived branches.

### 1. Fork and Clone `aursu/minio`

Fork [`aursu/minio`](https://github.com/aursu/minio) to your GitHub account, then clone your fork and add `upstream` pointing to `aursu/minio`:

```sh
git clone https://github.com/<your-username>/minio.git
cd minio
git remote add upstream https://github.com/aursu/minio.git
git fetch upstream
```

> [!IMPORTANT]
> Make sure your PR base repository is `aursu/minio:master`, **not** `minio/minio`. Also do not run `go install github.com/minio/minio@latest`, as `go.mod` retains the upstream module path.

### 2. Create a Short-Lived Feature Branch

Branch from `master` before making changes:

```sh
git checkout -b my-feature master
```

### 3. Build and Test Changes

Check the Go toolchain requirement in [`go.mod`](go.mod) (`go 1.26.0`, toolchain `go1.27.5`), or build in Docker via [`Dockerfile.release`](Dockerfile.release).

- Add unit/regression tests covering new behavior or bug fixes.
- Run `make verifiers`, `make test`, and `make build` (or `CGO_ENABLED=0 go build -tags kqueue -trimpath -o minio .`).
- Keep changes in one small, reviewable unit per PR.
- Add a concise development note in [`fork/notes/`](fork/notes) for code changes (what, why, and why not the alternative).
- Leave upstream `docs/` untouched unless explicitly intended, so diffs against upstream remain clean.
- Write all repository docs, commit messages, notes, and code comments in English.

If you have questions, open a discussion or issue at [GitHub Issues](https://github.com/aursu/minio/issues).

### 4. Commit and Push

When cherry-picking upstream commits, use `git cherry-pick -x`. Write clear commit messages explaining **what** changed and **why** (see [How to Write a Git Commit Message](https://cbea.ms/git-commit/)).

```sh
git commit -am 'subsystem: concise description'
git push origin my-feature
```

### 5. Create a Pull Request

Open a pull request targeting `aursu/minio:master` using [`.github/PULL_REQUEST_TEMPLATE.md`](.github/PULL_REQUEST_TEMPLATE.md) (see [Creating a pull request](https://docs.github.com/en/pull-requests/how-tos/create-pull-requests/creating-a-pull-request)).
PRs are merged via merge commit or rebase — **never squash**, so commit provenance and `-x` cherry-pick trailers are preserved.

## FAQs

### How does MinIO manage dependencies?

MinIO uses `go mod` (`go.mod` / `go.sum`).

- Add or upgrade a dependency: `go get foo/bar@version`
- Remove unused dependencies: edit imports and run `go mod tidy`
- Check known vulnerabilities: run `govulncheck ./...`

### What are the coding guidelines?

Follow standard Go style and [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments), plus MinIO's existing error-handling and style conventions enforced by `make verifiers` and `golangci-lint`.
