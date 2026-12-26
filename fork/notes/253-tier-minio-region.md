# 253 — The MinIO tier uses its --region

> Reverted before release by note 263: tiers stored with a region other
> than the target's stopped working on the upgrade.

Date: 2026-12-24. aursu.21 S36; planned 2026-12-22 (backlog, B3b #31).

## What

`newWarmBackendMinIO` (`cmd/warm-backend-minio.go`) passes the tier's
`Region` to `minio.Options`, as `newWarmBackendS3` already did.

## Why

`mc ilm tier add minio --region` stored the region, and `tier ls` showed
it, but the client was built without it. minio-go then asks the bucket's
location first, with a request signed for `us-east-1`, and uses the
answer. A target that does not answer that request gets requests signed
for the wrong region (read from minio-go, not measured). The docs (#69) said the option is ignored.

## Alternatives rejected

- **Document it as ignored (as now):** the option exists and is stored; it
  should do what it says.

## Limits

- Against a MinIO target the location request is answered anyway, so the
  result was the same there; the change removes the extra request.

## Tests

- `cmd/tier-minio-region_test.go`, `TestTierMinIORegion` (a fake S3
  endpoint that records the `Authorization` header): every request of a
  tier configured with `eu-west-9` is signed for `eu-west-9`.
- On `master` (`b9e87f050`) the test fails: a `GET ?location` and the
  `PUT` signed for `us-east-1`.
- Live (home repo `workspace/minio-fork/tools/s36-aursu21/tier-region.sh`,
  logs `tier-region-{aursu20,branch}.log`): an aursu.20 target with
  `MINIO_SITE_REGION=eu-west-9`, `mc admin trace -v` on it during
  `mc ilm tier add minio … --region eu-west-9`. From aursu.20: one
  `GetBucketLocation` signed for `us-east-1`, then the probe signed for
  `eu-west-9`. From the branch: no `GetBucketLocation`; every request
  signed for `eu-west-9`.
