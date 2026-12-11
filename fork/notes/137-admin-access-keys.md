# 137 — Access keys of root and of other users, session policies on update, own-account checks, speedtest, metadata import

Date: 2026-12-11.

## What

1. **Whose access keys a caller may manage** (`mayManageKeysOf`,
   `cmd/admin-handlers-users.go`). `admin:CreateServiceAccount` and
   `admin:UpdateServiceAccount` used to apply to any target: a key of root
   (owner-derived: every action allowed) or of any user. Now a key of root
   is created, updated or, with the admin grant, deleted only by the root
   owner; a key of another user also needs `admin:AttachUserOrGroupPolicy`
   (a caller who may attach any policy gains nothing by it). The site
   replicator's key (`site-replicator-0`) is never updated through the API.
2. **An update without a policy** (`UpdateServiceAccount`, `iam-store.go`,
   site replication) removed the key's session policy, so `mc admin user
   svcacct edit`, `disable` and `enable` gave a restricted key its parent's
   full rights. Now "no policy sent" keeps it; an empty policy removes it
   (`sessionPolicyUpdate`, `removeSessionPolicy`).
3. **Own-account paths** (`ownAccountAllowed`). InfoServiceAccount,
   ListServiceAccounts, DeleteServiceAccount, RevokeTokens (all of the
   parent's tokens) and InfoAccessKey let a caller act on its parent's keys
   and sessions without the admin grant and without evaluating its own
   policy: a restricted key, or a user with an explicit Deny, could list,
   read and delete the parent's other keys and revoke all its sessions. Now
   `IsAllowed` with `DenyOnly` runs first, as for creating a key.
   DeleteServiceAccount stops on any error reading the key.
4. **Object speedtest** (`ObjectSpeedTestHandler`). With
   `admin:HealthInfo` (policy `diagnostics`) it wrote as root into any
   `?bucket=`, deleted `speedtest/` there (past object lock) and froze S3
   for as long as asked. Now: read, write and delete rights on the given
   bucket, no bucket with object lock, `noclear` for root only, at most 5
   minutes.
5. **Bucket metadata import**: reserved and invalid bucket names are
   refused; the archive is read up to 64 MiB.
6. **ListAccessKeysLDAPBulk**: no nil dereference when the user is not in
   the directory.

## Why not the obvious alternative

- Key management for other users: documenting that the two actions mean
  "act as any user" leaves a delegated key manager able to mint a key of a
  `consoleAdmin` user. Requiring the attach grant keeps delegation for
  callers who could grant themselves anything anyway.
- Speedtest: deleting only the run's own `speedtest/<uuid>` would need the
  prefix passed through the peer calls; checking the caller's delete right
  on the bucket keeps the deletion within what the caller may do.
- Not changed: `AccountInfo` shows the backend layout to any user
  (upstream design); the drive and network speedtests freeze S3 on
  `admin:HealthInfo` (diagnostics by design).

## Tests

- `TestAdminAccessKeyChecks` (full test server, IAM users): creating and
  updating keys of root and of a `consoleAdmin` user, updates without a
  policy, own-account paths for restricted keys and sessions of root, a
  `consoleAdmin` user and a plain user and for an explicit Deny, the
  speedtest on a given bucket, metadata import of reserved names. Every
  row must be OK; on master 79 rows fail. Derived from the probes of the
  independent verification of a code scan.

The full analysis follows with the release.
