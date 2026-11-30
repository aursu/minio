# 71 — Documentation: external links that died or moved

Date: 2026-11-30. Second pass over the links of the Markdown files
inherited from upstream (the first, links into this repository: note 70).
`fork/` is not touched.

## What

Every external link outside `fork/` was requested (HTTP, redirects
followed); 63 files change.

- **docs.min.io → `aursu/docs`.** Upstream took the community
  documentation off docs.min.io on 2025-10-10; every one of the 44
  addresses we linked (163 uses) now redirects to the documentation of
  AIStor, a different product. The documentation's source is
  `minio/docs` (Sphinx, CC-BY-4.0), forked as `aursu/docs`. A link
  `docs.min.io/community/minio-object-store/<path>.html` becomes
  `github.com/aursu/docs/blob/main/source/<path>.rst`:
  - 35 addresses are at the same path (two of them are `.md` files);
    4 moved in the source tree (`install-deploy-manage/*` →
    `deployments/` or `replication/`, `operations/installation` →
    `operations/deployments/installation`).
  - Anchors are kept where the `.rst` has a heading of that name
    (`#procedure`, `#quickstart`, `#bucket-notifications`); Sphinx-only
    anchors (`#command-mc.sql`, `#erasure-sets` …) are dropped, GitHub
    does not render them.
  - The Go client API (`developers/go/API.html`) is not in the docs
    repository: the docs build fetched it from `minio/minio-go`. Those
    five addresses go to `minio-go/docs/API.md`, whose `<a name>` anchors keep
    the method links.
  - The 7 links to `github.com/minio/docs` files go to the same files in
    `aursu/docs`.
- **MinIO's commercial and community channels**: the Slack badge in the
  first line of 51 documents (`slack.min.io` answers 403 to the badge
  request, `slack.minio.io` does not resolve), the Docker Pulls badge in
  19 (Docker Hub's `minio/minio` is gone, 404), two "join our Slack"
  sentences, and SUBNET (`min.io/pricing`, `subnet.min.io`) in
  `compression`, `minio-limits` and `bucket/versioning`: removed. Where a
  sentence sent the reader to MinIO's experts, it now says what to do
  ("Evaluate whether your setup can use this feature combination
  safely."). The blog post on versioning metadata (now on min.io's
  marketing site) is unlinked.
- **Images**: `docs/docker` and `docs/erasure` ran `quay.io/minio/minio`,
  which no longer serves anonymous pulls (401); they run
  `ghcr.io/aursu/minio`. `docs/orchestration/docker-compose/
  docker-compose.yaml`, which the compose guide tells the reader to
  download, was pinned to an upstream release; it is pinned to
  `RELEASE.2026-11-29T10-41-09Z.aursu.5`, the chart's default image. The
  guide's "MinIO Docker image" link goes to the package page on ghcr.
- **WSO2** (`docs/sts/wso2.md`): the 7 links to WSO2 Identity Server 5.4–5.5
  pages on docs.wso2.com, which now redirects to a Choreo landing page, go
  to the current pages under `is.docs.choreolabs.com/en/latest/`. The
  site refuses scripts (Cloudflare, 403), so the pages were matched from
  the documentation's source repository `wso2/docs-is` (version 7.3.0 is
  current), whose paths are the site's paths; three of them were opened
  in a browser. "Handling Custom Claims with the JWT Bearer Grant Type"
  has no counterpart; the guide uses it for the `policy` claim, which IS
  7 configures by mapping an attribute to an OIDC claim, so it links
  there.
- **Other dead links**: Casdoor's MinIO integration (the site moved to
  casdoor.ai), Keycloak's installation guide, NATS Streaming's intro page,
  `chris.beams.io` (now `cbea.ms`), etcd's TLS guide (coreos.com) →
  current addresses of the same pages. The Grafana dashboard 13502 is gone
  from grafana.com; the dashboards are in this repository, and the
  sentence says so. Keycloak's `keycloak-containers` compose examples,
  `success.docker.com`, the GCR console page for etcd's image and AWS's
  `RESTObjectPOST` page have no successor: unlinked, text kept.
- **Redirects to the same page under a new address** (AWS S3 `dev/` →
  `userguide/`, Docker CLI reference, Cloudera's HDP archive, PostgreSQL,
  RabbitMQ, Redis, `golang.org/dl`, `Shopify/sarama` → `IBM/sarama`,
  `minio/direct-csi` → `minio/directpv` …): the final address. Redirects to
  a generic page (a login, a vendor's home page) are not counted as moves;
  they were matched by hand to the right page or unlinked.

Kept: `dev.mysql.com` links, whose 403 comes from bot protection, not
from a missing page; placeholders in examples (`replica-endpoint:9000`,
`mydomain.com`); badges in vendored READMEs (`internal/ringbuffer`,
`internal/s3select/jstream`).

## Why

A link that redirects to another product's documentation or to a login
page tells the reader something false; the forked documentation
(`aursu/docs`) is the closest thing to what the links meant, and it stays
where we put it.

## Alternatives rejected

- **Remove the docs.min.io links** (the first plan): it leaves 48 documents
  without the references they relied on, while the text exists under a
  licence that allows the fork.
- **Link `minio/docs`**: not ours; its owner already removes material it
  no longer ships (AIHub, 2026-10-02).
- **Pin the WSO2 links to version 7.3.0** instead of `latest`: the guide's
  steps are generic enough for any 7.x; `latest` follows the product.

## Not done here

- `aursu/docs` is not published: its `.rst` files open on GitHub without
  Sphinx, so directives and cross-references show as text. Publishing it
  (GitHub Pages) is a separate step.
- `play.min.io` (the public playground) answers 403, and its KES instance
  on port 7373 does not answer. `docs/kms` and two examples use them as
  live endpoints. That is content to rewrite, not a link.
- `quay.io/minio` in CI workflows and `Makefile` names local build tags and
  test service images, not a reader's download; not touched.
- `aursu/console`'s documents: next pass.

## Tests

- Every link in the branch's Markdown files outside `fork/` extracted
  again: relative links and anchors resolve (as in note 70); every
  `aursu/docs` link names a file present in `aursu/docs` `main`; every
  new external address answers 200 without a redirect, except the WSO2
  ones (Cloudflare 403; checked in a browser) and `etcd.io/docs/latest/`
  (redirects to the current version by design).
- `grep`: no `docs.min.io`, `slack.min.io`, `slack.minio.io`,
  `hub.docker.com/r/minio`, `quay.io/minio/minio`, `docs.wso2.com` or
  `github.com/minio/docs` left in a link outside `fork/`.
- No code changes.
