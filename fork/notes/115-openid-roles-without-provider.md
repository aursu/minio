# 115 — OpenID role ARNs are read from the configuration while the provider is down

Date: 2026-12-08. Follow-up of note 111 (#159); review of #155–#162, finding
F3 (corrected below).

## What

- **`openid.LookupRoles`** (`internal/config/identity/openid/openid.go`,
  new) returns the role ARNs and role policies of the enabled OpenID
  configurations without asking any provider. It applies the checks of
  `LookupConfig` that need no provider: enabled configurations, a client
  ID used twice, the config URL, a role policy together with a claim name,
  a role policy without a client ID, more than one configuration without a
  role policy.
- Two helpers, now used by both functions: `enabledProviderCfg` (which
  configurations are enabled, unchanged logic moved out of `LookupConfig`)
  and `roleARNFromClientID` (the ARN from a hash of the client ID, moved
  out as well). `LookupConfig` behaves as before.
- **`IAMSys.Init`** (`cmd/iam.go`): when the first OpenID try fails,
  `loadOpenIDRoles` adds the role ARNs from `LookupRoles` to the role map.
  The background initialization adds the same ARNs again when the provider
  answers. If `LookupRoles` fails too (a configuration error), nothing is
  added and a warning is logged, as before.

## Why

While OpenID is pending (note 111), a server restarted during a provider
outage had no role ARN of that provider in its role map. A credential
issued earlier through OpenID with a role ARN, and a service account
created from it, found no role policy (`IsAllowedSTS`, `cmd/iam.go:2411`;
`IsAllowedServiceAccount`, `:2328`, at `156c2eb31`) and got 403
`AccessDenied`, from a server that reported healthy; aursu.9 answered a
retriable 503 there. The provider is needed to issue a credential (its
discovery document and JWKS validate the ID token), not to authorize one
this server signed: a server that was running when the provider went away
keeps authorizing them. The role ARN is a hash of the client ID and the
role policy is configuration.

**Correction of F3 and of note 111.** The review and note 111 said that
credentials issued with a policy claim were denied as well. They are not:
`AssumeRoleWithSSO` stores the claim's policy as a mapping of the
credential's parent user at issuance (`SetTempUser`,
`cmd/sts-handlers.go:595` → `cmd/iam-store.go:2013`), and `IsAllowedSTS`
finds it through `PolicyDBGet(parentUser)` before it would read the claim.
Measured below. So only role-ARN credentials need this change.

Measured on media-gw (one server on a volume; a minimal OpenID provider in
Go serving a discovery document, JWKS and RS256 ID tokens; two
configurations, one with `role_policy=readwrite`, one with
`claim_name=groups`; client boto3 1.35.99): credentials issued with the provider up, then the provider
stopped and MinIO restarted:

| | released aursu.10 | this change |
|---|---|---|
| role-ARN credential, PUT+GET | **403 `AccessDenied`** | ok |
| claim credential, PUT+GET | ok | ok |
| new login (STS) | 503 `STSIAMNotInitialized` | 503 `STSIAMNotInitialized` |
| provider back: both credentials, new login | ok | ok |

## How

```go
openidInit := sys.loadOpenID(ctx, s)
sys.openIDPending.Store(!openidInit)
var pendingOpenIDRoles map[arn.ARN]string
if !openidInit {
	pendingOpenIDRoles = sys.loadOpenIDRoles(ctx, s)
}
...
maps.Copy(roles, sys.OpenIDConfig().GetRoleInfo())
maps.Copy(roles, pendingOpenIDRoles)
```

`LookupRoles` only reads `s`. Where `LookupConfig` would take the
domain check from the JWKS URL's host when the config URL has none,
`LookupRoles` refuses: only the discovery document gives that URL.

The STS handler is unchanged: it checks that OpenID is not pending before
it looks up a `RoleArn` (note 114), so the role ARNs now known while
pending do not let a login through.

## Alternatives

- **Let `LookupConfig` return a configuration without the discovery
  document.** `Validate`, the console's providers and `GetSettings` would
  then see providers without discovery data and JWKS, and the pending state
  would have to be checked in each of them.
- **Answer 503 to OpenID-derived credentials while pending** (review
  option 2). Retriable, but still a refusal of credentials the server can
  authorize alone; and the credential check would have to tell an
  OpenID-derived credential from others.
- **Also read the policy claim name from the configuration** (the first
  version of this change). Not needed for authorization, as measured above;
  the claim name only matters to admin functions while pending (e.g. which
  access keys `ListAccessKeysOpenIDBulk` lists). Dropped to keep the change
  minimal. **Corrected (note 120):** it is needed on the etcd IAM store,
  where the parent's mapping expires with the STS session that stored it;
  a service account of a claim-based login then falls back to the claim.
  Note 120 adds the claim name.
- **One helper for the whole static part of a provider, used by both
  functions.** `LookupConfig` interleaves the static checks with the
  network calls; moving them all would change the order of its errors.
  The two helpers share what must not diverge: which configurations are
  enabled and the role ARN.

## Tests

- `TestLookupRoles` (`internal/config/identity/openid/lookup_roles_test.go`):
  with a discovery and JWKS test server, `LookupRoles` returns the role map
  of `LookupConfig` (two role configurations, one claim configuration, one
  disabled); with the servers closed `LookupConfig` fails and `LookupRoles`
  returns the same map; it leaves the configuration unchanged; it refuses a
  client ID twice, a role policy with a claim name, two claim
  configurations, and a role policy without a client ID.
- `TestIAMInitOpenIDDownIssuedCredentials` (`cmd/iam-openid-background_test.go`):
  `IAMSys.Init` on an FS backend with a provider answering 503; while
  pending, an STS credential with the role ARN and a service account of
  such a parent are allowed, an unknown role ARN is not, and a new STS login
  gets 503. On `master`'s code the two allowed cases are denied.
- On media-gw: those tests with `-race` (3 runs), the `internal/config/...`
  packages, every `cmd` test matching `STS|IAM|OpenID|Console` with
  `-race`, `go vet`, golangci-lint v2.15.0 (0 issues), and the live bench
  above on the released aursu.10 image and on an image of this branch.
