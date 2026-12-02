SFTP and FTP login limits for built-in accounts, parallel LDAP logins no longer refused, the server updates itself with signed binaries, mc update

aursu.7 plus:

**Security**

- **Password guessing over SFTP and FTP is limited for built-in accounts.** Before, the secrets of built-in users, service accounts and the root user could be guessed over SFTP and FTP without any limit; only LDAP accounts were limited. The new configuration subsystem `identity_builtin` applies the limits `identity_ldap` has for LDAP logins, with the same keys and defaults: after a failed login the next one waits (1 s, doubling); 10 failures in a row lock the account out for that client address for 15 minutes; 10 different accounts failing from one address within 15 minutes lock that address out for 15 minutes; 100 failures of one account from any addresses within 15 minutes lock the account out for 15 minutes. During a wait or a lockout even the right password is refused, with the usual authentication failure. The subsystem is dynamic (`mc admin config set <alias> identity_builtin …`, or `MINIO_IDENTITY_BUILTIN_<KEY>`); set `login_max_failures=0 login_max_accounts_per_address=0 login_max_failures_per_account=0` to turn the limits off. Each server counts the logins it receives. S3 and the console are not affected. See [Login limits for built-in accounts](https://github.com/aursu/minio/blob/master/docs/ftp/README.md#login-limits-for-built-in-accounts) (#124).
- **A very large `login_backoff_factor` turned the LDAP lockout off.** The wait overflowed and logins were let through; `NaN` was accepted as a factor. The wait is now capped at `login_lockout`, and `NaN` is refused, in `identity_ldap` and `identity_builtin` (#124).

**Fixed**

- **Parallel LDAP logins of one account from one address were refused** while another of them was being checked, with the answer to a wrong password. SFTP clients such as rclone, lftp and sshfs open several connections at once, and so do services calling STS: in a test with 8 parallel SFTP logins, aursu.7 refused 47 of 80. They now wait for the login in progress: up to `login_max_waiting` (16) logins, for at most `login_max_wait` (5s), both new `identity_ldap` keys; `login_max_waiting=0` restores the old behaviour. A parallel burst of wrong passwords still reaches the LDAP server one at a time (#129).
- **An invalid value in one dynamically applied configuration subsystem could leave others unapplied at startup**, `api` among them (request limits, CORS, trusted proxies), depending on the order the server walked them in. Every subsystem is now applied, and the errors are reported together (#124).

**Changes you may notice**

- **`mc admin update` works again** (#118). The server reads the release information from `https://aursu.github.io/server/minio/release/<os>-<arch>/minio.sha256sum`, downloads `minio-<os>-<arch>` from this repository's GitHub Release, and checks its SHA-256 and its minisign signature with the release key `RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16` before it replaces the binary and restarts. The signature check is always on; `MINIO_UPDATE_MINISIGN_PUBKEY` can name another key. A custom update URL still takes a mirror in the `dl.min.io` layout, and its binary must be signed too. Before, the server looked for updates on `dl.min.io`, which no longer answers. Servers running aursu.7 or older update with this mechanism from aursu.8 on; replace them once by hand.
- **The bundled `mc`** is aursu/mc `RELEASE.2026-12-01T13-56-00Z.aursu.4` (#123): `mc update` works for downloaded `mc` binaries, from the same site and with the same key. Inside the container image, `mc update` names the `docker pull` command for the new image.

**Upgrade notes**

- **SFTP and FTP behind a load balancer or source NAT.** The servers see the TCP peer as the client address (there is no PROXY protocol support). When all clients arrive from one address, failed logins on 10 accounts lock every account out from that address for 15 minutes, the root user included. Keep the client address (for example `externalTrafficPolicy: Local` in Kubernetes, or transparent proxying), or set `login_max_accounts_per_address=0` in `identity_builtin`. LDAP logins over SFTP and FTP have behaved so since aursu.2.
- **Going back to aursu.7 or upstream:** a configuration exported from aursu.8 (`mc admin config export`) has an `identity_builtin` line, which older servers refuse to import ("unknown sub-system") until it is removed. The configuration the server stores downgrades without this.

**Dependencies**

- The `mc` code built into the server for the console is aursu/mc aursu.4 as well (#123).
- The console is aursu/console `e5e512c34` (#130): the web app's build dependencies no longer include a `tar` with known advisories. The console's code and its UI are unchanged.
- The debugging tools under `docs/debugging` and the S3 Zip example are brought up to date (#121); they are not part of the server.
