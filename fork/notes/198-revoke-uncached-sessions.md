# 198 — revoke-tokens revokes the sessions a node has not cached

Date: 2026-12-20.

## Why

Review 16 (Fable, before the aursu.19 tag), backlog item 1, High, also in
aursu.18. Measured on `master` (`9f78e3b17`), tools `tools/aursu19-phase0/s1b/`
in the home knowledge base:

- **`revoke-tokens` missed every session the node had not used since it
  started.** `IAMStoreSys.RevokeTokens` went over the node's STS cache only.
  STS sessions are cached on first use (note 195), so after a restart the
  cache is empty until a session is used through the node. One server, two
  sessions of a user (one used before the restart, one not), the server
  restarted, `revoke-tokens` for the user: 204 in 0.00 s, and both sessions
  still answered 200.
- Phase 0 of aursu.19 had called this "not reproduced" (M1a); that run lost
  its IAM data on restart (`tmpfs`), so it showed nothing.

## What

Decision D26, Alexander 2026-12-20.

- **`RevokeTokens` reads the STS sessions on disk** (`loadUsers`, the read
  the periodic IAM refresh already does) before it takes the cache lock, and
  revokes the parent's sessions found on disk or in the cache.
- **A disk that cannot be read fails the call** with its error, instead of a
  204 that revoked only what was cached.
- **A session already gone from disk counts as revoked** (`errNoSuchUser`):
  it may have been removed between the listing and the delete.
- The peers are told of every revoked key as before (note 195).

## Alternatives rejected

- **Load all STS sessions into the cache at start.** Every session would live
  in every node's memory (note 195 rejected this for the refresh), and the
  cache would still miss sessions created on other nodes since.
- **An index of sessions per parent user on disk.** A new IAM object to keep
  in step with every login, expiry and purge; the listing already exists.
- **Read the disk under the cache lock.** Logins and every authorization wait
  on that lock; the listing takes up to a second with 10,000 sessions.

## Limits

- **The call reads every STS session on disk**: 0.11 s with 1,000 sessions,
  0.92 s with 10,000 (one drive). It is an admin call, used rarely.
- **A session created on another node after the listing** is not revoked by
  this call; it was issued after the revocation began.
- **With etcd** `loadUsers` reads the STS prefix of etcd in one request; the
  watcher keeps the other nodes in step as before.

## Tests

- `cmd/sts-revoke-uncached_test.go`, `TestSTSRevokeUncachedSession`: two
  sessions of a user, one removed from the cache only (as after a restart);
  after `RevokeTokens` neither is valid. On `master` the uncached one stays
  valid.
- Live, `s1b.sh` (one server on a volume, restart, 1,000 and 10,000 other
  sessions): `master` 204 and both sessions still 200; this branch 204 and
  both sessions 403 `InvalidAccessKeyId`.
- Unchanged and passing: `TestSTSRevocationReachesEveryNode`,
  `TestIAMInternalIDPSTSServerSuite`.
