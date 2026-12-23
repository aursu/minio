# KMS Guide

MinIO uses a key-management-system (KMS) to support SSE-S3. If a client requests SSE-S3, or auto-encryption is enabled, the MinIO server encrypts each object with a unique object key which is protected by a master key managed by the KMS.

## Quick Start

MinIO supports multiple KMS implementations via [KES](https://aursu.github.io/minio/kes/), maintained in the fork [aursu/minio-kes](https://github.com/aursu/minio-kes) since minio/kes was archived. To try it, run a KES server in development mode next to MinIO, set the following environment variables and then start your MinIO server. If you haven't installed MinIO, yet, then follow the MinIO [install instructions](https://github.com/aursu/docs/blob/main/source/operations/deployments/baremetal-deploy-minio-on-redhat-linux.rst) first.

### 1. Start a KES server in development mode

Download the KES binary of the latest [release](https://github.com/aursu/minio-kes/releases) (`kes-linux-amd64` or `kes-linux-arm64`) with its signature, and check the signature with the fork's [minisign](https://jedisct1.github.io/minisign/) public key before you run it:

```sh
curl -fsSLO https://github.com/aursu/minio-kes/releases/download/2025-03-12T09-35-18Z.aursu.1/kes-linux-amd64
curl -fsSLO https://github.com/aursu/minio-kes/releases/download/2025-03-12T09-35-18Z.aursu.1/kes-linux-amd64.minisig
minisign -Vm kes-linux-amd64 -P RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16
install -m 0755 kes-linux-amd64 kes
./kes server --dev
```

The development server listens on `127.0.0.1:7373` with a self-signed certificate, keeps its keys in memory and prints an API key.

### 2. Set the MinIO-KES configuration

In another shell, save the development server's certificate, so MinIO can verify it, and pass the API key it printed:

```sh
openssl s_client -connect 127.0.0.1:7373 </dev/null 2>/dev/null | openssl x509 >kes.crt
export MINIO_KMS_KES_ENDPOINT=https://127.0.0.1:7373
export MINIO_KMS_KES_API_KEY=<the API key kes printed>
export MINIO_KMS_KES_CAPATH=kes.crt
export MINIO_KMS_KES_KEY_NAME=my-minio-key
```

### 3. Start the MinIO Server

```sh
export MINIO_ROOT_USER=minio
export MINIO_ROOT_PASSWORD=minio123
minio server ~/export
```

> The development server is for trying KES only: its keys are lost when it stops, and with them every object
> encrypted under them. For a deployment, run KES with a key store as in
> [KES on a MinIO Deployment](https://aursu.github.io/minio/kes/tutorials/kes-for-minio/).

## Configuration Guides

A typical MinIO deployment that uses a KMS for SSE-S3 looks like this:

```
    ┌────────────┐
    │ ┌──────────┴─┬─────╮          ┌────────────┐
    └─┤ ┌──────────┴─┬───┴──────────┤ ┌──────────┴─┬─────────────────╮
      └─┤ ┌──────────┴─┬─────┬──────┴─┤ KES Server ├─────────────────┤
        └─┤   MinIO    ├─────╯        └────────────┘            ┌────┴────┐
          └────────────┘                                        │   KMS   │
                                                                └─────────┘
```

In a given setup, there are `n` MinIO instances talking to `m` KES servers but only `1` central KMS. The most simple setup consists of `1` MinIO server or cluster talking to `1` KMS via `1` KES server.

The main difference between various MinIO-KMS deployments is the KMS implementation. The following table helps you select the right option for your use case:

| KMS                                                                                                                | Purpose                                                           |
|:-------------------------------------------------------------------------------------------------------------------|:------------------------------------------------------------------|
| [Hashicorp Vault](https://aursu.github.io/minio/kes/integrations/hashicorp-vault-keystore/)                        | Local KMS. MinIO and KMS on-prem (**Recommended**)                |
| [AWS-KMS + SecretsManager](https://aursu.github.io/minio/kes/integrations/aws-secrets-manager/)                    | Cloud KMS. MinIO in combination with a managed KMS installation   |
| [Gemalto KeySecure /Thales CipherTrust](https://aursu.github.io/minio/kes/integrations/thales-ciphertrust/)        | Local KMS. MinIO and KMS On-Premises.                             |
| [Google Cloud Platform SecretManager](https://aursu.github.io/minio/kes/integrations/google-cloud-secret-manager/) | Cloud KMS. MinIO in combination with a managed KMS installation   |
| [FS](https://aursu.github.io/minio/kes/tutorials/filesystem-keystore/)                                             | Local testing or development (**Not recommended for production**) |

The MinIO-KES configuration is always the same - regardless of the underlying KMS implementation. Checkout the MinIO-KES [configuration example](https://aursu.github.io/minio/kes/tutorials/kes-for-minio/).

### Further references

- [Run MinIO with TLS / HTTPS](https://github.com/aursu/docs/blob/main/source/operations/network-encryption.rst)
- [Tweak the KES server configuration](https://aursu.github.io/minio/kes/tutorials/configuration/)
- [Run a load balancer in front of KES](https://aursu.github.io/minio/kes/concepts/tls-proxy/)
- [Understand the KES server concepts](https://aursu.github.io/minio/kes/concepts/)

## Auto Encryption

Auto-Encryption is useful when MinIO administrator wants to ensure that all data stored on MinIO is encrypted at rest.

### Using `mc encrypt` (recommended)

MinIO automatically encrypts all objects on buckets if KMS is successfully configured and bucket encryption configuration is enabled for each bucket as shown below:

```
mc encrypt set sse-s3 myminio/bucket/
```

Verify if MinIO has `sse-s3` enabled

```
mc encrypt info myminio/bucket/
Auto encryption 'sse-s3' is enabled
```

### Using environment (not-recommended)

MinIO automatically encrypts all objects on buckets if KMS is successfully configured and following ENV is enabled:

```
export MINIO_KMS_AUTO_ENCRYPTION=on
```

### Verify auto-encryption

> Note that auto-encryption only affects requests without S3 encryption headers. So, if a S3 client sends
> e.g. SSE-C headers, MinIO will encrypt the object with the key sent by the client and won't reach out to
> the configured KMS.

To verify auto-encryption, use the following `mc` command:

```
mc cp test.file myminio/bucket/
test.file:              5 B / 5 B  ▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓▓  100.00% 337 B/s 0s
```

```
mc stat myminio/bucket/test.file
Name      : test.file
...
Encrypted :
  X-Amz-Server-Side-Encryption: AES256
```

## Encrypted Private Key

MinIO supports encrypted KES client private keys. Therefore, you can use
an password-protected private keys for `MINIO_KMS_KES_KEY_FILE`.

When using password-protected private keys for accessing KES you need to
provide the password via:

```
export MINIO_KMS_KES_KEY_PASSWORD=<your-password>
```

Note that MinIO only supports encrypted private keys - not encrypted certificates.
Certificates are no secrets and sent in plaintext as part of the TLS handshake.

## Explore Further

- [Use `mc` with MinIO Server](https://github.com/aursu/docs/blob/main/source/reference/minio-mc.rst)
- [Use `aws-cli` with MinIO Server](https://github.com/aursu/docs/blob/main/source/integrations/aws-cli-with-minio.md)
- [Use `minio-go` SDK with MinIO Server](https://github.com/aursu/docs/blob/main/source/developers/go/minio-go.rst)
- [The MinIO documentation website](https://github.com/aursu/docs/blob/main/source/index.rst)
