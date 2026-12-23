# 216 — A fan-out entry's fields must be named by the policy

Date: 2026-12-23. aursu.20 S16b (Fable F10).

## What

`checkPostPolicyEntry` (`cmd/post-policy-fan-out.go`) refuses a fan-out
entry whose metadata key, or whose tags, no condition of the signed policy
names: 403 `AccessDenied`, "Each form field that you specify in a form must
appear in the list of policy conditions. "<names>" of a fan-out entry not
specified in the policy.", before any entry is written. A metadata key is
named by a condition on the same field (`$x-amz-meta-color`,
`$Content-Type`, compared without case); tags by a condition on
`$tagging`. The check of the entry's values against those conditions
(note 184) is unchanged.

## Why

A plain POST form refuses any field the policy does not name
(`checkPostPolicy`). A fan-out entry stores its own metadata and tags, not
the form's, and they were checked only against conditions that named them:
a policy with no condition on a field let every entry store any value
there. Phase 0 on the published aursu.19 (home repo
`workspace/minio-fork/tools/aursu20-phase0/s16/`, `s16-aursu19.log`): under
a policy with `["starts-with", "$x-minio-fanout-list", ""]`, an entry
stored `x-amz-meta-planted` and the tag `planted`, while a plain form with
`x-amz-meta-planted` was refused.

## Alternatives rejected

- **Drop the fields no condition names:** the uploader would get 200 and
  objects without the metadata it sent; the form refuses instead.
- **Require the policy to name the fields of the form, not of the
  entries:** an entry sets its own, and that is what is stored.

## Limits

- A condition on `$tagging` takes `eq` only and compares tag sets
  (note 184), so every entry with tags must carry the same set, which the
  form's `tagging` field must meet as well.
- An entry's `contentType` and the other typed fields of
  `PutObjectFanOutEntry` are not read by the server; the entry's metadata
  is.

## Tests

- `cmd/post-policy-fanout-fields_test.go`,
  `TestPostPolicyFanOutEntryFieldsNamed`: refused without a condition:
  `X-Amz-Meta-*`, `X-Minio-Meta-*`, `Content-Disposition`, a tag, one key
  of two named; stored when named: user metadata, a header, a tag with an
  `eq` condition on `$tagging`; an entry with nothing of its own.
- `cmd/post-policy-fan-out_test.go` and
  `cmd/post-policy-fanout-authz_test.go`: the policies of the existing
  cases that store metadata or tags now name them.
- On `master` (`bb76a5cd1`) the five refused cases are written (30
  failures).
- Mutations, each caught: metadata keys not required; tags not required.
- Live, the branch binary over the aursu.19 image (home repo
  `workspace/minio-fork/tools/aursu20-phase0/s16/s16b-branch.log`).
