# 189 — Tier listings no longer carry the Azure service principal secret

Date: 2026-12-18. aursu.19, S19 (register #36).

## What

`go.mod`: `replace github.com/minio/madmin-go/v3 => github.com/aursu/minio-madmin-go/v3 v3.0.110-aursu.2` → `v3.0.110-aursu.3` (aursu/minio-madmin-go #4, its note 03). `go.sum` changes only in the two madmin lines; `go mod tidy` moves nothing else.

In that tag `TierConfig.Clone` also redacts `Azure.SPAuth.ClientSecret` when it is set.

## Why

`TierConfigMgr.ListTiers` (`cmd/tier.go`) clones each stored tier for `ListTierHandler` (`mc admin tier ls`, the right `admin:ListTier`). The clone redacted the Azure account key and the S3, MinIO and GCS secrets, but not a service principal's secret. Whoever may list tiers read a cloud credential to the storage the tier moves objects to. It concerns deployments with an Azure tier that authenticates with a service principal.

The same fix is public: pgsty/silo `f4a4049d2` and `d81b87154` (#401). Found in T1, the triage of the other forks for aursu.19.

The other use of `ListTiers` (`xl-storage.go`, the scanner's per-tier counters) reads only the names. No code builds a client from a clone, so the redaction changes nothing else.

## Alternatives rejected

- **Redact in `ListTiers`.** `Clone`'s own comment promises redacted credentials; fixed where the promise is, every caller gets it.

## Tests

`TestListTiersRedactsCredentials` (`cmd/tier_test.go`) stores one tier of each type with a marker secret and looks for the marker in the JSON of what `ListTiers` returns. It also checks that the stored service principal secret is unchanged.

With `aursu.2` (master) it fails for the service-principal tier, whose secret is in the listing. With `aursu.3` it passes.

A live check is not possible here: adding an Azure tier with a service principal makes the server authenticate against Azure AD.
