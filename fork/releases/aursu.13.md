minio server --check-config; a PostPolicy upload needs no s3:PutObjectRetention for the default retention; unknown sub-commands and version flags with a sub-command exit 1

aursu.12 plus:

**New**

- **`minio server --check-config`** (#189) checks the configuration a start would use, then exits without starting. Give it the same arguments and environment as the server. It runs the start-up checks of the environment (a `MINIO_CONFIG_ENV_FILE` file included), the drive layout, the addresses, TLS, KMS, the root credentials and every configuration subsystem. It opens no drive, binds no port, writes nothing, resolves no name and connects to nothing, so it can run in a container of its own. It prints one JSON line on stdout and exits 0 when the configuration is valid, 2 when it is not, and 1 when the check could not run:
  `{"check":"config","result":"invalid","findings":[{"subsystem":"storage_class","keys":["MINIO_STORAGE_CLASS_STANDARD"],"effect":"fatal"}]}`. A finding names the variables or flags involved, never their values. `effect` says whether a real start would exit (`fatal`) or run without the setting (`ignored`). It checks the environment over the defaults, not the configuration stored on the drives, and not whether identity providers, LDAP, etcd or notification targets can be reached. It is made for aursu/operator, to check a new configuration before a tenant's servers are restarted.

**Fixed**

- **A PostPolicy upload (POST) to a bucket with a default retention no longer needs `s3:PutObjectRetention`** (#182). From aursu.11 such a POST, plain or fan-out, was refused with 403 `AccessDenied` unless the uploader had that permission, while a PUT, CopyObject or multipart upload by the same user passed and got the default retention. A POST now gets the bucket's default retention as a PUT does.
- **An unknown sub-command exits 1 again** (#183, #185). In aursu.12 `minio bogus`, `minio servr /data` and `minio help` printed the help and exited 0. They again report "‘bogus’ is not a minio sub-command" (with "Did you mean" where a sub-command is close) and exit 1. `minio ""`, as from `minio "$CMD"` with `CMD` unset, also exits 1 now; it printed a help text and exited 0.
- **`-vv`, `-vvv` and `--copyright` no longer start a server** (#183, #185). In aursu.12 `minio -vv server /data` ran `server` and ignored the flag. See the next section.
- **OpenID with a stored key it does not know fails to start again** (#184). From aursu.11 a stored `identity_openid` key that OpenID does not know (a misspelt `role_policy`, for example) was dropped before OpenID checked its keys, so OpenID started, with the claim-based policy, instead of failing with "found invalid keys". `mc admin config set` cannot store such a key; it comes from a hand-edited or imported configuration.

**Changes you may notice**

- **Every version flag given with a sub-command or argument exits 1** (#183, #185): "‘server’: -v, -vv, -vvv and --copyright take no sub-command or argument". This includes `-v` and `--version`: `minio -v server /data` printed the version and exited 0 without starting the server, as upstream MinIO does; it now exits 1. Without a sub-command the output is unchanged. In `minio -h`, `--version, -v` is listed before `--help`.
- **The bundled `mc` is aursu/mc `RELEASE.2026-12-10T01-45-37Z.aursu.7`** (#187). The same rule holds there: `mc -v ls` exits 1 with "`ls`: -v, -vv, -vvv and --copyright take no command or argument". `mc -vv`, `-vvv` and `--copyright` no longer create `~/.mc`, so they work with a read-only home.

**Upgrade notes**

- **If you granted `s3:PutObjectRetention` to uploaders because the aursu.11 text advised it, revoke it.** A POST does not need it any more, and it lets the holder set its own retention, COMPLIANCE included, on new versions.
- **Scripts or unit files that pass a version flag together with a sub-command** (`minio -v server …`) now fail with exit 1; pass the flag alone.

**Documentation**

- The aursu.11 and aursu.12 release texts are corrected, with the corrections marked (#182, #183, #186): the `s3:PutObjectRetention` advice is withdrawn, and the command-line regressions of aursu.12 are named.
- The fan-out documentation says what a list of `null` or `{}` does, and no longer suggests that the entries' retention settings are applied (#184, #186).

**Dependencies**

- aursu/console `99b71a9d99f885ddc1bd7f2abc96dd880df58262` (console #40: it names mc aursu.7; no code change) and the bundled `mc` aursu.7 (#187). Nothing else moved since aursu.12.
