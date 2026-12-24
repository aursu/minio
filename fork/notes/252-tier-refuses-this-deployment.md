# 252 — A tier that is this deployment is refused

Date: 2026-12-24. aursu.21 S36, A581 (reevaluation 2026-12-17 P2 #25);
phase 0 measurement M13.

## What

`TierConfigMgr.Add` (`cmd/tier.go`), after the probe, calls
`tierIsThisDeployment` for a MinIO or S3 tier: it writes an object with a
new name (`probeobject-<uuid>`) through the tier, looks for it in this
deployment's own object layer at the key the tier backend uses
(`warmBackendS3.getDest`, prefix included), and removes it. If it is
there, the add fails with `XMinioAdminTierBackendIsSelf`, "Specified
remote tier is this deployment" (400). Azure and GCS tiers are not
checked.

## Why

A tier on the deployment it serves keeps transitioned data in one of its
own buckets: a lifecycle rule on that bucket, or its deletion, destroys
the data of every object transitioned there (A581). And its probe hung the
server (note 251). There is no use for it.

## Alternatives rejected

- **Compare the endpoint with this server's addresses:** a load balancer,
  a DNS name or another port reach the same deployment; the written object
  cannot be mistaken.
- **Ask the remote for its deployment ID:** needs admin rights the tier's
  credentials need not have.

## Limits

- A tier on another site of a site-replication group is not detected: the
  probe object reaches this site only later, if at all.
- The check costs one more PUT and DELETE on the tier when it is added.
- Tiers added by earlier releases are not checked again.

## Tests

- `cmd/tier-self-deployment_test.go`, `TestTierOnItsOwnDeployment` (an
  IAM test server, `madmin` against it): a MinIO tier with the server's own
  endpoint, without and with the prefix `p2/`, is refused "this
  deployment" at once; no tier is listed after; a PUT works; nothing is
  left in the tier bucket.
- On `master` (`b9e87f050`) the test fails: "tier add SELF with this
  deployment's endpoint did not return in 20 s".
- Mutations, each caught: the lock held around the probe (timeout); the
  self check removed (the add succeeds); the key without the prefix (the
  `p2/` tier is added). The last one was a bug of the first version of this
  change, found by the live check below.
- Live (home repo `workspace/minio-fork/tools/s36-aursu21/self-tier.sh`,
  log `self-tier-branch.log`), the M13 stand with the branch binary: both
  `mc ilm tier add` calls with the server's own endpoint (without and with
  `--prefix p2/`) answered at once "Specified remote tier is this
  deployment"; `tier ls` answered; the PUT succeeded. On aursu.20 the first
  add never returned and the PUT hung.
