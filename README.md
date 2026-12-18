> [!NOTE]
> **`aursu/minio` is an actively maintained security and dependency fork of MinIO Community Edition.**
>
> Upstream `minio/minio` ended Community Edition maintenance and withdrew public binary and Docker Hub (`minio/minio`) distributions.
> This fork continues from upstream `RELEASE.2025-10-15T17-29-55Z` with Go toolchain updates, dependency and security patches, prebuilt container images (`ghcr.io/aursu/minio`), and the full embedded web Console restored via [`aursu/console`](https://github.com/aursu/console).

---

# MinIO Quickstart Guide

[![license](https://img.shields.io/badge/license-AGPL%20V3-blue)](LICENSE)

[![MinIO](.github/logo.svg)](https://github.com/aursu/minio)

MinIO is a high-performance, S3-compatible object storage solution released under the GNU AGPL v3.0 license.
Designed for speed and scalability, it powers AI/ML, analytics, and data-intensive workloads with industry-leading performance.

- S3 API Compatible – Seamless integration with existing S3 tools
- Built for AI & Analytics – Optimized for large-scale data pipelines
- High Performance – Ideal for demanding storage workloads

This README provides instructions for running prebuilt container images, building container images or binaries from source, and verifying your MinIO deployment.
For detailed fork changes, verification results, and release notes, see [`fork/reports/`](fork/reports) and [`fork/notes/`](fork/notes).

## MinIO is Open Source Software

MinIO is Open Source software licensed under the GNU AGPLv3 license. You are encouraged to inspect, modify, build, and redistribute MinIO under the terms of AGPLv3.

All usage of MinIO in your application stack requires validation against AGPLv3 obligations, which include but are not limited to the release of modified code to the community from which you have benefited. Any commercial/proprietary usage of the AGPLv3 software, including repackaging or reselling services/features, is done at your own risk.

The AGPLv3 provides no obligation by any party to support, maintain, or warranty the original or any modified work.
Support for this fork is provided on a best-effort basis through [GitHub](https://github.com/aursu/minio).

## Distribution & Installation Options

Because upstream withdrew `dl.min.io` downloads (HTTP 410) and `minio/minio` images on Docker Hub, this fork provides four supported ways to run MinIO:

1. **Pull prebuilt container images** from GitHub Container Registry (`ghcr.io/aursu/minio`) — includes `minio` and [`mc`](https://github.com/aursu/mc)
2. **Download a prebuilt Linux binary** from [GitHub Releases](#download-a-release-binary) (`amd64`, `arm64`; since `aursu.7`)
3. **Build a Docker image from source** using `Dockerfile.release` (no local Go toolchain required) or `Dockerfile` (from a local binary)
4. **Compile from source** by cloning `https://github.com/aursu/minio`

See [GitHub Releases](https://github.com/aursu/minio/releases) for tagged fork releases (`RELEASE.*.aursu.*`). Upstream historical release notes remain archived at [upstream releases](https://github.com/minio/minio/releases).

## Run from Container Image

Pull and run the latest `aursu/minio` container image (`linux/amd64`, built from `Dockerfile.release` with `minio` and `mc` bundled):

```sh
docker run -p 9000:9000 -p 9001:9001 \
  -v /mnt/data:/data \
  -e MINIO_ROOT_USER=minioadmin \
  -e MINIO_ROOT_PASSWORD=minioadmin \
  ghcr.io/aursu/minio:latest server /data --console-address :9001
```

From `aursu.16` on, the image does not start without root credentials: set `MINIO_ROOT_USER` and `MINIO_ROOT_PASSWORD`, or mount the files `/run/secrets/access_key` and `/run/secrets/secret_key`. Choose your own values for anything but a local test.

Pin a specific release tag (`ghcr.io/aursu/minio:RELEASE.<time>.aursu.<N>`, the tag of a [release](https://github.com/aursu/minio/releases)) in production deployments instead of `:latest`.

## Download a Release Binary

Every release from `aursu.7` on attaches `minio-linux-amd64` and `minio-linux-arm64` to its [GitHub Release](https://github.com/aursu/minio/releases), each with a `.sha256sum` file and a [minisign](https://jedisct1.github.io/minisign/) signature (`.minisig`). The newest release is always at `https://github.com/aursu/minio/releases/latest/download/minio-linux-<arch>`. Verify the signature with the fork's release key:

```sh
curl -fLO https://github.com/aursu/minio/releases/latest/download/minio-linux-amd64
curl -fLO https://github.com/aursu/minio/releases/latest/download/minio-linux-amd64.minisig
minisign -Vm minio-linux-amd64 -P RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16
```

From `aursu.8` on, a server installed from these binaries updates itself with `mc admin update ALIAS`: it reads the release information from `https://aursu.github.io/server/minio/release/<os>-<arch>/minio.sha256sum`, downloads the binary from the GitHub Release and checks its SHA-256 and its minisign signature with the same key before it replaces itself. Servers running `aursu.7` or older are replaced by hand once. A server installs only a binary whose signature names its own platform and a newer release. It accepts an update URL other than the default feed only under a prefix listed in `MINIO_UPDATE_MIRROR_URLS` (fork note 183).

## Build Docker Image

### Option A: Self-contained build (`Dockerfile.release`)

[`Dockerfile.release`](Dockerfile.release) compiles `minio` from source inside Docker (with Go 1.27.5) and bundles `mc` from `aursu/mc` onto Rocky Linux 9 UBI Micro:

```sh
docker build -f Dockerfile.release -t myminio:minio .
```

### Option B: Package a local binary (`Dockerfile`)

[`Dockerfile`](Dockerfile) expects a locally compiled `minio` binary in the repository root. First [build MinIO from source](#install-from-source) so `./minio` exists, then run:

```sh
docker build -t myminio:minio .
```

### Run the built image

```sh
docker run -p 9000:9000 -p 9001:9001 myminio:minio server /data --console-address :9001
```

Complete documentation for building Docker containers, managing custom images, or loading images into orchestration platforms is out of scope for this README.
You can modify [`Dockerfile`](Dockerfile), [`Dockerfile.release`](Dockerfile.release), and [`dockerscripts/docker-entrypoint.sh`](dockerscripts/docker-entrypoint.sh) as needed for your environment.

See the [MinIO Container](https://github.com/aursu/docs/blob/main/source/operations/deployments/baremetal-deploy-minio-as-a-container.rst) documentation for more guidance on running MinIO within a container image.

## Install from Source

Use the following commands to compile and run a MinIO server from source.
If you do not have a working Go environment, follow [How to install Go](https://go.dev/doc/install). Minimum Go version in [`go.mod`](go.mod) is `go 1.26.0` (toolchain `go1.27.5` on [go.dev/dl](https://go.dev/dl/)).

> [!IMPORTANT]
> Do **not** use `go install github.com/minio/minio@latest`: `go.mod` retains the upstream module path, so `go install` fetches the archived upstream repository rather than `aursu/minio`. Clone this repository and build locally instead.

```sh
git clone https://github.com/aursu/minio.git
cd minio
CGO_ENABLED=0 go build -tags kqueue -trimpath -o minio .
```

Or use the [`Makefile`](Makefile):

```sh
make build
```

You can also cross-compile using `GOOS` and `GOARCH`. For example:

```sh
env CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags kqueue -trimpath -o minio .
```

Start MinIO by running `./minio server PATH` where `PATH` is an empty folder on your local filesystem:

```sh
./minio server /tmp/minio --console-address :9001
```

The MinIO deployment starts using default root credentials `minioadmin:minioadmin`.
You can test the deployment using the MinIO Console, an embedded web-based object browser built into MinIO Server (`aursu/console`).
Point a web browser running on the host machine to <http://127.0.0.1:9001> (or <http://127.0.0.1:9000> if `--console-address` is omitted) and log in with the root credentials.
You can use the Console to create buckets, upload objects, and manage the MinIO server.

You can also connect using any S3-compatible tool, such as the MinIO Client [`mc`](https://github.com/aursu/mc) command-line tool:

```sh
mc alias set local http://127.0.0.1:9000 minioadmin minioadmin
mc admin info local
```

See [Test using MinIO Client `mc`](#test-using-minio-client-mc) for more information on using the `mc` command-line tool.
For application developers, see [MinIO SDKs](https://github.com/aursu/docs/blob/main/source/developers/minio-drivers.rst) to view MinIO SDKs for supported languages.

> [!NOTE]
> The AGPLv3 license provides no warranties or liabilities for production usage. Validate upgrades and backups against your workload before deploying.

## Install using Helm Charts

There are two paths for installing MinIO onto Kubernetes infrastructure:

- Use the MinIO Operator: this fork's build is [`aursu/operator`](https://github.com/aursu/operator) (tags `v7.1.1-aursu.<N>`, images `ghcr.io/aursu/minio/operator` and `ghcr.io/aursu/minio/operator-sidecar`; new tenants default to a release of this fork). Install it as its [installation guide](https://github.com/aursu/operator/blob/master/fork/install.md) describes.
- Use the community-maintained [Helm charts](helm/minio)

See the [MinIO Kubernetes Documentation](https://github.com/aursu/docs/blob/main/source/operations/deployments/kubernetes.rst) for general guidance on deploying using the Operator.
The community Helm chart has instructions in its [chart README](helm/minio/README.md); its default image is a release of this fork (`ghcr.io/aursu/minio`).

## Test MinIO Connectivity

### Test using MinIO Console

MinIO Server comes with an embedded web-based object browser.
If you started MinIO with `--console-address :9001`, point your web browser to <http://127.0.0.1:9001>.

> [!NOTE]
> When `--console-address` is omitted, MinIO binds the Console to a random port and browser requests to port `9000` redirect to it. Use `--console-address` to pin a specific interface and port.

### Test using MinIO Client `mc`

`mc` provides a modern alternative to UNIX commands like `ls`, `cat`, `cp`, `mirror`, and `diff`. It supports filesystems and Amazon S3-compatible object storage services.

The following commands set a local alias, validate server info, create a bucket, copy data to that bucket, and list the contents of the bucket:

```sh
mc alias set local http://127.0.0.1:9000 minioadmin minioadmin
mc admin info local
mc mb local/data
mc cp ~/Downloads/mydata local/data/
mc ls local/data/
```

Follow the MinIO Client [Quickstart Guide](https://github.com/aursu/docs/blob/main/source/reference/minio-mc.rst) for further instructions, or see [`aursu/mc`](https://github.com/aursu/mc) for the fork's client builds.

## Explore Further

- [Fork Release Reports](fork/reports) and [Engineering Notes](fork/notes)
- [In-Repository Documentation](docs) (`config`, `distributed`, `erasure`, `resiliency`, `security`)
- [The MinIO documentation sources](https://github.com/aursu/docs/blob/main/source/index.rst)
- [MinIO Erasure Code Overview](https://github.com/aursu/docs/blob/main/source/operations/concepts/erasure-coding.rst)
- [Use `mc` with MinIO Server](https://github.com/aursu/docs/blob/main/source/reference/minio-mc.rst)
- [Use `minio-go` SDK with MinIO Server](https://github.com/aursu/docs/blob/main/source/developers/go/minio-go.rst)

## Contribute to MinIO Project

Please follow the [Contributor's Guide](CONTRIBUTING.md) and review [`CLAUDE.md`](CLAUDE.md) for fork conventions before opening pull requests.

## License

- MinIO source is licensed under the [GNU AGPLv3](LICENSE).
- MinIO [documentation](docs) is licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
- [License Compliance](COMPLIANCE.md)
