# 133 — The site network test endpoints need an admin signature

Date: 2026-12-10.

## What

- `SiteReplicationDevNull` and `SiteReplicationNetPerf`
  (`cmd/admin-handlers-site-replication.go`) check an admin signature for
  `admin:SiteReplicationOperation` before anything else (`siteNetPerfAllowed`).
  They work without the object layer, so the check calls
  `checkAdminRequestAuth` directly instead of `validateAdminReq`.
- The check passes region `""`, as `validateAdminReq` does, so any signing
  region is accepted. The sending site signs with no region because it
  cannot know its peer's. A check against the site's own region refused
  every peer of a site with `MINIO_SITE_REGION` set, and `speedtest/site`
  failed there.
- `SiteReplicationNetPerf` answers `NotImplemented` when site replication
  is not enabled.
- `perfNetRequest` (`cmd/perf-tests.go`), which a site uses to call its
  peers' endpoints during `speedtest/site`, signs its request with the site
  replication service account, as `getAdminClient`'s client signs: access
  and secret key only, `UNSIGNED-PAYLOAD` for the streamed body.
- `perfNetRequest`'s request and its reading of the answer are the
  functions `newPerfNetRequest` and `readPerfNetResult`, so that tests
  reach them.
- `perfNetRequest` reads a response other than 200 as an error document:
  the peer's status and the first 4 KiB of its body go into the node
  result's error. Before, a peer's refusal reached the `gob` decoder and
  was reported as "gob: bad data". The devnull calls ignore their result,
  so devnull's 204 changes nothing.

## Tests

- `TestSiteNetPerfEndpointsAuth`: unsigned requests to both endpoints are
  refused (403); a signed devnull is accepted (204); a signed netperf
  without site replication gets `NotImplemented`.
- `TestSiteNetPerfSender`: the request `newPerfNetRequest` builds reaches
  devnull through the router and is accepted (204), with no site region
  and with one set on the receiving side; a wrong secret and a user with
  other admin permissions get 403.
- `TestReadPerfNetResult`: a 403 document is reported as status and
  message, a 200 `gob` result is decoded, a broken 200 body is an error.
- Two sites with site replication on the build host: `speedtest/site`
  works both ways after the change, with no site region and with
  `MINIO_SITE_REGION` set on both sites; unsigned devnull and netperf get
  403.

The full analysis follows with the release.
