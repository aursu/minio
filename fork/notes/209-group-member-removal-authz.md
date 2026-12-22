# 209 — Removing group members needs admin:RemoveUserFromGroup

Date: 2026-12-22. aursu.20 S15a (T0, pgsty `a8a6a66ff`).

## What

`UpdateGroupMembers` (`cmd/admin-handlers-users.go`), the endpoint of both
`mc admin group add` and `mc admin group rm`:

- the request is admitted with either `admin:AddUserToGroup` or
  `admin:RemoveUserFromGroup` (`validateAdminReq` tries them in turn);
- after the body is read, the operation decides: adding needs
  `admin:AddUserToGroup`, removing members or deleting an empty group (a
  removal naming no member) needs `admin:RemoveUserFromGroup`; otherwise
  Access Denied.

## Why

The endpoint checked `admin:AddUserToGroup` only, and
`admin:RemoveUserFromGroup` was checked nowhere. Phase 0 on the published
aursu.19 (home repo `workspace/minio-fork/tools/aursu20-phase0/s15/`,
`s15a-aursu19.log`): a user with only `AddUserToGroup` removed a member and
deleted an empty group; a user with only `RemoveUserFromGroup` was refused.

The code is upstream's.

## Alternatives rejected

- **Split the check by reading the body before authorizing:** every
  unauthenticated caller would get its body parsed; admitting with either
  action first keeps the old order.
- **Two endpoints:** the admin API and `mc` would change.

## Limits

- A policy that granted only `AddUserToGroup` and relied on it to remove
  members must add `RemoveUserFromGroup`.

## Tests

- `cmd/admin-group-members-authz_test.go`, `TestUpdateGroupMembersAuthz`:
  `adder` (`AddUserToGroup`) and `remover` (`RemoveUserFromGroup`) through
  the admin router: removal, empty-group deletion and addition by each,
  with the group's members checked after each step.
- On `master` (`f990eb89a`) the removals by `adder` succeed and those by
  `remover` are refused.
- Mutations, each caught: the per-operation check off; admission by
  `AddUserToGroup` only.
- Live, the branch binary over the aursu.19 image (home repo
  `workspace/minio-fork/tools/aursu20-phase0/s15/s15a-branch.log`), `mc`:
  `adder` cannot remove a member or delete the empty group (both kept),
  `remover` removes a member, `adder` adds one. aursu.19: the opposite for
  both users.
