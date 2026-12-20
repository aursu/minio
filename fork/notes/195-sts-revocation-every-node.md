# 195 — Token revocation reaches every node; RevokeTokens checks permission first

Date: 2026-12-20.

## Why

Measured on `master` (`c52072101`; the code below is the same on `c15664acd`),
tools `tools/aursu19-phase0/s1/` in the home knowledge base:

- **A revoked STS session kept working on every node but the one that revoked
  it** (register #3, AIStor A035). Four nodes, no etcd: after
  `revoke-tokens` on node 1, nodes 2, 3 and 4 accepted the session for the
  whole 1028 s of the test. `IAMStoreSys.RevokeTokens` deleted the sessions
  from disk and from its own cache and told no peer. The periodic IAM refresh
  reads every STS session from disk (`loadAllFromObjStore`) but never put
  that map in the cache: STS sessions are loaded on first use and stayed
  until they expired or the node restarted.
- **`RevokeTokens` looked the user up before it checked the caller's
  permission** (A226, Karl's finding 5; pgsty `7829f681f`). With LDAP:
  - any authenticated user got a recovered panic (500) for a DN not in the
    directory: `getUserWithProvider` returned `res.NormDN` of a nil result;
  - a user without admin rights learned which login names exist: 403 for one
    in the directory, 404 for one that is not;
  - an admin could not revoke the sessions of a DN that left the directory
    (500), and with the directory down every DN panicked, even the caller's
    own.
- **`PeerPolicyMappingHandler`** (site replication) read `foundUserDN.NormDN`
  of a nil result when the LDAP lookup failed: a recovered panic.
- **An access key expiry outside 15 minutes to 365 days was a 500** (Karl's
  finding 6): `errInvalidSvcAcctExpiration` had no API error.

## What

Decision D22 (b), Alexander 2026-12-20.

1. **Peers are told of every revoked session.** `IAMStoreSys.RevokeTokens`
   returns the keys it revoked, also those revoked before an error.
   `IAMSys.RevokeTokens` sends each to the peers as a new session is sent
   (`notifyForUser`, a peer reloads the key and drops it when it is gone).
   `notifyForUsers` sends at most 16 at a time: one peer that does not answer
   then delays the request by its timeout once, not once per session.
2. **The periodic refresh drops STS sessions no longer on disk**
   (`LoadIAMCache`). The load from the object store already reads them all;
   it now also records which it could not read (`stsUnreadable`). A cached
   session that is neither loaded nor unreadable is removed. This catches a
   peer that missed the notification (down, paused, partitioned) within one
   refresh, 5 to 15 minutes. STS sessions stay loaded on demand: the refresh
   only removes. A session created while the refresh read the disk, and so
   removed by mistake, is read again on its next use (`CheckKey`).
3. **`RevokeTokens` checks the request and the caller's permission before it
   reports a lookup error.** A caller who may revoke only their own sessions
   gets 403 for every other user, whether the lookup failed or not. An admin
   gets the lookup error as before.
4. **`getUserWithProvider` returns the normalized DN** when a DN is not in the
   directory or the directory does not answer (lookups that need the user to
   exist pass `validate`). Revoking by DN then works for a user who left.
5. **`PeerPolicyMappingHandler`** sets the entity name only from a found DN;
   a failed lookup returns its error.
6. **`errInvalidSvcAcctExpiration` is a 400**, `XMinioAdminInvalidArgument`,
   with the allowed range in the message.

## Alternatives rejected

- **Notifications only (D22 (a)).** A node that is unreachable at that moment
  keeps the session until it expires or restarts, and the admin gets 204.
  Revocation is an incident tool; it must not fail silently.
- **Put the whole STS map from disk in the cache on each refresh.** Every
  session would then live in every node's memory, not only the ones used
  there. Removing only is enough.
- **Drop sessions whose read failed.** A transient read error would turn a
  working session into a 503 on every node at once.
- **A new peer call that revokes by parent user.** A new grid handler and a
  second revocation path; the existing per-key reload already does it.
- **Report peers that were not told in the admin response.** The refresh
  removes the session there anyway, and the response format would change.

## Limits

- **A node that missed the notification keeps the session for up to one
  refresh** (5 to 15 minutes) after it can read the disk again.
- **A peer reloads a revoked key under its IAM cache lock**, as for a new
  session (`UserNotificationHandler`). With one node paused during the
  revocation, requests to the other nodes waited on that lock and the revoke
  took 49 s (28 s on `master`, where only the revoking node waited).
- **With etcd** the watcher already tells every node; nothing changes there.
- **Sessions revoked by the Keycloak purge (I10)** are aursu.20.
- **Login names with the directory down** are still a 404 for an admin: the
  lookup cannot tell "not there" from "not answering" for a name that is not
  a DN.

## Tests

- `cmd/sts-revoke-nodes_test.go`, `TestSTSRevocationReachesEveryNode`
  (builds on `master` too):
  - a session deleted from disk behind the cache is invalid after
    `IAMSys.Load`; another session stays valid;
  - LDAP with the directory not answering: a user gets 403 for a DN and for
    a login name; root gets 204 for a DN and 404 for a login name; a peer
    site's policy mapping for that DN is an error, not a panic;
  - access key expiry 5 minutes and 375 days: 400 on create, 375 days on
    update; 1 hour is accepted; an expiry in the past was already 400.
  - On `master` every target row fails (the mapping row panics).
- Live, master and this branch: `k5.sh` (LDAP, directory up and stopped) and
  `peers.sh` (four nodes, K6 and M1b: one node paused during the revocation).
