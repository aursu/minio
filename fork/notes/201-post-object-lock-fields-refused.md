# 201 — POST uploads refuse object-lock fields

Date: 2026-12-21. aursu.20 S13b, register #17, D11.

## What

A POST policy upload whose form names `x-amz-object-lock-mode`,
`x-amz-object-lock-retain-until-date` or `x-amz-object-lock-legal-hold`
is refused with 400 `InvalidRequest`. The message says to set retention
and legal hold with `PutObjectRetention` and `PutObjectLegalHold`. The
check runs right after the form's signature is verified, before
anything is written. The bucket's default retention still applies to
POST uploads, as before.

## Why

A POST never set a retention or legal hold. Fields the policy named were
accepted and ignored. Measured on aursu.19 (aursu/minio workspace, S13b
phase 0): a form with COMPLIANCE until +30 days and legal hold ON was
stored (204) without either. The uploader believed the object locked.

## Alternatives rejected

- **Apply the fields.** A POST would then set locks without
  `s3:PutObjectRetention` and `s3:PutObjectLegalHold`; checking them
  would be a new POST feature, not a fix (D11).
- **Keep ignoring them.** That is the defect.

## Tests

- `cmd/s13b_test.go` `TestPostPolicyObjectLockFields`: each field,
  named by the policy, gives 400 `InvalidRequest` and writes nothing; the
  same form without them gives 204.
- `cmd/post-policy-retention_test.go` (note 180): the lock-field case now
  wants 400, named by the policy or not, and nothing written.
