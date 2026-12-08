# 120 — The OpenID policy claim name is read from the configuration while the provider is down

Date: 2026-12-08. From a review of #162–#168 (finding 2.2); completes note
115.

## What

- **`openid.LookupRoles`** also returns the policy claim name
  (`claim_prefix` + `claim_name`) of the configuration without a role
  policy, as `GetIAMPolicyClaimName` gives it once the provider answered.
- **`IAMSys`** stores it when the first OpenID try fails
  (`loadOpenIDRoles`, field `openIDPendingClaimName`), and
  `iamPolicyClaimNameOpenID()` (`cmd/utils.go`) returns it while OpenID is
  pending (`openIDPolicyClaimName`).
- Note 115 and the aursu.10 release text are corrected for the etcd IAM
  store.

## Why

Note 115 dropped the claim name after measuring that claim-based
credentials keep working while the provider is down: `AssumeRoleWithSSO`
stores the claim's policy as a mapping of the credential's parent user
(`SetTempUser`), and `IsAllowedSTS` / `IsAllowedServiceAccount` find it
before they read the claim. That holds for the object-store IAM, which
ignores the mapping's TTL. On the **etcd** IAM store `SetTempUser` saves the
mapping with the STS session's TTL (`cmd/iam-store.go:2013`, a lease in
`cmd/etcd.go`); after it expires, a service account created from a
claim-based login (and an STS token whose parent's lease a shorter later
login replaced) falls back to the claim (`cmd/iam.go`
`IsAllowedServiceAccount`, `IsAllowedSTS`), and the claim name was "" while
pending: 403.

An independent check of that review unit-tested the fallback: with the claim name ""
(pending) a service account and an STS credential of a parent without a
mapping were denied; with it, allowed.

## How

The claim name comes from the same static parse as the role ARNs; the
checks already refuse a configuration with more than one claim-based
provider. While pending, `openIDPolicyClaimName` returns the stored name;
after the provider answered, the loaded configuration's, as before. Other
users of `iamPolicyClaimNameOpenID()` while pending (account info, the
OpenID access-key listing, the STS `RoleArn` fallback, which runs only when
not pending since note 114) see the configured name instead of "".

## Alternatives

- **Keep the parent mapping on etcd without a TTL.** Changes what an expired
  login leaves behind, for every IAM user of etcd; a larger behaviour change.
- **Answer 503 for such credentials while pending.** Still a refusal of
  credentials the server can authorize alone.

## Tests

- `TestLookupRoles`: the claim name equals `LookupConfig`'s
  `GetIAMPolicyClaimName()` (`minio-groups`) with the provider up and down.
- `TestIAMInitOpenIDDownIssuedCredentials`: new cases — an STS credential
  with the policy claim and a service account of a claim parent, the parent
  without a mapping (the etcd state after the TTL), allowed while pending;
  a credential with another claim denied. On `master`'s code the two
  allowed cases are denied.
- On media-gw: those tests 3× with `-race`, the `openid` package, every
  `cmd` test matching `STS|IAM|OpenID|Console|Admin|Account` with `-race`,
  `go vet`, golangci-lint v2.15.0 (0 issues); the live bench of note 115
  (object-store IAM) on an image of this branch: role and claim credentials
  work while the provider is down, a new login gets 503. A live etcd run was
  not done.
