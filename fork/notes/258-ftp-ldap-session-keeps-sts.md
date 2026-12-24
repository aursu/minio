# 258 — an LDAP user's FTP session keeps its temporary credentials

Date: 2026-12-24. aursu.21 S38 (candidate of 2026-12-22, note 210's limit).

## What

- An LDAP login over FTP (`ftpPasswordLogin`, `cmd/ftp-server-driver.go`)
  gets an `ftpSessionSTS` (`cmd/ftp-sftp-login.go`) in its `ftpLogin`.
- `ftpLogin.minioCredentials` still checks the identity on every command
  (note 210): the login name must still find the same DN, with a policy.
  After that check, `ftpSessionSTS.reuse` returns the credentials the
  session already made. It makes new ones (`SetTempUser` and the site
  replication message, as before) only when:
  - this is the session's first command;
  - the kept credentials are halfway to their expiry;
  - the lookup differs from the one they were made from (actual DN,
    groups, attributes);
  - the server no longer knows them.

## Why

Every FTP command of an LDAP session made new temporary credentials:
- one STS identity written to the IAM store;
- one site replication message;
- an hour (the default) of an entry nobody would use again.

Live, aursu.20: one session of 20 `NLST` commands left 40 STS identities
on disk, two per command. The branch leaves 1.

## Alternatives rejected

- **Make the credentials once at login and stop checking:** loses note
  210's guarantee that a session never acts as an account that took its
  name later.
- **Keep them until they expire:** a command started just before the
  expiry could fail halfway through a transfer. Renewing at half the
  lifetime leaves every command at least half of it (30 min by default).
- **Keep them when the groups or attributes changed:** a group removed in
  the directory would take effect only at the renewal; before, it did at
  the next command, and it still does.
- **Delete the old credentials at renewal:** a command still running may
  hold them; they expire on their own, as before.

## Limits

- Every command still does an LDAP lookup, as before.
- A single transfer that runs longer than half the STS lifetime can
  outlive its credentials. Before, every command started with the full
  lifetime.
- SFTP is unchanged: it makes its credentials once per connection
  (note 199).

## Tests

- `cmd/ftp-session-sts-iam_test.go`, `TestIAMFTPSessionSTS` (the IAM
  workflow's LDAP test directory), which checks that:
  - six commands of one session use one access key;
  - credentials halfway to their expiry are replaced, and the new ones
    kept;
  - another set of groups gets new credentials;
  - credentials the server does not know are replaced;
  - a second login of the same user gets its own credentials.
  The test uses the new type, so it does not build on `master`. The
  live stand shows the old behaviour.
- Mutations, each caught: never reuse (the old behaviour: "command 2 of
  the session made new credentials"); no expiry check; no groups check;
  no check that the server knows them.
- `-race`: `TestIAMFTPSessionSTS` and `TestIAMFTPSessionIdentity` pass.
- Live (home repo `workspace/minio-fork/tools/s38-aursu21/ftp-ldap-sts.sh`,
  logs `ftp-ldap-sts-{aursu20,branch}.log`): the upstream LDAP test
  directory, dillon's FTP session lists his bucket 20 times. The STS
  identities in `.minio.sys/config/iam/sts/` go from 0 to 40 on aursu.20
  and from 0 to 1 on the branch.
