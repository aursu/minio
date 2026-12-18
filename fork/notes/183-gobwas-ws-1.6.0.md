# 183 — github.com/gobwas/ws 1.5.0 → 1.6.0

Date: 2026-12-18.

## What

`go.mod`/`go.sum`: `github.com/gobwas/ws` v1.5.0 → v1.6.0. No code change.

## Why

GO-2026-7150 is filed against `gobwas/ws` before 1.6.0. Its code is in the
`wsflate` package (per-message compression), which we do not import: the
only user of the module is `internal/grid` (`grid.go`, `connection.go`,
`manager.go`), and it imports `ws` and `wsutil` only. govulncheck on master
therefore reports nothing reachable; the bump is taken so that scanners
that read `go.mod` alone stop listing the module, and so that the next
real fix in it is a small step (Alexander, 2026-12-18: yes, in aursu.18).

What else changes in the code we do use, from the module diff
(`ws@v1.5.0` against `ws@v1.6.0`, non-test files): stricter checks of the
handshake and frames: the `Sec-WebSocket-Key` nonce is validated as
base64 of 16 bytes (`checkNonce`) instead of by length, close codes and the
HTTP version are checked as RFC 6455 says, plus fixes in `wsutil`'s
writer, cipher and UTF-8 reader. Our grid client and server are both this
same library, so they send what the stricter side accepts.

## Why not the obvious alternative

**Leave it, since the vulnerable package is not imported:** that is the
correct security reading, and it stays true. The cost of the bump is a
change in the internode transport, which is why it is its own commit and
PR and passes the grid tests and the distributed CI jobs before a release.

## Tests

- `go test ./internal/grid/...`: ok.
- `govulncheck ./...`: "No vulnerabilities found".
- Distributed and site-replication CI jobs exercise grid between nodes.
