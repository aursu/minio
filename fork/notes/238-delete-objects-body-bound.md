# 238 — A DeleteObjects body is bounded by what 1000 entries need

Date: 2026-12-24. aursu.20 S34, review 19 B2 (Fable 5.2, before the tag);
decision D61.

## What

`DeleteMultipleObjectsHandler` (`cmd/bucket-handlers.go`) reads and parses
at most `maxDeleteObjectsBody` bytes, 6,400,000:

    maxDeleteList * (6*1024 + 256)

that is 1000 entries, each a key of at most 1024 bytes with every byte
XML-escaped at worst (`&quot;`, 6 bytes), plus 256 bytes per entry for the
markup, a version ID and indentation. A larger `Content-Length` is refused
with `EntityTooLarge` before the body is read, as before; only the bound
changed. It was `2 * 100000 * 1024` (204.8 MB), sized for a list of
100,000 keys.

## Why

The handler reads the body before a caller without permission is
answered: since note 205 it authenticates first, but ignores the result,
so that `GetBucketInfo` and the per-object checks give S3's errors, and the
body is read whole to compare its payload hash. An anonymous
`POST /<bucket>?delete` made a node hold up to 204.8 MB per connection,
and parsing used about two to three times that. Review 19
(home repo `workspace/minio-fork/poc-review-19/delete-objects-memory/`):
four anonymous connections killed a server limited to 1 GiB (OOM, exit
137) on the release candidate and on aursu.19 alike, before any of them
had an answer.

A request may name 1000 keys at most (`maxDeleteList`, refused after
parsing otherwise), so a body above the new bound never was a valid
request.

## Alternatives rejected

- **Refuse before reading when authentication failed, or when an
  anonymous caller has no policy on the bucket:** it changes the errors
  S3 clients see (a refused entry is reported per object in a 200 today).
  It needs its own decision; the bound is the minimal change and makes the
  attack about thirty times more expensive.
- **A bound from Go's escaping (5 bytes a byte):** other clients escape a
  quote as `&quot;`; the bound takes the longest named entity.

## Limits

- The attack is more expensive, not closed: an anonymous connection still makes
  a node read up to 6.4 MB before its answer, so many connections at
  once still cost memory.
- A body of 1000 long keys that also carries more than 256 bytes of
  white space or other markup per entry is refused. No client is known to
  send one.

## Tests

- `cmd/delete-objects-body-limit_test.go`, `TestDeleteObjectsBodyLimit`:
  the largest honest body, 1000 keys of 1024 bytes with every quote sent
  as `&quot;` and a version ID (6,170,042 bytes, under the bound), deletes
  all 1000; a body one byte over the bound, anonymous and signed, is
  refused with `EntityTooLarge`.
- On `master` (`1ec29bf72`) with the bound given to the test only, both
  over-bound requests answer 200: the body was read and parsed.
- Mutations: the old bound, and a bound from Go's escaping (5 bytes),
  are caught. The old bound kept only in the `readRequestBody` call
  survives, and is equivalent: the `Content-Length` check before it
  refuses a longer body, and the server reads no more than
  `Content-Length`.
- Live (home repo `workspace/minio-fork/tools/s34-review-19/delete-objects-memory/`),
  the branch binary on the aursu.19 image limited to 1 GiB: 4 and 10
  anonymous connections, each declaring a 204,800,000-byte body, got 400 at once;
  memory stayed at 140 MiB, the server was not killed. On aursu.19 and
  `master` the same run ended in OOM (review 19).
