# 112 — msgp `v1.6.5-aursu.3`, madmin-go `v3.0.110-aursu.2`

Date: 2026-12-08. Follow-up of notes 93 and 98.

## What

- `go.mod`: `replace github.com/tinylib/msgp => github.com/aursu/msgp
  v1.6.5-aursu.3` (was `aursu.2`) and `replace
  github.com/minio/madmin-go/v3 => github.com/aursu/minio-madmin-go/v3
  v3.0.110-aursu.2` (was `aursu.1`); `go.sum` follows.
- No generated file changes. All 35 `*_gen.go` files and their tests were
  regenerated with the generator of the new `replace` (`go build -o msgp
  github.com/tinylib/msgp`, then `go generate -run 'go:generate msgp'
  ./...`): every one was rewritten, none differs.

## Why

`aursu.3` changes only the generator (aursu/msgp #4, its note 02): a slice
or map of a type that leads back to itself no longer reserves 1024
elements per nesting level on the word of a header. MinIO has no such
type, hence no diff here. madmin-go has one, `RPCMetrics`
(`ByDestination`, `ByCaller`); `v3.0.110-aursu.2` is madmin-go regenerated
with `aursu.3` (aursu/minio-madmin-go #3, its note 02), and only those
two maps change.

`RPCMetrics` reaches the server inside `RealtimeMetrics`, which peers
send as JSON, so the server's behaviour does not change. The bump keeps
the generator MinIO's `go generate` installs (the `tool` line) equal to
the one that generated madmin-go, and gives clients built from this
module the bounded decoder.

## Why not leave the pins

With `aursu.2` here and madmin-go on `aursu.2`, the next regeneration of
a MinIO file would use an older generator than the madmin-go code it
links, and a recursive type added later would get the per-level reserve
without anyone noticing. The bump costs nothing: the runtime is the same
and no MinIO generated code changes.

## Tests

On media-gw, Go 1.27.4: `go mod tidy`, the regeneration above (no diff),
`go build ./...`, `go vet ./cmd/ ./internal/...`. Full CI on the PR.
