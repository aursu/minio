# 74 — The embedded console takes its client address from the trusted proxy rules

Date: 2026-12-01.

## What

1. **`fix(console)`: the console's client is the client the S3 API would
   see.** `internal/handlers/trusted_proxies.go`: new `ResolveForwarding`,
   an HTTP handler that replaces `X-Forwarded-For`, `X-Real-IP` and
   `Forwarded` of each request with the one address `GetSourceIPRaw`
   resolves (`api trusted_proxies`, `api trusted_proxy_header`, loopback
   and cluster nodes always trusted; note 26, note 33). `cmd/common-main.go`
   puts it in front of the embedded console's handler, so every request to
   the console, its WebSocket requests included, carries only that address.
   **Correction (2026-12-01):** ~~carries only that address~~ — `Forwarded`
   was rewritten as `for=<address>` alone, which also dropped its `proto=`.
   The console reads the scheme from there for its single sign-on callback
   URL when `X-Forwarded-Proto` is absent, so behind a TLS proxy that sends
   only `Forwarded` the callback became `http://`. Found in review; fixed
   in note 77.
2. **The console requirement** moves to aursu/console `d967c7d09`
   (`replace … v1.7.7-0.20261201080032-d967c7d099e4`), which adds #32
   (its note 20): the console passes the address in all three forwarding
   headers, not only in `X-Forwarded-For`. It also brings console #33 (its
   note 21, mc from aursu/mc), which does not reach this module: a
   `replace` applies only in the main module (note 75). `go mod tidy`
   changes nothing else; `govulncheck` reports no vulnerabilities.

## Why

Note 26 (#51) made the S3 API take the client address from a forwarding
header only when the peer is a trusted proxy. Loopback is always trusted,
because the embedded console and the SFTP and FTP servers call the S3 API
over loopback and pass their own client's address in the header.

The console itself did not apply that rule. It takes its client's address
from the request's `X-Forwarded-For`, else `X-Real-IP`, else `Forwarded`
(`getClientIP`, console `api/client-admin.go`), as they arrive, from
anyone, and the first address in the list: the one the client writes. It
then passes that address to the S3 API over loopback, which trusts it.

So any console user could name any source address. Live on aursu.6: user
`bob` may use S3 only from `203.0.113.7` (`aws:SourceIp`). Through the
console, listing a bucket is refused without a header and allowed with
any of the three headers set to `203.0.113.7`. The audit log records the
named address too.

The second part is the defect note 27 left open ("Not in this change"):
the console passed the address only in `X-Forwarded-For`, so with
`trusted_proxy_header` set to `x-real-ip` or `forwarded`, console users
were seen as 127.0.0.1 and refused by `aws:SourceIp` conditions.

## Alternatives rejected

- **Change the console to resolve the address itself.** It would need a
  copy of the trusted proxy rules, kept in step with the server's
  configuration, which can change at run time. The server already holds
  the rules; resolving there gives the console exactly what the S3 API
  would see, with any console version.
- **A hook in the console** (a resolver function the server sets). It
  would need a console API change for the same result, and console code
  that reads the headers directly (WebSocket requests in `ws_handle.go`)
  would have to be found and changed one by one. Rewriting the headers in
  front of the console covers every reader.
- **Strip the forwarding headers and let the console use the TCP peer.**
  Behind a trusted load balancer every console user would then be the load
  balancer.

## Tests

- `TestResolveForwarding` (`internal/handlers`): an untrusted peer (IPv4
  and IPv6) with all three headers forged gets its own address in all
  three, under each `trusted_proxy_header`; a trusted proxy's address is
  walked as for the S3 API, a forged left-most `X-Forwarded-For` entry is
  ignored, and a header other than the configured one is ignored. On
  media-gw, `golang:1.27.4`: the `internal/handlers` package passes,
  `go vet` clean on `internal/handlers` and `cmd`, the server builds.
- Live (media-gw; the aursu.6 image, and the same image with `minio`
  built from this branch, first with console #32's branch, then again
  with the final `go.mod`: same results). User `bob`, policy:
  S3 allowed only from `203.0.113.7`. A client container logs in to the
  console as `bob` and lists a bucket, sending `203.0.113.7` in a header:

  | client | header sent | aursu.6 | branches |
  |---|---|---|---|
  | not a trusted proxy | none | 403 | 403 |
  | not a trusted proxy | `X-Forwarded-For` | **200** | 403 |
  | not a trusted proxy | `X-Real-IP` | **200** | 403 |
  | not a trusted proxy | `Forwarded` | **200** | 403 |
  | trusted proxy, header `x-forwarded-for` | `X-Forwarded-For` | 200 | 200 |
  | trusted proxy, header `x-real-ip` | `X-Real-IP` | **403** | 200 |
  | trusted proxy, header `x-real-ip` | `X-Forwarded-For` | 403 | 403 |
  | trusted proxy, header `forwarded` | `Forwarded` | **403** | 200 |
  | trusted proxy, header `forwarded` | `X-Forwarded-For` | 403 | 403 |

  With only the server part (console unchanged), forging is refused, and
  the `x-real-ip` row stays 403: the console part is needed for it.
