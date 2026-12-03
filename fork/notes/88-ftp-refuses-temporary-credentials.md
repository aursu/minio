# 88 — FTP refuses temporary credentials at login, as SFTP does

Date: 2026-12-03.

## What

`cmd/ftp-server-driver.go`, `checkFTPPassword` (LDAP off): a built-in
account whose credentials are temporary (STS, `IsTemp()`) is refused
before its secret is compared. SFTP has done so (`internalAuth`), and
`docs/ftp/README.md` already says rotating credentials are not allowed.

Note 82 ("Found, not changed") points here.

## Why

FTP accepted the login with STS credentials and then refused every
command: `getMinIOClient` returns `errAuthentication` for temporary
credentials. So a client saw a successful login it could do nothing
with, and a wrong secret for a temporary key counted against the
`identity_builtin` limits like any other failure.

Measured on the build server, the same FTP login with credentials from
`AssumeRole` of a built-in user:

| server | built-in user | STS temporary credentials |
|---|---|---|
| aursu.8 (published image) | listed (`curl` 0) | login accepted, listing failed (`curl` 19) |
| this change | listed (`curl` 0) | login refused (`curl` 67) |

With LDAP on, `checkFTPPassword` takes only service accounts and LDAP
users, neither of which is temporary; unchanged.

## Alternatives rejected

- **Leave it to `getMinIOClient`:** the client learns nothing at login,
  and the guess counts against the limits.
- **Allow temporary credentials over FTP:** FTP has no field for the
  session token; SFTP and the documentation refuse them.

## Tests

- `FTPRefusesTemporaryCredentials` in `TestIAMBuiltinLoginLimits` (LDAP
  off): STS credentials of a built-in user are refused over SFTP
  (`errAuthentication`) and over FTP (false, no error). On the code
  before this change it fails: "FTP with temporary credentials: true".
- `TestIAMBuiltinLoginLimits`, `TestSFTPAuthentication`, `TestFTP*`
  pass; the first also under `-race`; lint 0 issues.
- Live: the table above (aursu.8 image and this branch's binary, real
  STS, `curl ftp://`).
