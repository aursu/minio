console users can no longer claim another client address, mc support commands without SUBNET, documentation links to the fork

aursu.6 plus:

**Security**

- **A console user could claim any client address.** The embedded console took the client address from the request's `X-Forwarded-For`, `X-Real-IP` or `Forwarded` header, from anyone, and passed it to the server, which trusted it. A user whose policy allows access only from certain addresses (`aws:SourceIp`) could therefore get that access through the console by sending an allowed address in one of these headers, and the audit log recorded the claimed address. The console now sees the client the S3 API sees: the connection's address, or the address a trusted proxy reports (`api trusted_proxies`, `api trusted_proxy_header`) (#112). Every earlier aursu release has this defect.

**Fixed**

- With `api trusted_proxy_header` set to `x-real-ip` or `forwarded`, console users were seen as 127.0.0.1, so `aws:SourceIp` conditions refused them and the audit log lost their address (#112).

**Changes you may notice**

- **`mc support perf`, `diag`, `profile`, `inspect` and `top`** in the bundled `mc` work without a SUBNET registration and save their reports locally; help no longer mentions SUBNET (#111, aursu/mc `RELEASE.2026-11-30T20-44-49Z.aursu.2`). Before, `mc support perf drive` refused to run: "Please register the cluster first".
- **Links point at the fork.** The startup `Docs:` and `CLI:` lines, the update notice on Kubernetes, configuration error hints and the Helm chart's notes now link to the fork's documentation at https://aursu.github.io/minio/ instead of `docs.min.io`, which redirects to another product's manual. "Unexpected error" messages point to https://github.com/aursu/minio/issues instead of MinIO's Slack (#114).

**Downloads**

- **Linux binaries** for `amd64` and `arm64` are attached to the release: `minio-linux-amd64` and `minio-linux-arm64`, each with a `.sha256sum` file and a minisign signature (`.minisig`, public key `RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16`). `minio-linux-amd64` is the same file as `/usr/bin/minio` in the container image. The newest release is always at `https://github.com/aursu/minio/releases/latest/download/minio-linux-<arch>` (#116).

**Dependencies**

- The bundled `mc` is aursu/mc `RELEASE.2026-12-01T08-16-46Z.aursu.3` (etcd client 3.6.17), and the `mc` code built into the server for the console now comes from the same release instead of upstream's archived repository (#113). The console is aursu/console `d967c7d09` (#112).
