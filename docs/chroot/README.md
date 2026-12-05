# Deploy MinIO on Chrooted Environment

Chroot allows user based namespace isolation on many standard Linux deployments.

## 1. Prerequisites

- Familiarity with [chroot](https://man7.org/linux/man-pages/man2/chroot.2.html)
- Chroot installed on your machine.

## 2. Install MinIO in Chroot

> **Note:** Upstream MinIO community edition no longer provides pre-compiled binaries. This fork attaches Linux binaries (`minio-linux-amd64`, `minio-linux-arm64`) to its [GitHub Releases](https://github.com/aursu/minio/releases); see the [top-level README](../../README.md#download-a-release-binary).

Build MinIO from this repository's source and install it in the chroot directory (`go install github.com/minio/minio@latest` would fetch the archived upstream module, since `go.mod` keeps the upstream module path):

```sh
# Build MinIO from source
git clone https://github.com/aursu/minio.git
cd minio
CGO_ENABLED=0 go build -tags kqueue -trimpath -o minio .

# Create the bin directory in your chroot
mkdir -p /mnt/export/${USER}/bin

# Copy the built binary to the chroot directory
cp minio /mnt/export/${USER}/bin/minio
chmod +x /mnt/export/${USER}/bin/minio
```

Alternatively, if you have an existing legacy binary, you can still use it, but note that it will not receive updates.

Bind your `proc` mount to the target chroot directory

```
sudo mount --bind /proc /mnt/export/${USER}/proc
```

## 3. Run Standalone MinIO in Chroot

### GNU/Linux

```sh
sudo chroot --userspec username:group /mnt/export/${USER} /bin/minio --config-dir=/.minio server /data

Endpoint:  http://192.168.1.92:9000  http://65.19.167.92:9000
AccessKey: MVPSPBW4NP2CMV1W3TXD
SecretKey: X3RKxEeFOI8InuNWoPsbG+XEVoaJVCqbvxe+PTOa
...
...
```

Instance is now accessible on the host at port 9000, proceed to access the Web browser at <http://127.0.0.1:9000/>

## Explore Further

- [MinIO Erasure Code Overview](https://github.com/aursu/docs/blob/main/source/operations/concepts/erasure-coding.rst)
- [Use `mc` with MinIO Server](https://github.com/aursu/docs/blob/main/source/reference/minio-mc.rst)
- [Use `aws-cli` with MinIO Server](https://github.com/aursu/docs/blob/main/source/integrations/aws-cli-with-minio.md)
- [Use `minio-go` SDK with MinIO Server](https://github.com/aursu/docs/blob/main/source/developers/go/minio-go.rst)
- [The MinIO documentation website](https://github.com/aursu/docs/blob/main/source/index.rst)
