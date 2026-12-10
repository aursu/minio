# 133 — The site network test endpoints need an admin signature

Date: 2026-12-10.

## What

- `SiteReplicationDevNull` and `SiteReplicationNetPerf`
  (`cmd/admin-handlers-site-replication.go`) check an admin signature for
  `admin:SiteReplicationOperation` before anything else (`siteNetPerfAllowed`).
  They work without the object layer, so the check calls
  `checkAdminRequestAuth` directly instead of `validateAdminReq`.
- `SiteReplicationNetPerf` answers `NotImplemented` when site replication
  is not enabled.
- `perfNetRequest` (`cmd/perf-tests.go`), which a site uses to call its
  peers' endpoints during `speedtest/site`, signs its request with the site
  replication service account, as `getAdminClient`'s client signs: access
  and secret key only, `UNSIGNED-PAYLOAD` for the streamed body.

## Tests

- `TestSiteNetPerfEndpointsAuth`: unsigned requests to both endpoints are
  refused (403); a signed devnull is accepted (204); a signed netperf
  without site replication gets `NotImplemented`.
- Two sites with site replication on the build host: `speedtest/site`
  works both ways after the change.

The full analysis follows with the release.
