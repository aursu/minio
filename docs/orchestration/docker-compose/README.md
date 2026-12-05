# Deploy MinIO on Docker Compose

Docker Compose allows defining and running single host, multi-container Docker applications.

With Compose, you use a Compose file to configure MinIO services. Then, using a single command, you can create and launch all the Distributed MinIO instances from your configuration. Distributed MinIO instances will be deployed in multiple containers on the same host. This is a great way to set up development, testing, and staging environments, based on Distributed MinIO.

## 1. Prerequisites

* Familiarity with [Docker Compose](https://docs.docker.com/compose/).
* Docker installed on your machine. Download the relevant installer from [here](https://docs.docker.com/get-docker/).

## 2. Run Distributed MinIO on Docker Compose

To deploy Distributed MinIO on Docker Compose, please download [docker-compose.yaml](docker-compose.yaml) and [nginx.conf](nginx.conf) to your current working directory. Note that Docker Compose pulls the MinIO Docker image, so there is no need to build MinIO from source when using Docker. For non-Docker deployments, download a Linux binary from this fork's [GitHub Releases](https://github.com/aursu/minio/releases) or build it from source as the [top-level README](../../../README.md#install-from-source) describes (`go install github.com/minio/minio@latest` would fetch the archived upstream module). Then run one of the below commands

### GNU/Linux and macOS

```sh
docker-compose pull
docker-compose up
```

or

```sh
docker stack deploy --compose-file docker-compose.yaml minio
```

### Windows

```sh
docker-compose.exe pull
docker-compose.exe up
```

or

```sh
docker stack deploy --compose-file docker-compose.yaml minio
```

Distributed instances are now accessible on the host using the Minio CLI on port 9000 and the Minio Web Console on port 9001. Proceed to access the Web browser at <http://127.0.0.1:9001/>. Here 4 MinIO server instances are reverse proxied through Nginx load balancing.

### Notes

* By default the Docker Compose file uses the Docker image for latest MinIO server release. You can change the image tag to pull a specific [MinIO Docker image](https://github.com/aursu/minio/pkgs/container/minio).

* There are 4 minio distributed instances created by default. You can add more MinIO services (up to total 16) to your MinIO Compose deployment. To add a service
  * Replicate a service definition and change the name of the new service appropriately.
  * Update the command section in each service.
  * Add a new MinIO server instance to the upstream directive in the Nginx configuration file.

  Read more about distributed MinIO [here](https://github.com/aursu/docs/blob/main/source/operations/deployments/baremetal-deploy-minio-as-a-container.rst).

### Explore Further

* [Overview of Docker Compose](https://docs.docker.com/compose/)
* [MinIO Docker Quickstart Guide](https://github.com/aursu/docs/blob/main/source/operations/deployments/baremetal-deploy-minio-as-a-container.rst)
* [MinIO Erasure Code QuickStart Guide](https://github.com/aursu/docs/blob/main/source/operations/concepts/erasure-coding.rst)
