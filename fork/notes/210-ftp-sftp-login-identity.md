# 210 — FTP and SFTP keep the identity the login proved

Date: 2026-12-22. aursu.20 S15b (T0, pgsty `bd803363d`); D53 (a), D54 (a).

## What

With LDAP on, an FTP or SFTP login name is an LDAP username or an access
key, and any user can create an access key for himself with any free name.

- **Login order** (FTP; SFTP without a suffix), `passwordLoginLDAP`
  (`cmd/ftp-sftp-login.go`): a service account with the login name whose
  secret is the password is that service account, if the login limits
  (note 82) allow it; otherwise the LDAP bind decides. A same-named access
  key no longer locks an LDAP user out.
- **Login limits (D54).** A secret that does not match counts against the
  key only when the bind fails too: an LDAP user's logins do not slow down
  or lock another user's key. A key in backoff or lockout does not stop the
  LDAP bind. A password that is neither still counts once against the key.
- **SFTP `=ldap` (D53)** is an LDAP login only: no service account is
  looked up. `=svc` stays the built-in path.
- **The FTP session keeps its identity.** `CheckPasswd` stores what the
  login proved in the session (`ftpLogin`: an access key with its kind and
  parent user, or an LDAP DN). `getMinIOClient` builds every operation's
  credentials from it and checks it again: the access key must still exist
  with the same kind and parent; the login name must still find the same
  DN in the directory, with a policy. A session never turns into another
  account that took the name; a key deleted and created again by another
  user ends the session's access.
- `loginLDAP` and the `loginDirectory` interface stand for the LDAP
  configuration in these paths.

## Why

Phase 0 on the published aursu.19 with an LDAP test directory (home repo
`workspace/minio-fork/tools/aursu20-phase0/s15/`, `s15b-aursu19.log`; article
`docs/minio-internals/iam-identity/ftp-sftp-ldap-identity.md`): `liza`, an
LDAP user with only an S3 policy, created for herself the access key
`dillon`.

- `dillon`'s open FTP session then read `liza`'s data and lost his own: each
  FTP operation resolved the login name again, an access key first.
- `dillon`'s new FTP and SFTP logins with his LDAP password were refused: a
  same-named service account was checked and the bind never tried.
- `dillon`'s failed attempts counted against `liza`'s key, which then
  refused its own secret.

The code is upstream's.

## Alternatives rejected

- **Refuse to create an access key named like a directory user:** the
  directory can change after the key exists, and the server would have to
  search it for every new key.
- **LDAP bind first, the service account after it:** every service
  account login would wait for the directory and count as an LDAP failure.
- **D53 (b), keep the service account first for `=ldap`:** the lockout
  stays for the clients that ask for LDAP explicitly.
- **D54 (b), count every mismatch:** simpler, and the LDAP user locks the
  other user's key.
- **Keep only the login name in the FTP session and re-check the kind of
  account** (pgsty): an access key deleted and created again by another
  user would still pass; the parent user is kept and checked too.

## Limits

- The per-operation STS credentials of an LDAP FTP session stay as they
  were (backlog, candidate for aursu.21).
- The check that the login name still finds the same DN is not exercised by
  a test: the test directory's DNs do not change.
- A password that matches no secret costs an LDAP bind also when the name
  belongs to a service account only.

## Tests

With the upstream LDAP test directory (`_MINIO_LDAP_TEST_SERVER`, as the
IAM workflow runs them):

- `cmd/ftp-sftp-login-iam_test.go`, `TestIAMLoginNameCollision`: `liza`'s
  key named `dillon`; FTP and SFTP logins with `dillon`'s LDAP password and
  with the key's secret, SFTP `=ldap` and `=svc`, four logins of `dillon`
  then the key's secret from the same address, three wrong passwords then
  the key's secret there and elsewhere.
- `cmd/ftp-session-identity-iam_test.go`, `TestIAMFTPSessionIdentity`: an
  LDAP session keeps working as `dillon` after the key appears; the key's
  session works as `liza`, and stops when the key is deleted and created
  again for `dillon`.
- `SFTPServiceAccountLDAPSuffixLoginLimits` (`builtin-login-limits-iam_test.go`)
  now checks D53: `=ldap` refuses a service account's secret, and those
  failures do not keep the key from `=svc`.
- On `master` (`93fff65ce`) `TestIAMLoginNameCollision` and the changed
  `=ldap` test fail; `TestIAMFTPSessionIdentity` uses the new types and was
  left out there (the live stand shows the old session behaviour).
- Mutations, each caught: no bind after a mismatch; every mismatch
  counted; a failed login not counted; `=ldap` checking the service
  account; the session's key not checked against its parent.
- Live, the branch binary over the aursu.19 image with the LDAP test
  directory (home repo `workspace/minio-fork/tools/aursu20-phase0/s15/s15b-branch.log`):
  `dillon`'s open FTP session keeps reading his file and not `liza`'s after
  her key appears; new logins with his LDAP password are accepted over FTP
  and SFTP, and the key's secret right after them too; SFTP `dillon=ldap`
  takes his password and refuses the key's secret, `dillon=svc` takes the
  secret. aursu.19 (`s15b-aursu19.log`): the session switches to `liza`'s
  key, his password and then the key's secret are refused, `dillon=ldap`
  refuses his password and takes the key's secret.
