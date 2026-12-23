# 225 — minio-pkg v3.1.3-aursu.4 and the console's master

Date: 2026-12-23. aursu.20 S10 (D47 #11, D60; C6 for the console).

## What

`go.mod` moves two `replace` pins; no server code changes.

- **minio-pkg `v3.1.3-aursu.2` → `v3.1.3-aursu.4`** (aursu/minio-pkg, branch
  `aursu/v3.1.3`). This brings in three changes, each with its own note
  there:
  - note 03 (`aursu.3`): `env.LookupEnv` fetches a value from a server
    only for `env://` and `env+tls://`. A value that merely starts with
    `env` (`MINIO_ROOT_USER=envuser`) is no longer dropped.
  - note 04 (`aursu.4`): `admin:ForceUnlock` and `admin:InspectData` are
    known admin actions, so a policy can grant them. The server already
    checks them in `ForceUnlockHandler` and `InspectDataHandler`.
    Backport of upstream minio/pkg `3af2f0f` (#222) and `1ec730d` (#158).
  - note 05 (`aursu.4`): an `s3:versionid` condition is compared in
    canonical UUID form on both sides. The canonical form is lower case,
    with no braces and no surrounding spaces.
- **Console `941bb7f6c314` (2026-12-18) → `8e3e663ab9d0`**, the head of
  aursu/console `master`. It brings in console PRs #45–#50:
  - OpenID session renewal (console note 32);
  - logout revokes the session's STS credentials (note 33);
  - SSO state that expires and is bound to the browser (note 34);
  - mc aursu.10;
  - documentation links and the AGPLv3 License screen (C6, note 36);
  - parse5 8 (note 37).
- `cmd/console-security_test.go`: `GetRandomStateWithHMAC` now takes a
  nonce and a time (console note 34). The test passes them; what it checks
  is unchanged.

## Why

- **D47 #11** (Karl's second docs audit): no policy could grant
  `admin:ForceUnlock` or `admin:InspectData`. `mc admin policy create`
  refused the document with "Resource must not be empty", because
  minio-pkg took an unknown `admin:` action for an S3 action. Only root
  could force-unlock or inspect.
- **D60** (S23 item 9): a policy written with an upper-case or braced
  version ID never matched, because the server names versions in lower
  case. The user saw AccessDenied with no hint why.
- **C6**: the console must reach the server release that ships it; the
  plan moves the pin here.

## Alternatives rejected

- **A server-side mapping of the two admin actions** (or rewriting the
  version ID when a policy is stored): the parser and the condition
  engine are minio-pkg's. A server patch would leave mc and the console,
  which parse the same documents, behind. Rewriting the stored policy
  would also make the policy read back differ from the one written.
- **Bumping only to `aursu.3`, or the console separately:** each is a
  separate pin move with the same checks. The plan puts them in one PR.

## Limits

- The force-unlock route exists only on a distributed server. The IAM
  suite runs single-node, so its test asks `globalIAMSys.IsAllowed` the
  question `checkAdminRequestAuth` asks. Inspect goes through the real
  API.
- mc parses policies with its own copy of minio-pkg (`aursu.3`). It moves
  to `aursu.4` in a separate mc PR (M-3).

## Tests

- `cmd/policy-pkg-aursu4_test.go`, in the IAM suite (all server types,
  with and without etcd):
  - `TestAdminActionsGrantable`:
    - a user without the actions may not force-unlock and is refused
      Inspect;
    - a user with a policy granting both is allowed to force-unlock and
      downloads `obj/xl.meta`;
    - on `master` the policy is refused ("Resource must not be empty").
  - `TestPolicyVersionIDCanonical`:
    - a condition with the version ID in upper case, then with braces,
      allows GET of that version and refuses another version;
    - on `master` the named version is refused.
- Lint, `-race` on the IAM suite, full `./cmd`.
- Live (home repo `workspace/minio-fork/tools/aursu20-phase0/s10/`), the
  published aursu.19 image against the branch binary over it:
  - the policy with both actions: refused / created;
  - `mc support inspect` as the user: fails / downloads;
  - upper-case `s3:versionid`: refused / the named version is read, the
    other version is refused;
  - `MINIO_ROOT_USER=envuser`: the server exits ("Missing credential
    environment variable") / starts and root logs in;
  - console page, login and session: 200 / 204 / 200 on both.
