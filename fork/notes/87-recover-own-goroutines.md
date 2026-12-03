# 87 — A panic on our own goroutines fails the request, not the node

Date: 2026-12-02.

## What

Three places run work on a goroutine the server starts itself, where no
`recover` of `net/http` or the grid reaches. Each now recovers a panic,
logs it with its stack (`internalLogIf`, error kind) and returns it as an
error that wraps `xioutil.ErrRecoveredPanic`:

1. **The GET read goroutine** (`GetObjectNInfo`, `cmd/erasure-object.go`):
   the panic closes the pipe with the error, so the client's read fails.
2. **`HealObject`** (`cmd/erasure-healing.go`), run by the background heal
   workers, heal sequences and the scanner: that heal returns the error.
3. **`xioutil.WithDeadline`** (`internal/ioutil/ioutil.go`), which runs
   storage work such as `CheckParts` on its own goroutine: the call returns
   the error. `ioutil` cannot log through `cmd`, so `cmd` sets the hook
   `xioutil.OnPanic` at start-up.

`cmd/recovered-panic.go` holds `recoveredPanic` (log and wrap) and
`recoverInto` (deferred directly: `recover` stops a panic only when the
deferred function itself calls it).

## Why

Note 52 found that a crafted `xl.meta` panicked in all three places, and an
anonymous GET took down every node. It fixed the cause (geometry checked on
decode) and left the `recover` as a separate decision: it turns a missed
check into a failed request, and could hide the next defect. Decided now:
one object, or one internode payload, must not take a node down, and the
stack in the log keeps the defect visible. pgsty `a36fd8ff` covers only
`WithDeadline`; the GET and heal panics were on the other two goroutines.

## Alternatives rejected

- **Leave the process to crash**: a crash is loud, but here one request
  with a bad object ends every node it reaches, and repeats for as long as
  the object exists (note 52's live check).
- **Recover only in `WithDeadline`** (pgsty): the GET and heal panics of
  note 52 were not on that goroutine.
- **A recover in every goroutine**: most do bounded work on values the
  server built itself; these three run work driven by stored objects and
  peers.

## Tests

- `TestWithDeadlinePanic` (`internal/ioutil`): a panicking work returns an
  error wrapping `ErrRecoveredPanic` and the zero value, and `OnPanic`
  receives the panic with a stack; non-panicking work is unchanged.
- `TestRecoverInto` (`cmd`): a deferred `recoverInto` turns a panic into the
  function's error, and leaves the function's own error alone.
- `make lint`: 0 issues.
- Live, fault injection (build server): a test-only `panic` added to the
  read and to `healObject` for an object named `panic-me`, built on `master`
  and on this branch, never committed. One node, 4 drives:

  | | GET `panic-me` | `mc admin heal` of `panic-me` |
  |---|---|---|
  | `master` + injection | server exits (status 2, fatal panic) | server exits |
  | this branch + injection | client gets "internal error"; server running; another object reads intact; stack logged | heal fails; server running; stack logged |

  No real trigger is left on these paths: note 52's checks stop the known
  one.
