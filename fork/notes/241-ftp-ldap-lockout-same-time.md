# 241 — A locked-out FTP/SFTP login with LDAP on takes a wrong secret's time

Date: 2026-12-24. aursu.21 S35, review 19 N2 (Fable 5.2); phase 0
measurement M12. Follows notes 82 and 210.

## What

`passwordLoginLDAP` (`cmd/ftp-sftp-login.go`), with LDAP on, for a login
name that is a service account's access key: when the password is the
account's secret but the built-in login limits refuse it (a lockout or a
backoff wait), the login now runs the same LDAP bind (`loginLDAP().Bind`
with the name and the password) that a wrong secret runs, and is refused
after it with `errSFTPServiceAccountRefused`, as before. A failed bind is
logged as the wrong secret's is (`logLDAPLoginFailure`).

## Why

Note 210 made a wrong secret go through the LDAP bind before it counts
against the key (the name may be an LDAP user's too). A right secret
refused by the limits returned at once. The refusal was the same; the time
was not. The LDAP configuration's failure delay (`loginFailureDelay`)
makes a failed bind last about one second, so the difference is large.

Measured in phase 0 (home repo `workspace/minio-fork/tools/m21-phase0/m12-ftp-ldap-lockout-timing.{sh,log}`),
aursu.20 over FTP, during a lockout: the right secret was refused in a
median of 0.0012 s, a wrong one in 1.0019 s; 60 of 60 told apart. So the
lockout did not stop an online guess of a service account's secret over
FTP or SFTP when LDAP is on: each guess still cost one request, and the
right one answered fast. aursu.19 did not bind for a service account's
name, and was not affected.

## Alternatives rejected

- **Sleep for the failure delay instead of binding:** the wrong secret's
  time is the bind's, which includes the directory's round trip and its
  own wait; a sleep matches it only as long as nobody changes either.
  Running the same call keeps them equal by construction.
- **No bind for a wrong secret either:** that is aursu.19's behaviour,
  which note 210 changed on purpose (an LDAP user named like someone's key
  must still log in).
- **Logging in as the LDAP user when this bind succeeds:** the password is
  the key's secret, and the key has priority for its name (note 210); the
  key is locked out, so the login is refused. Accepting it would make a
  lockout switch the identity a login gets.

## Limits

- The bind counts a failure against an LDAP user of that name in the LDAP
  login limits (note 30), as a wrong secret's bind already does. Only a
  name that is both a key and an LDAP user has such a user.
- The time is equal only between the two refusals. An accepted login is
  still fast; it is not a guess's answer that matters there.

## Tests

- `cmd/ftp-sftp-login-lockout-iam_test.go`, `TestIAMLDAPLoginLockoutBinds`
  (IAM suites, a fake directory that counts binds; no LDAP server): three
  wrong secrets bind three times; the right secret in the lockout is
  refused after a fourth bind; a wrong one after a fifth; a bind that
  accepts the password still leaves the login refused; the right secret
  from another address logs in as the key without a bind.
- On `master` (`b9e87f050`) the test fails: "binds after the right secret
  in the lockout: 3, want 4".
- Mutation, caught: returning the LDAP login when this bind succeeds
  ("the bind accepting it … want errSFTPServiceAccountRefused").
- Live (home repo `workspace/minio-fork/tools/s35-aursu21/n2-ldap-lockout-timing.{sh,log}`),
  the M12 bench with the branch binary over the aursu.20 image: during
  the lockout the right secret answered in min 1.0010, median 1.0015,
  max 1.0019 s, a wrong one in min 1.0009, median 1.0015, max 1.0018 s;
  all 60 refused (530). The two ranges overlap.
