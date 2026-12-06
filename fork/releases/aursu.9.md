The servers of a cluster count login failures together; fan-out uploads keep to what a plain upload may do; memory reserved by lengths from peers and drives is bounded; heal deletes only with --remove

aursu.8 plus:

**Security**

- **The servers of a cluster count failed logins together** (#137). Before, each server counted only the logins it received, so behind a load balancer a guesser got up to N × `login_max_failures` tries on N servers. Each server now sends the failures its `identity_ldap` and `identity_builtin` limits record, and the successes that clear them, to the other servers every 100 ms, and they count them as their own. Sharing is best effort: if a peer is slow or down, each server logs it and goes on with its own count; it never refuses a login or makes one wait because of it. Measured with the default limits, a guesser on one account from one address gets 15 tries on 15 servers instead of 150. A server logs the lockouts it starts, including those started by failures from other servers (#145, #151). See [Login limits for built-in accounts](https://github.com/aursu/minio/blob/master/docs/ftp/README.md#login-limits-for-built-in-accounts).
- **The login limits keep a lockout and forget old failures** (#141, #145, #151). A failure that arrived during a lockout could replace it with a 1 s wait; it no longer does. A failure shared by another server after a long pause counts as the first of a new row, as a local one does, instead of adding to failures from hours before.
- **The login limit tables are bounded** (#138): each holds at most 50000 entries. A full table drops expired and then the oldest entries that hold no wait or lockout; when nothing can go, the new login is allowed and a warning is logged at most once a minute. Before, a guesser trying many accounts or addresses grew the tables without limit.
- **FTP refuses temporary (STS) credentials at login** (#136), as SFTP does. Before, FTP accepted the login and then refused every command.
- **PostPolicy fan-out uploads keep to what a plain upload may do** (#149). The entries of `x-minio-fanout-list` could set internal metadata and object-lock retention, and any other key, which GET and HEAD then sent back as a response header (`Set-Cookie`, CORS headers). A `COMPLIANCE` retention set this way could not be removed even by the root user. The permission was checked for the form's own key only, and the list was read without a size limit before the signature was checked. Now an entry's metadata takes user metadata (`x-amz-meta-*`, `x-minio-meta-*`) and `Content-Type`, `Cache-Control`, `Content-Language`, `Content-Encoding`, `Content-Disposition`, `Expires`; `s3:PutObjectFanOut` is checked for every entry's key; the list may take about 20 MiB. A request that breaks any of these is refused whole, before any object is written. Upstream MinIO has the same code. See [Fan-Out Uploads](https://github.com/aursu/minio/blob/master/docs/extensions/fan-out/README.md#limits-of-a-fan-out-request).
- **Lengths and counts that peers and drives declare no longer make a server reserve memory before the data arrives.** A server sized buffers by the length a peer or a drive wrote ahead of the data: a few bytes could make it reserve gigabytes, and a 14-byte websocket frame header claiming 1 TiB killed the process. Now memory follows the data received:
  - the msgpack decoders of the server, of madmin-go and of the hand-written decoders of `xl.meta`, its version listing, inline data, the data usage cache, listing streams and internode URL values (#140, #142, #143, #144, #147, #150);
  - the internode storage requests `AppendFile`, `DeleteVersions` and `ReadFile` (#126);
  - the internode websocket connection (#146).

  Sending such data needs the internode token or access to a drive.

**Fixed**

- **`mc admin heal` deleted objects it judged dangling even without `--remove`, and even with `--dry-run`** (#125). It now deletes them only with `--remove` and never in a dry run. Background healing and the scanner behave as before.
- **The audit record of a dangling-object deletion names each drive's error again** (#127). Its `merrs` tag was always empty.
- **A panic while reading an object, healing it, or in a storage call with a deadline fails that request instead of the server** (#128). It is logged with its stack.
- **A server could exit at startup when a peer started while it saved the pool metadata** (#139). It now retries.

**Changes you may notice**

- **The `.sha256sum` files of the release binaries name the asset** (#134): `sha256sum -c minio-linux-amd64.sha256sum` checks the downloaded file as it is named, without renaming it to `minio` first. The files of older releases are not changed.
- **The bundled `mc`** is aursu/mc `RELEASE.2026-12-05T17-47-52Z.aursu.5` (#152): `mc admin prometheus metrics --json` no longer panics.

**Upgrade notes**

- **`mc admin heal` scripts that relied on the deletion of dangling objects** need `--remove` now.
- **Fan-out clients that put other keys in an entry's metadata** (a bare `color`, any `x-amz-*` or `x-minio-*` key other than user metadata) get `InvalidArgument` now; use `x-amz-meta-*`.
- **During a rolling upgrade from aursu.8**, the older servers neither send nor receive shared login failures; each server logs one error per older peer. Upgrading all servers at once, as MinIO recommends, avoids it.

**Dependencies**

- `github.com/tinylib/msgp` is replaced by `github.com/aursu/msgp v1.6.5-aursu.2`, and `github.com/minio/madmin-go/v3` by `github.com/aursu/minio-madmin-go/v3 v3.0.110-aursu.1`: the same versions with the bounded decoders (#140, #143, #144).
- The `mc` code built into the server for the console is aursu/mc `RELEASE.2026-12-05T17-47-52Z.aursu.5` as well (#152).
- The console is aursu/console `5fffb7b1d` (#152): its `mc` requirement moves to the same release. The console's code and its UI are unchanged.
