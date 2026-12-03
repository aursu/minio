# 86 — The dangling-deletion audit record names each drive's error again

Date: 2026-12-02.

## What

`cmd/erasure-object.go`, `joinErrs`: the loop ranged over its own empty
result string instead of `errs`, so it always returned "". It now ranges
over `errs`.

## Why

`deleteIfDangling` sends an audit record for every dangling object it
deletes, with the tag `merrs`: each drive's error when the metadata was
read. That tag is the only record of why the object was judged dangling
(how many drives had no `xl.meta`, which were offline). It was always
empty, so a deletion could not be explained after the fact. Note 67 found
it; pgsty `9dd1dc17` fixed the same line.

## Alternatives rejected

None worth naming: the intended behaviour is clear from the function and
its use.

## Tests

- `TestJoinErrs` (`cmd/erasure-object_test.go`): no errors, one `nil`,
  and `nil` plus two errors in drive order. On `master` the last two
  return "".
- Live (build server): one node, 4 drives, EC:2, an audit webhook to a
  small HTTP receiver; `xl.meta` removed from 3 drives, then
  `mc admin heal --remove`. The deletion's audit record:

  | | `merrs` |
  |---|---|
  | aursu.7 | `""` |
  | this change | `file version not found,file version not found,file version not found,<nil>` |
