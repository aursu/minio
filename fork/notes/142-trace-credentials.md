# 142 — the trace no longer hands out credentials

Date: 2026-12-12.

## What

1. **STS calls are traced without their bodies** (`registerSTSRouter`,
   `cmd/sts-handlers.go`). All seven STS routes use `httpTraceHdrs`
   instead of `httpTraceAll`:
   - each request carries a password (`LDAPPassword`), an identity token
     (`WebIdentityToken`, `Token`) or a client certificate;
   - each successful response carries the issued `SecretAccessKey` and
     `SessionToken`.

   Error responses are still traced whole (`LogErrBody`).
2. **Request headers in a trace are redacted** (`redactTraceHeaders`,
   `cmd/http-tracer.go`):
   - `Authorization` keeps the scheme, the access key and the signed
     headers, and loses the signature (V4: `Signature=*REDACTED*`, V2:
     `AWS <key>:*REDACTED*`). Any other scheme, such as the internode
     `Bearer` token, keeps only its name;
   - `X-Amz-Security-Token` and both SSE-C key headers become
     `*REDACTED*`. The SSE-C key MD5 is kept.
3. **The traced query is redacted** (`redactTraceQuery`, replacing
   `redactLDAPPwd`). `X-Amz-Signature`, `X-Amz-Security-Token`,
   `Signature` (V2 presigned), `LDAPPassword`, `WebIdentityToken` and
   `Token` become `*REDACTED*`. Keys are matched case-insensitively and
   after unescaping; the rest of the raw query is kept as sent.

## Why

Lead A462 of the AIStor release notes, rechecked on aursu.14 and wider than
the lead. `admin:ServerTrace` is in the built-in `diagnostics` policy, which
is meant for watching traffic. A `diagnostics` user running
`mc admin trace --all -v` got:

- the `SecretAccessKey` and `SessionToken` that STS issued to another user;
- that user's session token in the header of every request it signed;
- the signature of its presigned URLs: a URL rebuilt from the trace can be
  replayed for as long as it is valid, up to 7 days;
- every `Authorization` signature.

By the code, LDAP passwords and OIDC tokens sent in STS form bodies were in
the trace too; only an LDAP password in the query was redacted.

## Alternatives rejected

- **Redact secrets inside STS bodies instead of dropping them.** The bodies
  are form-encoded requests and XML responses of seven calls, so this means
  parsers for each format and a list of fields to keep up to date. What is
  left once the secrets are cut is the action and the user name, which the
  query, the headers and the function name already show.
- **Make `admin:ServerTrace` a root-only action.** That changes what the
  built-in `diagnostics` policy is for, and the trace remains a leak for
  anyone who has the action.
- **Drop the `Authorization` header from the trace whole.** The access key
  in it is what a trace reader uses to tell callers apart, and it is not a
  secret.

## Tests

- `TestRedactTraceQuery` (upstream's `TestRedactLDAPPwd` cases, plus V4 and
  V2 presigned queries, STS tokens, lower-case and escaped keys, keys
  without a value) and `TestRedactTraceHeaders` (V4, V2, Bearer, malformed
  V4, unknown scheme, session token, both SSE-C keys; the MD5 and the
  content hash are kept).
- `TestSTSTraceHasNoSecrets`, in the internal-IDP STS suite (8 server
  setups). It subscribes to the trace, runs AssumeRole, a list signed with
  the issued credentials and a presigned GET, and searches every event,
  decoded bodies included, for:
  - the user's secret key;
  - the issued secret key and session token, plain and escaped;
  - the presigned signature;
  - any clear `Authorization` signature.

  It passes here. With master's tracer and STS routes it fails on the
  first `sts.AssumeRole` event: "carries the issued secret key".
- Live: `fork/test/exploits/trace-credentials/` (README has the table).

| In the trace of a `diagnostics` user | `aursu.14` | this change |
|---|---|---|
| issued secret key | 1 line | 0 |
| issued session token | 3 lines | 0 |
| presigned URL signature | 1 line | 0 |
| `Authorization` with a clear signature | 2 lines | 0 |
