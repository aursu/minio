# 141 — policy wildcards matched in bounded time (aursu/minio-pkg)

Date: 2026-12-12.

## What

`go.mod`: `replace github.com/minio/pkg/v3 => github.com/aursu/minio-pkg/v3`
at the commit of its note 01 (pseudo-version
`v3.1.4-0.20261212102903-1b2574ab1c08`, branch `aursu/v3.1.3`). The fork
is `minio/pkg` v3.1.3, the version this server pins (note 49), with one
change: `wildcard.Match` and `wildcard.MatchSimple` no longer try every
placement of a pattern's stars, and run in O(N·M) with the same answers.

The `replace` covers the whole build. That means the policy engine in the
fork itself (bucket and IAM policy resources, actions, principals,
`StringLike` conditions, CORS), the 12 files of `cmd/` and `internal/` that
call `wildcard.Match` directly, and the console and mc code linked into the
server.

## Why

Lead A587 of the AIStor release notes, rechecked on aursu.14. A user who may
set the policy of one bucket (`readwrite` on its own bucket is enough) lets
anyone burn the server's CPU:

- The user allows anonymous `s3:GetObject` on `bucket/*a*a…*a*b`.
- An anonymous GET of a key of `a` only never matches. The recursion of
  v3.1.3 tries about C(N, K) placements before it answers 403: 19.9 s for
  10 stars and 40 bytes.
- The work goes on after the client has gone. Four GETs dropped after 3 s
  kept both CPUs of the server at 200 % 20 s later.
- The policy is stored with the bucket, so a restart does not end it.

Upstream `minio/pkg` v3.11.0, the last release, has the same recursion.

## Alternatives rejected

Detailed in aursu/minio-pkg `fork/notes/01-wildcard-bounded-match.md`:

- **The greedy two-pointer matcher.** It answers differently from the
  recursion for `MatchSimple("*a?*b", "axa")`.
- **A full DP table.** It pays N·M on every call.
- **A limit on stars at policy admission, here.** Stored policies stay
  dangerous, every entry point needs it, and valid policies start to be
  refused.
- **A copy of the module in this repo, with a `replace` to a directory.**
  All of `minio/pkg` would move here for one file.

Upgrading `minio/pkg` does not help either: v3.11.0 has the same code (and
note 49 keeps v3.1.3).

## Tests

- `cmd/bucket-policy-wildcard_test.go`, `TestBucketPolicyWildcardBounded`:
  a bucket policy with 21 stars, checked through `BucketPolicy.IsAllowed`
  as the GET handler does, against 1000 and 1001 bytes. The answers are
  right, and both checks finish in under 2 s. With master's `go.mod` the
  test is killed by its 90 s timeout; with the fork it passes in 0.00 s.
  This proves the server is built with the fork.
- The fork's own tests compare the new search with the old recursion
  exhaustively and by fuzzing; see its note 01.
- Live: `fork/test/exploits/policy-wildcard-cpu/` (README has the table).

| Step | `aursu.14` | this change |
|---|---|---|
| 6 / 8 / 10 stars, 40 bytes | 403 after 0.122 / 2.001 / 19.889 s | 403 after 0.005 s each |
| 14 stars, 60 bytes, four GETs dropped after 3 s | four timeouts | 403 after ≤ 0.005 s |
| server CPU 20 s later | 200.72 % | 0.07 % |

After the aursu/minio-pkg PR is merged and tagged `v3.1.3-aursu.1`, the
`replace` moves to the tag. The code is the same.
