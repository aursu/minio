# 64 — Dynamic-timeout tests draw from their own seeded generator

Date: 2026-11-29. Found when CI of #96 (a change to the resiliency test
scripts and a note) failed `Linters and Tests` on
`TestDynamicTimeoutAdjustNormalized`: "Failure to decrease timeout,
expected 1m0s to be less than 1m0s"; the previous head of the same branch
had passed.

## What

`cmd/dynamic-timeouts_test.go`: `TestDynamicTimeoutAdjustExponential` and
`TestDynamicTimeoutAdjustNormalized` create `rand.New(rand.NewSource(0))`
and draw their durations from it, instead of calling `rand.Seed(0)` and
drawing from the package-level generator.

## Why

Both tests feed ten rounds of random durations into a `dynamicTimeout` and
expect the timeout to have gone down. That holds for the sequence seed 0
gives; for some other sequences it does not. The tests fixed the sequence
with `rand.Seed(0)`, which has been a no-op since Go 1.24
(`GODEBUG=randseednop=1` by default; the package-level generator is
seeded randomly). So each run drew a new sequence and the tests failed
now and then.

Measured on the build server (`golang:1.27.4`, the test binary run with
`-test.count=2000` per test): on `master` `Exponential` failed **17** of
2000 runs, `Normalized` **24** of 2000; with the change, 0 of 2000 each.

## Alternatives rejected

- **`GODEBUG=randseednop=0`** for the test binary: brings back a
  deprecated global behaviour for every test in the package.
- **Loosen the assertion** (accept an unchanged timeout): the tests exist to
  show the timeout comes down.
- **Also replace the other `rand.Seed` calls in tests**: checked, none needs
  a fixed sequence — `server_test.go` (`rand.Seed(3)`) then draws through
  `getRandomRange(…, -1)`, which seeds from the clock anyway, and its
  assertions hold for any content; `randomizeBytes`'s explicit-seed path
  has no caller; `benchmark-utils_test.go` seeds from the clock on purpose.
  They are no-ops that do no harm; changing them is not needed for
  correctness.

## Tests

- 2000 runs of each test before and after (above).
- CI of this pull request.
