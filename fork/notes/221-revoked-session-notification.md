# 221 — Peers drop revoked sessions without a read, within one timeout

Date: 2026-12-23. aursu.20 S23 (review 16 backlog item 5, phase 0 R3).

## What

- **The peers drop a revoked session without reading the store.** The
  revoking server sends the existing `LoadUser` peer call with a new flag,
  `user-revoked=true`. The peer removes the session from its cache as it
  does when a reload finds it gone (`IAMStoreSys.DropRevokedSession`: the
  session, its policy mapping, the cache time). A later use of the key reads
  the store (`CheckKey`). A peer of an earlier release ignores the flag and
  reloads, as before.
- **One timeout for the whole notification.** `notifyRevokedSessions`
  (`cmd/iam.go`) sends to the peers in parallel and the keys to each peer
  one after another, under one deadline, `revokeNotifyTimeout` (10 s). A
  peer that does not answer delays a revocation by that once, however many
  sessions it revokes, and the other peers still get every key.
- **The notification is not cut short by the request's end:** it runs on a
  context without the request's cancellation (`context.WithoutCancel`).
- `notifyForUsers` (note 195), its only caller replaced, is removed.

## Why

R3 in phase 0 (home repo `workspace/minio-fork/tools/aursu20-phase0/r3/`):
`revoke-tokens` took 66 s with one of four nodes paused, 30 s of it in the
peer notifications to the two healthy peers, because each reloaded the
session from the store and waited for the paused node's drive. Review 16
also found `ceil(N/16)` timeouts for N sessions with one peer hung, and the
remaining notifications dropped when the client hung up.

## Alternatives rejected

- **A new peer call:** a new grid handler; a peer of an earlier release in a
  mixed cluster would answer with an error instead of reloading.
- **Notify in the background and answer at once:** the caller would get 204
  before the healthy peers dropped the sessions.
- **Keep the 16 slots per key:** each key still waits for every peer.

## Limits

- The disk read of the revocation itself (note 198, about 22 s in R3 with a
  paused node) is unchanged.
- A peer that misses the notification drops the sessions at its next
  refresh, 5 to 15 minutes (note 195).

## Tests

- `cmd/sts-revoke-notify_test.go`, `TestSendRevokedSessions`: 40 keys, a
  healthy peer and one whose calls hang for a 1 s grid timeout, the
  notification timeout 0.3 s; with the request alive and with it ended:
  done within one timeout, the healthy peer told of all 40, only the hung
  one reported.
- `TestDropRevokedSessionWithoutRead`: a stored session is dropped from the
  cache by the flagged call; without the flag it is read back.
- On `master` (`e42e2e7dc`), with the test's function stubbed by the old
  algorithm (16 keys at a time, each to every peer, the request's context):
  3.0 s with the request alive; with it ended, the healthy peer told of 0;
  the peer reloads the stored session.
- Mutations, each caught: the request's context; no deadline; the flag
  ignored; the session not removed. The early return after the deadline
  survived (each call fails at once after it) and was removed.
- `TestSTSRevokeUncachedSession` (note 198) passes.
