# 182 — Internode RPC accepts only a token with the root access key in "accessKey"

Date: 2026-12-18.

## What

`validateStorageRequestToken` (`cmd/storage-rest-server.go`) checks the token
of every internode call: storage REST, peer REST, lock and grid (`cmd/grid.go`,
`AuthToken`). It accepted a token signed with the root secret key when
**either** its `accessKey` claim **or** its `sub` claim was the root access
key. It now requires `accessKey` to be the root access key; `sub` no longer
counts.

New test `TestValidateStorageRequestToken` (`cmd/storage-rest-token_test.go`):

| Token | Before | After |
|---|---|---|
| node token (`authenticateNode`) | accepted | accepted |
| node token signed with another secret | refused | refused |
| STS session token with `sub` = root access key | **accepted** | refused |
| token with only `sub` = root access key | **accepted** | refused |

## Why

STS session tokens are signed with the same root secret
(`getTokenSigningKey`, `cmd/sts-handlers.go:251`), and their `sub` is not
chosen by the server:

- AssumeRoleWithWebIdentity copies the IdP's claims, `sub` included;
- AssumeRoleWithCertificate sets `sub` to the client certificate's CN
  (`cmd/sts-handlers.go:959`);
- AssumeRoleWithCustomToken sets `sub` to `custom:<user>`
  (`cmd/sts-handlers.go:1104`), which can never equal a valid access key.

A user whose IdP subject or certificate CN equals the root access key
received a session token that opened every internode RPC: reading and
writing any disk, taking any lock, calling any peer. The trigger is rare
(Keycloak's `sub` is a UUID), the consequence is the whole cluster.

A more common holder of such a token: `mc admin prometheus generate` for a
root alias (aursu/mc `cmd/utils.go`, `getPrometheusToken`) signs an HS512
token with the alias's secret key, `sub` = its access key and no
`accessKey` claim, valid for 100 years. For root, that token passed the old
check, so whoever could read the Prometheus scrape configuration could call
every internode RPC. Read in the code, found in the independent review of
aursu.18 (2026-12-18); the new check refuses it.

The same check, by `accessKey` only, is the public fix (pgsty `bd8c25360`;
found in the T0 pass of 2026-12-18, home KB
`t0-priority-public-fixes-2026-12-18.md`).

## Why not the obvious alternative

- **Keep `sub` and refuse tokens that carry STS claims** (`parent`,
  `roleArn`, …): a deny list of claim names; the next STS flow with another
  claim set reopens it. The node token has a fixed shape, so the check
  names what a node token is instead.
- **Separate secret for node tokens:** the right design, but a mixed-version
  rolling upgrade would split the cluster, and every node would need the new
  secret. Out of proportion to a one-line defect.

Compatibility: every node token since `authenticateNode` exists sets both
claims (`SetAccessKey`, `internal/jwt/parser.go:223`), so a rolling upgrade
with older nodes keeps working. No client sends these tokens.

## Tests

- `go test -run TestValidateStorageRequestToken ./cmd/`: two cases fail on
  master ("accepted"), all four pass with the fix.
- The full `./cmd` suite and the distributed CI jobs cover node tokens on
  the accepting side.
