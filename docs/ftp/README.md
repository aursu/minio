# MinIO FTP/SFTP Server

MinIO natively supports FTP/SFTP protocol, this allows any ftp/sftp client to upload and download files.

Currently supported `FTP/SFTP` operations are as follows:

| ftp-client commands | supported |
|:-------------------:|:----------|
| get                 | yes       |
| put                 | yes       |
| ls                  | yes       |
| mkdir               | yes       |
| rmdir               | yes       |
| delete              | yes       |
| append              | no        |
| rename              | no        |

MinIO supports following FTP/SFTP based protocols to access and manage data.

- Secure File Transfer Protocol (SFTP) – Defined by the Internet Engineering Task Force (IETF) as an
  extended version of SSH 2.0, allowing file transfer over SSH and for use with Transport Layer
  Security (TLS) and VPN applications.

- File Transfer Protocol over SSL/TLS (FTPS) – Encrypted FTP communication via TLS certificates.

- File Transfer Protocol (FTP) – Defined by RFC114 originally, and replaced by RFC765 and RFC959
  unencrypted FTP communication (Not-recommended)

## Scope

- All IAM Credentials are allowed access excluding rotating credentials, rotating credentials
  are not allowed to login via FTP/SFTP ports, you must use S3 API port for if you are using
  rotating credentials.

- Access to bucket(s) and object(s) are governed via IAM policies associated with the incoming
  login credentials.

- Allows authentication and access for all
  - Built-in IDP users and their respective service accounts
  - LDAP/AD users and their respective service accounts
  - OpenID/OIDC service accounts

