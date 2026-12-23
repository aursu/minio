# 232 — Keycloak purge by the OpenID subject; aws:groups of internal users; sts:DurationSeconds as granted

Date: 2026-12-23. aursu.20 S24 (I10, Q2, Q3; pgsty `9284a9a14`,
`c2c5322bd`, `d343eb4b8`, `b944a1c95`).

## What

**I10, the Keycloak purge**
(`purgeExpiredCredentialsForExternalSSO`, vendor `keycloak`):

- The OpenID sign-in drops `ldapActualUser` from the ID token's claims,
  with the other claim names that are MinIO's own (`cmd/sts-handlers.go`,
  note 135).
- `getParentUsers` (`cmd/iam-store.go`) gives an OpenID parent its
  token's `sub` as the user the purge asks the provider about.
  `ldapActualUser` counts only for parents that are not OpenID.
- `isOpenIDParent` accepts a token with no `iss`. The parent must still
  be the hash of `openid:<sub>:` with that empty issuer, as servers
  before aursu.14 made it.
- `b944a1c95` (cached STS users) is covered already: note 135 and phase 0
  R6.

**Q2, `aws:groups` of internal users.**

- `getConditionValues` (`cmd/bucket-policy.go`) takes, when neither the
  claims nor the credentials carry groups, the IAM groups of the user or
  of the parent of its derived credentials:
  `IAMSys.policyConditionGroups`, `cmd/iam.go`.
- Only for internal users (`MinIOUsersSysType`, a regular user, not
  root). Sorted, since a policy variable takes the first value.

**Q3, `sts:DurationSeconds` for AssumeRoleWithWebIdentity.** The deny
check of the role or claim policy uses the lifetime the session gets:

- the token's remaining lifetime when the request names no
  `DurationSeconds`;
- otherwise the duration `openid.GetDefaultExpiration` gives for it. That
  is the requested value, or `MINIO_STS_DURATION` when set.

`getSTSConditionValues`, whose only caller this was, is removed.

## Why

- **I10** (phase 0 R6, `r6-master.log`).
  - **`ldapActualUser`.** A subject removed from Keycloak whose ID token
    carried `ldapActualUser=kc-here` kept its session and access key: the
    purge asked about `kc-here`, an enabled user. The reverse would remove
    a live user's credentials.
  - **No `iss`.** Credentials without `iss` were never purged:
    `isOpenIDParent` needed `iss`, and since note 135 the purge skips
    parents that are not OpenID.
- **Q2** (S18 phase 0, measured again on aursu.19). `Deny PutObject` with
  `ForAnyValue:StringEquals aws:groups = blocked` did not stop an internal
  user in group `blocked`. Its groups are kept in IAM, not in its
  credentials.
- **Q3** (same). `Deny sts:AssumeRoleWithWebIdentity` with
  `NumericGreaterThan sts:DurationSeconds 3600` was passed by a sign-in
  without `DurationSeconds`. It got credentials for the ID token's 12
  hours; with 7200 it was refused.

## Alternatives rejected

- **Q2: groups of disabled groups left out.** pgsty filters them. A
  member of a disabled group gets no policy at all (`policyDBGet` returns
  none, so every request is denied), so the filter changes nothing that
  can be observed. Hans took it out of the first version of this change.
- **Q3: treat an omitted duration as absent.** The plan says "as AWS
  sets them". A Deny on the duration must hold for what is granted,
  which is the token's lifetime here.
- **I10: re-hash every parent on each purge to find OpenID ones.**
  `isOpenIDParent` already binds parent and claims; only its `iss`
  requirement was too strict.

## Limits

- Credentials issued before this release keep the claims they were
  signed with. The purge now ignores their `ldapActualUser`, which is
  what makes them reachable.
- Q2 does not apply to LDAP users. Their groups come with their
  credentials, as before.

## Tests

`cmd/openid-purge-groups-duration_test.go`:

| Test | On `master`'s production files |
|---|---|
| `TestKeycloakPurgeOpenIDParents` (stub Keycloak of note 135): disabled, enabled, `ldapActualUser=kc-here` on a new and on a pre-fix session, no `iss` removed and enabled; the session no longer carries `ldapActualUser` | the purge does not ask about `kc-gone2`; `kc-gone2` and `bare-gone` keep session and key |
| `TestAssumeRoleWithWebIdentityDurationOmitted`: Deny `sts:DurationSeconds > 3600`, token valid 12 h; omitted, 7200, 900 | omitted is issued |
| `TestAWSGroupsOfInternalUser`: Deny PutObject for `aws:groups = blocked`; a member, its access key, a non-member, the member after removal; six groups in order | the member and its key write |

Mutations, each caught:

- IAM groups not taken;
- the duration taken as 0;
- `iss` required again;
- `ldapActualUser` used for OpenID parents;
- `ldapActualUser` not dropped at sign-in.

The sort mutation was dropped: `StringSet.ToSlice` sorts, and the test of
six groups holds the order.

Also lint, `-race`, full `./cmd`.

Live: the S18 stand (home repo `workspace/minio-fork/tools/aursu19-phase0/s18/`,
`BINARY=` the branch binary over the aursu.19 image), 65 cases.

| Case | aursu.19 | branch |
|---|---|---|
| Q2: PUT by a member of `blocked` | 200 | 403 |
| Q3: sign-in, `DurationSeconds` omitted | 200, credentials for 12 h | 403 |
| Q3: `DurationSeconds=7200` | 403 | 403 |
| Q3: `DurationSeconds=900` (control) | 200 | 200 |

The other 61 cases answer the same on both.
