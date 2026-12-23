# 214 — Test POST policies hold the date the form is signed with

Date: 2026-12-23. aursu.20, found by the CI of S16a (PR #281).

## What

Tests only:

- `newPostPolicyBytesV4` and `newPostPolicyBytesV4WithContentRange`
  (`cmd/post-policy_test.go`) take the date of their `$x-amz-date`
  condition from the caller; `buildGenericPolicy` passes its `t`, the time
  the callers also sign the form with.
- `TestPostPolicyFanOutSignedList` (`cmd/post-policy-fan-out_test.go`)
  builds each case's policy when it sends the form, with the form's time.

## Why

The builders took `UTCNow()` themselves for an `eq` condition on
`x-amz-date`, which has one-second precision, while the form carried the
date its caller took. `TestPostPolicyFanOutSignedList` built the four
policies before its loop and sent the forms one after another: when a
second boundary fell in between, the case that expects 200 got 403
"Policy Condition failed" (the three others expect 403 anyway). CI of
#281, `make test-race`: the test started at 02:16:17.837 and the refusal
came at 02:16:18.013. The other callers took one time for both and had
the same race in a window of microseconds.

## Alternatives rejected

- **Rerun until it passes:** the race stays, in this test and, with a
  smaller window, in every caller.
- **Drop the date condition:** the tests would no longer check that the
  server enforces it.

## Tests

- A second boundary forced before the 200 case (a sleep, not committed):
  the test on `master` (`de053a30b`) fails 3 runs of 3, on this branch it
  passes 3 of 3.
- `PostPolicy|DirObjectLock` tests, `-race`, 3 runs; the full `./cmd`
  suite; golangci-lint 0 issues.
