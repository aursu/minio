# 77 — The console keeps the scheme in the Forwarded header

Date: 2026-12-01. A fix to note 74 (#112), before its release.

## What

`internal/handlers/trusted_proxies.go`: `ResolveForwarding` writes
`Forwarded: for=<address>;proto=<scheme>` instead of `for=<address>`
whenever there is a scheme to keep. The new `forwardedScheme` chooses it:

1. the scheme the trusted proxy rules resolve (`GetSourceScheme`: from a
   trusted peer only, `proto` of the client's `Forwarded` element with
   `trusted_proxy_header=forwarded`, else `X-Forwarded-Proto` /
   `X-Forwarded-Scheme`);
2. otherwise the `proto` of the request's first `Forwarded` element: what
   the console read before #112.

Only `http` and `https` are kept. `X-Forwarded-Proto` and
`X-Forwarded-Scheme` stay untouched, as in note 74.

## Why

A review of #112 pointed out that rewriting `Forwarded` as `for=<address>`
drops its other parameters. The console needs one of them. It builds its
single sign-on callback URL (`getLoginCallbackURL`,
`pkg/auth/idp/oauth2/provider.go` in aursu/console) from the request's
scheme: `X-Forwarded-Proto`, else `X-Forwarded-Scheme`, else `proto=` of
`Forwarded`, else the connection's own TLS state. Behind a proxy that
terminates TLS and reports the scheme only in `Forwarded`, #112 made the
callback `http://…`. With a dynamic redirect URI
(`MINIO_IDENTITY_OPENID_REDIRECT_URI_DYNAMIC=on`), the identity provider
then refuses the login, because the callback does not match the registered
redirect URI.

`host=` is dropped as before: the console takes the host from the request
(`r.Host`, or the proxy headers named in `CONSOLE_SECURE_HOSTS_PROXY_HEADERS`),
never from `Forwarded`.

## Alternatives rejected

- **The scheme from the trusted proxy rules only.** A deployment whose TLS
  proxy is not listed in `api trusted_proxies` kept a working https
  callback in aursu.6 and would lose it. The scheme decides only which
  callback URL the console asks the identity provider for, and the
  provider checks it against its registered redirect URIs. The console
  already takes `X-Forwarded-Proto` from anyone, and the first `Forwarded`
  element gets no more trust than that.
- **Rewrite `X-Forwarded-Proto` too.** The same argument; changing it
  would change the console's behaviour behind every proxy that sends it.

## Tests

- `TestResolveForwarding` (`internal/handlers`), new cases:
  - a trusted proxy with `trusted_proxy_header=forwarded` keeps `proto` for
    IPv4, and for IPv6 with a port and an upper-case `HTTPS`;
  - a trusted proxy with `x-forwarded-for` takes the scheme from
    `X-Forwarded-Proto`;
  - an untrusted peer keeps the first element's `proto`;
  - a scheme other than http or https is dropped.

  The package passes. `go vet` is clean, and `gofumpt` v0.9.2 reports
  nothing.
- Live on the build server: Keycloak 26.3.3, a server with OIDC and
  `MINIO_IDENTITY_OPENID_REDIRECT_URI_DYNAMIC=on`. The table shows the
  `redirect_uri` the console hands out (`/api/v1/login`) for each request
  header:

  | header | aursu.6 | #112 (`master`) | this change |
  |---|---|---|---|
  | none | `http://…/oauth_callback` | `http://…` | `http://…` |
  | `Forwarded: for=203.0.113.7;proto=https` | `https://…` | **`http://…`** | `https://…` |
  | `X-Forwarded-Proto: https` | `https://…` | `https://…` | `https://…` |

- The client address matrix of note 74, run again on this change, gives
  the same results: forged headers 403, trusted proxies with each header
  200.
