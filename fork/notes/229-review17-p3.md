# 229 — Review 17 P3s: fan-out keys ending in "/", every value of a repeated secret header, a shared listing for revoke-tokens

Date: 2026-12-23. aursu.20 S27 (review 17 findings 1, 4 and 5; D37).

## What

- **POST fan-out.** `parseFanOutList` (`cmd/post-policy-fan-out.go`)
  refuses an entry whose key ends in `/`, with `XMinioInvalidObjectName`.
  It already refused the stored name `…__XLDIR__` (note 215).
- **`RedactHeaders`** (`internal/http/redact.go`) redacts every value of
  `Authorization`, `X-Amz-Security-Token` and the two SSE-C key headers.
  Until now it redacted only the first value, and `h.Set` collapsed the
  header to that one value.
  - An empty value stays empty.
  - The number of values is kept.
- **`revoke-tokens`.** The listing of every STS session on disk, which a
  call reads to find the parent's sessions, is shared among concurrent
  calls (`stsDiskListing`, `IAMStoreSys.RevokeTokens`, `cmd/iam-store.go`).
  - A call never takes a listing that began before it arrived.
  - The calls that arrive while a listing runs wait together for the next
    one. That listing starts when the running one ends, so one listing
    runs at a time and one more waits.
  - The joined calls get the result even if the leading request ends.
- **`cmd/dir-object-lock_test.go`.** The fan-out writer now expects a key
  ending in `/` to be refused as a name, with the versions unchanged.
  Until now the test recorded the behaviour finding 1 describes: a version
  added beside the locked null version.

## Why

Review 17 (Gemini, aursu.16–19), verified on aursu.19 (home repo
`workspace/minio-fork/review-17-verification.md`).

- **Finding 1.**
  - A fan-out entry `locked-dir/` added a version with a real version ID
    to the key. That version became the latest, and a plain GET returned
    it.
  - Nothing locked was overwritten. But the fork's rule that a key ending
    in `/` has only the null version (note 180) did not hold. A plain PUT
    over the same key is refused.
- **Finding 4.**
  - A request with an empty, then a secret `X-Amz-Security-Token` showed
    the secret in `mc admin trace -v` and in the audit log.
  - That is what the redaction of #216 meant to stop. A client or proxy
    that repeats a header leaks its own secret to trace readers.
- **Finding 5.**
  - A self revoke of one token type needs no permission. Each call read
    every STS session on disk: 0.90 s with 10,000 sessions of another
    user.
  - Eight callers in a loop for 30 s made 88 full listings at 2.8 s each.

## Alternatives rejected

- **Fan-out: write such a key through the PUT path's rules** (null version,
  the directory lock check). Fan-out writes each entry as a new object;
  giving it the null-version path is more code for a key no client needs
  there. A plain PUT still writes it.
- **revoke-tokens: read only the caller's sessions.** The sessions are
  stored by access key, and the parent is inside each file. Finding the
  parent's sessions without reading them all needs an index by parent: a
  storage change.
- **revoke-tokens: plain `singleflight`.** A call joining a listing that
  began before it would miss a session created in between on another
  node. That is a revoke that silently leaves a session valid.
  `TestRevokeTokensListingAfterCall` and the mutation `listing-joins-running`
  hold that line.
- **revoke-tokens: a permission or rate limit for self revokes.** The
  console's logout revokes its own session type (console note 33) with
  the session's own credentials, which have no admin rights.

## Limits

- One caller in a loop still lists the disk once per call; the sharing
  removes the multiplication by concurrent callers, not the listing.
- A self revoke waits for the running listing before its own begins:
  at most twice the listing time.

## Tests

| Test | On `master`'s production files |
|---|---|
| `TestParseFanOutList`, cases "key ending in /" and "key /" | accepted: 2 and 1 entries |
| `TestRedactHeadersEveryValue`: the four headers with an empty first value, a repeated token, two copy-source keys | all four keep their secret in a later value |
| `TestRevokeTokensShareListing`: one listing held open, eight more calls | 9 listings for 9 calls, want 2 |
| `TestRevokeTokensListingAfterCall`: a session created (on disk only) while a listing runs is revoked by a call made after it | passes on `master`, which lists for every call; it guards against the plain `singleflight` |
| `TestDirObjectLock`, the fan-out writer | expected the added version |

- Mutations, each caught:
  - the `/` check removed;
  - only the first `Authorization` value redacted;
  - only the first value of the other headers redacted;
  - every call listing alone (9 listings);
  - a call joining the running listing (1 listing).
- Lint; `-race` three times on the revoke tests with
  `TestSTSRevokeUncachedSession`; full `./cmd` and `./internal/http`.
- Live, the aursu.19 image with the branch binary over it (home repo
  `workspace/minio-fork/poc-review-17/verify/`, with `BINARY`):
  - **`v4-trace.sh`.** A request with an empty, then a secret
    `X-Amz-Security-Token` shows `*REDACTED*` in `mc admin trace -v`. On
    aursu.19 the secret was printed (`v4-trace.log`).
  - **`v5.sh 10000`.** 10,000 sessions of another user, eight
    no-permission self revokers for 30 s:

    | | aursu.19 | branch |
    |---|---|---|
    | calls served | 88 | 137 |
    | p50 per call | 2.82 s | 1.79 s |

    - A single call takes 0.90 s on both.
    - Another user's AssumeRole and ListBuckets stayed fast on both.