- On versioned buckets, FTP/SFTP only operates on latest objects, if you need to retrieve
  an older version you must use an `S3 API client` such as [`mc`](https://github.com/aursu/mc).

- All features currently used by your buckets will work as is without any changes
  - SSE (Server Side Encryption)
  - Replication (Server Side Replication)

## Prerequisites

- It is assumed you have users created and configured with relevant access policies, to start with
  use basic "readwrite" canned policy to test all the operations before you finalize on what level
  of restrictions are needed for a user.

- No "admin:*" operations are needed for FTP/SFTP access to the bucket(s) and object(s), so you may
  skip them for restrictions.

## Usage

Start MinIO in a distributed setup, with 'ftp/sftp' enabled.

```
minio server http://server{1...4}/disk{1...4}
   --ftp="address=:8021" --ftp="passive-port-range=30000-40000" \
   --sftp="address=:8022" --sftp="ssh-private-key=/home/miniouser/.ssh/id_rsa"
...
...
```

Following example shows connecting via ftp client using `minioadmin` credentials, and list a bucket named `runner`:

```
ftp localhost -P 8021
Connected to localhost.
220 Welcome to MinIO FTP Server
Name (localhost:user): minioadmin
331 User name ok, password required
Password:
230 Password ok, continue
Remote system type is UNIX.
Using binary mode to transfer files.
ftp> ls runner/
229 Entering Extended Passive Mode (|||39155|)
150 Opening ASCII mode data connection for file list
drwxrwxrwx 1 nobody nobody            0 Jan  1 00:00 chunkdocs/
drwxrwxrwx 1 nobody nobody            0 Jan  1 00:00 testdir/
...
```

Following example shows how to list an object and download it locally via `ftp` client:

```
ftp> ls runner/chunkdocs/metadata
229 Entering Extended Passive Mode (|||44269|)
150 Opening ASCII mode data connection for file list
-rwxrwxrwx 1 nobody nobody           45 Apr  1 06:13 chunkdocs/metadata
226 Closing data connection, sent 75 bytes
ftp> get
(remote-file) runner/chunkdocs/metadata
(local-file) test
local: test remote: runner/chunkdocs/metadata
229 Entering Extended Passive Mode (|||37785|)
150 Data transfer starting 45 bytes
	45        3.58 KiB/s
226 Closing data connection, sent 45 bytes
45 bytes received in 00:00 (3.55 KiB/s)
...
```


Following example shows connecting via sftp client using `minioadmin` credentials, and list a bucket named `runner`:

```
sftp -P 8022 minioadmin@localhost
minioadmin@localhost's password:
Connected to localhost.
sftp> ls runner/
chunkdocs  testdir
```

Following example shows how to download an object locally via `sftp` client:

```
sftp> get runner/chunkdocs/metadata metadata
Fetching /runner/chunkdocs/metadata to metadata
metadata                                                                                                                                                                       100%  226    16.6KB/s   00:00
sftp>
```

## Advanced options

### Change default FTP port

Default port '8021' can be changed via

```
--ftp="address=:3021"
```

### Change FTP passive port range

By default FTP requests OS to give a free port automatically, however you may want to restrict
this to specific ports in certain restricted environments via

```
--ftp="passive-port-range=30000-40000"
```

### Change default SFTP port

Default port '8022' can be changed via

```
--sftp="address=:3022"
```

### TLS (FTP)

Unlike SFTP server, FTP server is insecure by default. To operate under TLS mode, you need to provide certificates via

```
--ftp="tls-private-key=path/to/private.key" --ftp="tls-public-cert=path/to/public.crt"
```

> NOTE: if MinIO distributed setup is already configured to run under TLS, FTP will automatically use the relevant
> certs from the server certificate chain, this is mainly to add simplicity of setup. However if you wish to terminate
> TLS certificates via a different domain for your FTP servers you may choose the above command line options.


### Custom Algorithms (SFTP)

Custom algorithms can be specified via command line parameters.
Algorithms are comma separated. 
Note that valid values does not in all cases represent default values.

`--sftp=pub-key-algos=...` specifies the supported client public key
authentication algorithms. Note that this doesn't include certificate types
since those use the underlying algorithm. This list is sent to the client if
it supports the server-sig-algs extension. Order is irrelevant.

Valid values
```
ssh-ed25519
sk-ssh-ed25519@openssh.com
sk-ecdsa-sha2-nistp256@openssh.com
ecdsa-sha2-nistp256
ecdsa-sha2-nistp384
ecdsa-sha2-nistp521
rsa-sha2-256
rsa-sha2-512
ssh-rsa
ssh-dss
```

`--sftp=kex-algos=...` specifies the supported key-exchange algorithms in preference order.

Valid values: 

```
curve25519-sha256
curve25519-sha256@libssh.org
ecdh-sha2-nistp256
ecdh-sha2-nistp384
ecdh-sha2-nistp521
diffie-hellman-group14-sha256
diffie-hellman-group16-sha512
diffie-hellman-group14-sha1
diffie-hellman-group1-sha1
```

`--sftp=cipher-algos=...` specifies the allowed cipher algorithms. 
If unspecified then a sensible default is used.

Valid values: 
```
aes128-ctr
aes192-ctr
aes256-ctr
aes128-gcm@openssh.com
aes256-gcm@openssh.com
chacha20-poly1305@openssh.com
arcfour256
arcfour128
arcfour
aes128-cbc
3des-cbc
```

`--sftp=mac-algos=...` specifies a default set of MAC algorithms in preference order.
This is based on RFC 4253, section 6.4, but with hmac-md5 variants removed because they have 
reached the end of their useful life.

Valid values: 

```
hmac-sha2-256-etm@openssh.com
hmac-sha2-512-etm@openssh.com
hmac-sha2-256
hmac-sha2-512
hmac-sha1
hmac-sha1-96
```

### Certificate-based authentication

`--sftp=trusted-user-ca-key=...` specifies a file containing public key of certificate authority that is trusted
to sign user certificates for authentication.

Implementation is identical with "TrustedUserCAKeys" setting in OpenSSH server with exception that only one CA
key can be defined.

If a certificate is presented for authentication and has its signing CA key is in this file, then it may be
used for authentication for any user listed in the certificate's principals list. 

Note that certificates that lack a list of principals will not be permitted for authentication using trusted-user-ca-key.
For more details on certificates, see the CERTIFICATES section in ssh-keygen(1).

## Login limits for built-in accounts

Password guessing over SFTP and FTP is limited for the accounts MinIO keeps itself: built-in IDP users, service accounts (of any user, LDAP users included) and the root user. LDAP user passwords are limited by `identity_ldap` instead (see [LDAP login limits](../sts/ldap.md#login-limits)); both subsystems use the same keys and defaults.

The limits are the `identity_builtin` configuration subsystem. It is dynamic: a change applies at once, without a restart.

```
mc admin config set myminio identity_builtin login_max_failures=5 login_lockout=30m
mc admin config get myminio identity_builtin
```

Each key can also be set from the environment, as `MINIO_IDENTITY_BUILTIN_<KEY>`, for example `MINIO_IDENTITY_BUILTIN_LOGIN_MAX_FAILURES=5`; the environment wins over the stored configuration.

| Key | Default | Meaning |
|---|---|---|
| `login_backoff` | `1s` | wait after a failed login before the same account may try again from the same client address |
| `login_backoff_factor` | `2` | factor the wait grows by after every further failure in a row; 1 keeps it at `login_backoff` |
| `login_max_failures` | `10` | failed logins in a row that lock the account out for that client address; 0 turns this limit off |
| `login_lockout` | `15m` | how long a lockout lasts; failures are also forgotten this long after the last wait ended; `0s` forgets the failures at once, which turns this limit off in effect |
| `login_max_accounts_per_address` | `10` | different accounts that may fail from one client address within `login_address_lockout` before the address is locked out for every account; 0 turns this limit off |
| `login_address_lockout` | `15m` | how long an address lockout lasts, and how long a failed account counts against its address; `0s` forgets the failures at once, which turns this limit off in effect |
| `login_max_failures_per_account` | `100` | failed logins of one account, from any client addresses, within `login_account_window` that lock the account out for every address for `login_account_window`; 0 turns this limit off |
| `login_account_window` | `15m` | the window `login_max_failures_per_account` counts in, and how long the account lockout lasts; `0s` forgets the failures at once, which turns this limit off in effect |

With the defaults, one address gets at most 10 tries per account in about 24 minutes: 511 s of waits, then a 15-minute lockout. Set all three `login_max_*` keys to 0 to turn the limits off.

- **The account** is the access key; **the client address** is the peer of the SFTP or FTP connection. IPv6 addresses count per /64.
- **Behind a load balancer or NAT, every client has one address.** The SFTP and FTP servers take the address from the TCP connection; they do not read the PROXY protocol, and `api trusted_proxies` applies to HTTP only. Behind source NAT (a Kubernetes `Service` with `externalTrafficPolicy: Cluster`, HAProxy or nginx `stream` without transparent proxying, a shared NAT gateway) all clients share the balancer's address: failures on `login_max_accounts_per_address` different accounts then lock out every account, the root user included, for `login_address_lockout`, and one account's failures lock it out for all its users. Keep the client address (`externalTrafficPolicy: Local`, transparent proxying), or set `login_max_accounts_per_address=0` and raise `login_max_failures` where it cannot be kept. LDAP logins over SFTP and FTP behave the same.
- **A refused login looks like a wrong password,** even when the password is right: a distinct answer would tell that the account exists, since only existing accounts are locked out. The start of each lockout is written to the server log as a warning, with the access key and the address; refusals are not logged.
- **Only password attempts count.** SFTP public keys that no trusted CA signed (see [Certificate-based authentication](#certificate-based-authentication)) are refused without counting, because clients offer their keys before they ask for a password. Unknown accounts are not counted: they have no password to guess.
- **The lockout is on SFTP and FTP only.** A locked-out account, the root user included, keeps working over the S3 API and the Console.
- **Anyone who knows an access key can lock it out for their own address only;** other addresses are not affected. The exception is `login_max_failures_per_account`: guessers with enough addresses can keep an account locked for everyone, so it is set high.
- **The servers of a cluster count together.** Each server sends the failures it sees, and the successes that clear failures, to the others every 100 ms, so tries spread over the servers by a load balancer count as on one server; each server logs the lockouts it starts, those started by the failures of others included. Sharing is best effort: a server that is down or unreachable misses the failures of that time and counts the ones it sees itself; a login never waits for it. The limits are kept in memory: a restart, or a change of the limits, forgets them; applying the same limits again keeps them. Their memory is bounded: a limiter keeps at most 50000 accounts at addresses, 50000 addresses and 50000 accounts; when a table is full, the entries that hold no wait or lockout go first, and when only waits and lockouts are left, a new entry is not counted in that table and the server logs a warning; such a table is checked for room again at most once a second. The largest is the account table: 50000 known accounts under attack at once take about 200 MiB at the default `login_max_failures_per_account` of 100, and in proportion more when it is raised.
