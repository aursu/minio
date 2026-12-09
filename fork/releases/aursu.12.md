minio --version is one line; the bundled mc runs support inspect in the image

aursu.11 plus:

**Changes you may notice**

- **`minio --version` (and `minio -v`) prints one line** (#178): `minio version <tag> (commit-id=<commit>); go1.27.4 linux/amd64`. The Go runtime, before a line of its own (`Runtime: …`), follows the commit. `minio -vv` prints the first two lines of the old output (the version and `Runtime: …`), **`minio -vvv` prints the old four lines byte for byte**, and the license and copyright lines are behind a new flag: `minio -v --copyright` adds them to the one line, `minio --copyright` prints only them. The flags are top-level only; `minio server` is unchanged. **Corrected:** in this release an unknown sub-command (`minio servr /data`) prints the help and exits 0 instead of 1, and `-vv`, `-vvv` or `--copyright` given with a sub-command run it and ignore the flag; fixed in aursu.13.
- **The bundled `mc` is aursu/mc `RELEASE.2026-12-09T11-44-12Z.aursu.6`** (#179). Its `--version` changed the same way (`mc -vvv` prints its old output), and its madmin-go and msgp are the versions the server uses.

**Fixed**

- **`mc support inspect` works in this image** (#179, aursu/mc #27). It used to exit with "Failed to enable autocompletion. Cannot determine shell type and no SHELL environment variable found" before sending a request: the image has no `ps` and nothing exports `SHELL`, whether `mc` is started with `docker exec` or from a shell in the container.

**Upgrade notes**

- **Scripts that read more than the release tag from `minio --version` or `mc --version`** (the second line, or the first line matched exactly) switch to `-vvv`, which prints the old output. The tag stays the third word of the first line.
