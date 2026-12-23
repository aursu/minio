# 223 — AccountInfo shows the policy an access key is authorized by

Date: 2026-12-23. aursu.20 S23 (review 16 backlog item 8).

## What

`AccountInfoHandler` (`cmd/admin-handlers-users.go`) shows for an access key
(service account) the policy `IsAllowedServiceAccount` authorizes it by: its
parent's mapped policies, and its policy claim only when the parent has
none. The policy claim is shown first only for other credentials, as
before (note 196: an OpenID session).

## Why

An access key an OpenID session creates carries that session's policy claim
and is authorized by its parent's mapping, which follows the user's latest
login (note 196). `AccountInfo` showed the claim: after a login with another
policy the console and `mc admin user info` showed a policy the key did not
have.

## Alternatives rejected

- **Authorize the key by its claim:** note 196 decided that keys follow the
  latest login, as on aursu.18.

## Limits

- An access key with an embedded session policy is shown its parent's
  policy, as before; the session policy further limits it.

## Tests

- `cmd/openid-access-key-account-info_test.go`,
  `TestOpenIDAccessKeyAccountInfo`, with a test OpenID provider: a key
  created by a `readonly` session; after a `readwrite` login it may PUT and
  `AccountInfo` shows `readwrite`; after a `readonly` login neither.
- On `master` (`e42e2e7dc`) `AccountInfo` shows `readonly` after the
  `readwrite` login.
- `TestOpenIDSessionOwnPolicy` (note 196) passes.
- Mutation caught: the claim shown first for an access key.
