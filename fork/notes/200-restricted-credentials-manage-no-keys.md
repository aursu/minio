# 200 — A restricted credential cannot lift its restriction through access keys

Date: 2026-12-21. aursu.20 S13b, register #16 (K6), D40 (b).

## What

`restrictedCredential` (`cmd/admin-handlers-users.go`) names a
credential that acts under a policy of its own on top of its parent's:
- an access key with an embedded policy;
- an STS session with a session policy.

Such a credential:
- **creates no access key** (`commonAddServiceAccount`, so both
  `add-service-account` and the LDAP variant): 403;
- **changes no key but itself**, and of itself only the secret, name and
  description. A new policy, status or expiry, or any change of another
  key, is 403 (`UpdateServiceAccount`).

An access key that inherits its parent's policy, and an STS session
without a session policy, act as the parent and are not affected. That is
how LDAP and OpenID users manage their keys, the console included.

## Why

The rule of note 137 lets a credential with `admin:UpdateServiceAccount`
or `admin:CreateServiceAccount` manage every key of its parent. Measured
on aursu.19 (aursu/minio workspace, S13b phase 0), a credential
restricted to `s3:GetObject` on one prefix, whose policy also grants
those actions, got its parent's rights three ways:
- by replacing its own policy;
- by taking over a sibling key (new secret, wide policy);
- by creating a key without a policy.

An access key did all three; an STS session with the same session policy
did the last two. Note 137's probe C.g1 recorded key creation by such a
key as "by design"; it is refused now.

## Alternatives rejected

- **No access-key change at all by a restricted credential** (D40 (a)).
  It would also forbid a key to rotate its own secret, the usual way an
  application renews a key.
- **Check that the new policy is a subset of the caller's.** Comparing
  policies for inclusion is not decidable in general (conditions,
  wildcards); a rule that is simple to state is safer.

## Limits

- A restricted credential with `admin:RemoveServiceAccount` can still
  delete its parent's keys. That loses access, it does not gain any.

## Tests

`cmd/admin-access-keys-checks_test.go`:
- **C.g1 / C.g2** now want deny.
- **K6.1–K6.6:**
  - a restricted key updates itself with an allow-all policy, status off
    or a new expiry: refused;
  - it changes a sibling's secret or policy: refused;
  - it creates a key: refused.
- **K6.7** (control): the same key changes its own secret, name and
  description; with the new secret it is as restricted as before.
- **K6.8, K6.9:** an STS session with the same session policy creates a
  key, or changes a sibling's secret and policy: refused.
- **K6.10, K6.11** (controls): an STS session without a session policy
  creates and updates keys of its user.

**Live** (aursu/minio workspace, `tools/aursu20-phase0/s13b/`): all three
paths, for a key and an STS session, are refused, where aursu.19 allowed
them.
