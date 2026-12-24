# 242 — The shared STS listing lets its callers leave, and times out

Date: 2026-12-24. aursu.21 S35, review 19 N6 (Fable 5.2). Follows note 229.

## What

`stsDiskListing` (`cmd/iam-store.go`), the listing of every STS session on
disk that concurrent `RevokeTokens` calls share (note 229):

- The listing runs in its own goroutine (`run`), started by the call that
  leads it. Every call, the leader too, waits for the result or for the
  end of its own request, whichever comes first. Before, the leader ran
  the listing itself and could not leave.
- `stsDiskListingTimeout` (2 minutes) bounds a listing from the call that
  starts it to its result, its wait for the running listing included. At
  the deadline the waiting calls get `context.DeadlineExceeded` (the admin
  API answers 503 `RequestTimeout`), even if the drives do not heed the
  context.
- A listing that times out while it waits for the running one starts no
  read; it is dropped, and a later call leads the next. A read that does
  not end stays the running listing until it ends, so there is never a
  second read beside it.

## Why

Review 19 found, from reading the code, that the leader of the next
listing waited for the running one with a bare `<-prev`, and read with
`context.WithoutCancel`. A listing stuck on drives that do not answer was
therefore never cancelled, and every later `revoke-tokens` call on that
node (the console's logout among them) waited behind it until it
returned. Before note 229 each call was cancelled by its own request.

Measured live (home repo `workspace/minio-fork/tools/s35-aursu21/n6-sts-listing-stuck.sh`):
two nodes of two drives, node 2 paused with `docker pause`; on node 1 two
calls whose client gives up after 5 s, then one with a 200 s client
timeout. On aursu.20 the third call got no answer in 200 s
(`n6-sts-listing-stuck-aursu20.log`); calls after node 2 came back
answered at once.

## Alternatives rejected

- **The caller's own context only, no timeout:** callers could leave, but
  a client without a timeout would still wait as long as the drives, and
  the next listing could never start.
- **Separate limits for the wait and for the read:** a call could then
  wait for both in turn (4 minutes). One deadline per listing gives each
  call a single bound.
- **Starting a new read when the running one does not end:** each would
  hang on the same drives; note 229 keeps one read at a time to bound the
  load, and a stuck read keeps that place.
- **A shorter timeout:** a listing of 10,000 sessions took 0.9 s (note
  229); two minutes leaves room for over a million sessions at that rate,
  and a healthy cluster never reaches it.

## Limits

- A read that ignores its context keeps running until the drives answer;
  calls during that time fail at their deadline instead of listing.
- Only the listing is bounded. Live, a caller **without a policy mapping**
  waited about 60 s before the listing even began: `IsAllowed` →
  `PolicyDBGet` reads the missing mapping from the drives on every call
  (goroutine dump `n6-goroutines-nopolicy-user.txt`). That is upstream
  behaviour of every authorization, not of this listing; the stand uses a
  user with a policy.

## Tests

- `cmd/sts-revoke-shared-listing_test.go` (the gated store of note 229,
  now told by its context, with a `stuck` mode that is not):
  - `TestRevokeTokensLeaderLeaves`: the leader of the next listing leaves
    with `context.Canceled` when its request ends; the call that joined it
    still gets the listing; 2 listings.
  - `TestRevokeTokensListingTimeout` (timeout 300 ms): two calls fail with
    `context.DeadlineExceeded`, and the second lists again (2 listings).
  - `TestRevokeTokensStuckListing`: a read that ignores its context: its
    call fails at the deadline; two later calls fail at theirs without a
    second read; once the drives answer, a call lists and succeeds.
- On `master` (`b9e87f050`, with the timeout variable added so the tests
  build) all three fail ("the leader did not leave", "the listing did not
  end at its timeout", "the call of the stuck listing … want
  context.DeadlineExceeded").
- Mutations, each caught: waiting for the running listing without the
  deadline; the read without the deadline; not dropping a listing that
  timed out while waiting; starting its read anyway; reading in the
  listing's goroutine (no answer at the deadline); clearing the running
  mark before the read ends.
- `-race` three times on the revoke tests; the earlier tests of note 229
  pass.
- Live, the branch binary over the aursu.20 image, the same stand: the
  third call answered 503 `RequestTimeout` in 114.7 s, the deadline of
  the listing the second call started
  (`n6-sts-listing-stuck-branch.log`); after node 2 came back a call
  answered 204 at once.
