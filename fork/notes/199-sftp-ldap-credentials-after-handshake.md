# 199 — SFTP issues an LDAP user's STS credentials after the handshake

Date: 2026-12-21. aursu.20 S13b, register #14 (pgsty `2b55a65a3`).

## What

`processLDAPAuthentication` (`cmd/sftp-server.go`) checks the LDAP user,
its policies and the offered public key, but no longer issues STS
credentials. It returns the accepted identity in
`ssh.Permissions.ExtraData` (`sftpLDAPIdentity`).

`handleSFTPSession` issues the credentials through
`sftpSessionPermissions`, after the SSH handshake has completed. They
are issued once per connection (`sync.Once`), however many SFTP sessions
the client opens on it; the expiry is counted from the issue. A failed
issue closes the session channel and is logged once.

Password and key logins take the same path. Service accounts and
internal users, which do not get STS credentials, are unchanged.

## Why

`x/crypto/ssh` calls `PublicKeyCallback` already for the client's key
*query*, before the client proves it holds the private key, and caches
the result. The callback issued and stored STS credentials of the user
there, with the site-replication hook.

Measured on aursu.19 (aursu/minio workspace, S13b phase 0): 20 offers of
dillon's public key, without the private key and none authenticated,
wrote 20 STS credentials to disk. Public keys are public, so anyone could
make the server write IAM entries and replicate them, offer after offer.

## Alternatives rejected

- **Check the signature inside the callback.** The callback never sees
  it; `x/crypto/ssh` verifies the signature after the callback accepts
  the key.
- **Issue on the first SFTP request.** Every session handler would carry
  the state; the session start is the first point where the connection
  is known to be authenticated.

## Limits

- The credentials of a connection are issued when its first SFTP session
  opens, not at the handshake. A client that authenticates and opens no
  session gets none, which is the point.

## Tests

- `cmd/sftp-server_test.go` `SFTPPublicKeyOfferIssuesNoCredentials`, in
  the LDAP suite:
  - five key offers write no STS credential and return none;
  - two sessions of the connection get one issued key, known to IAM.

  With the issue moved back into the callback (a mutation), the test
  fails with "5 key offers wrote 5 STS credentials, want none".
- **Live** (aursu/minio workspace, `tools/aursu20-phase0/s13b/`), 20
  unsigned offers:

  | | STS entries | password login, two sessions on one connection |
  |---|---|---|
  | aursu.19 | 20 | 21 entries in total |
  | branch | 0 | works; 1 entry |
