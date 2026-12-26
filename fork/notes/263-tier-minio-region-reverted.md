# 263 — The MinIO tier no longer signs with its stored --region (note 253 reverted)

Date: 2026-12-26. aursu.21, review 20 D-1 (a regression of note 253).
Reverts note 253.

## What

`newWarmBackendMinIO` (`cmd/warm-backend-minio.go`) builds its client
without `Region` again, as aursu.20 did. minio-go asks for the bucket's
location and signs for the region in the answer. Note 253's test
`cmd/tier-minio-region_test.go` is removed.

## Why

Before note 253 the stored region of a MinIO tier was never used, so
`mc ilm tier add minio … --region X` was accepted with any `X`; the docs
called the option ignored. With note 253 the client signs every request
for `X`. minio-go does not correct a region it was given (`c.region` is
only looked up when empty). A target with a site region
(`MINIO_SITE_REGION`, `site region`) answers `AuthorizationHeaderMalformed`
to every request signed for another one.

So a tier added on aursu.20 with a region other than the target's stopped
working on the upgrade:

- objects already transitioned could not be read;
- transitions, restores and `mc ilm tier check` failed.

There is no command that changes a tier's stored region. `mc ilm tier
edit` changes the credentials only.

Measured by review 20 and again by Hans on his own build of `master`
`981b63cff` (home repo
`workspace/minio-fork/poc-review-20/verify/d-tier-region-upgrade-master.log`).
The stand: a target on aursu.20 with `MINIO_SITE_REGION=eu-west-9`; a tier
added on aursu.20 with `--region us-west-1`; an object transitioned; then
the same data volume served by `master`. The GET answered "the region is
wrong; expecting ''", and `tier check`, a transition and a restore all
answered "expecting 'eu-west-9'". A target without a region accepted any
region (control, `…-target-no-region-master.log`).

What note 253 gained was small. It saved one location request per bucket
(minio-go caches the answer). It also helped a target that does not answer
the location request, which was read from minio-go, never measured, and
which no MinIO target is.

## Alternatives rejected

- **Use the stored region only for tiers added from aursu.21 on**, whose
  `Add` probe already refuses a wrong region: the tier configuration has
  no field that tells which release added a tier, so this would need a new
  stored field and a format change.
- **Retry without the region after `AuthorizationHeaderMalformed`:** it
  hides the target's own answer and adds a second path to every tier
  request.
- **Keep note 253 and document the upgrade step** (remove and add the tier
  again): there is no safe way to do that with objects already in the
  tier, and an upgrade should not need it.

## Limits

- The stored `--region` is again shown by `mc ilm tier ls` and not used.
  The release text of aursu.21 no longer mentions it.
- A target that does not answer the location request gets requests signed
  for `us-east-1`, as in aursu.20 (read from minio-go, not measured).

## Tests

- `cmd/tier-minio-stored-region_test.go`, `TestTierMinIOStoredRegion`. A
  fake target in region `eu-west-9` answers the location request and
  refuses any other request not signed for `eu-west-9`. With the stored
  region `us-west-1`, with none and with `eu-west-9`, a `Put` and a `Get`
  through the tier succeed.
- On `master` (`981b63cff`) the test fails for `us-west-1`:
  `AuthorizationHeaderMalformed`.
- Live (home repo `workspace/minio-fork/tools/r20-aursu21/d1-tier-region-upgrade-branch.log`),
  the review 20 stand with the branch binary: the object transitioned on
  aursu.20 can be read, a new object transitions, a restore works, and
  `tier check` succeeds.
