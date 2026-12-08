# 106 — The fan-out list is decoded after authentication, with at most 10000 entries

Date: 2026-12-07. Follow-up of note 102, from a cross review of #139–#152.

## What

- **`PostPolicyBucketHandler`** (`cmd/bucket-handlers.go`) reads the
  `x-minio-fanout-list` field only as bytes while it reads the form, within
  the same budget as before (about 20 MiB). The entries are decoded after
  the policy signature is checked and after the signer's
  `s3:PutObjectFanOut` on the form's key is checked; then the permission is
  checked for every entry's key, as before.
- **`parseFanOutList`** (`cmd/post-policy-fan-out.go`, new) decodes at most
  `maxFanOutEntries` (10000) entries; one more refuses the request with
  `MalformedPOSTRequest` ("more than 10000 fan-out entries") before any
  object is written. It checks every entry's metadata with
  `fanOutMetadata`, as the handler did.
- **`fanOutMetadata`** also refuses a key that is not a valid header field
  name (`httpguts.ValidHeaderFieldName`), a user metadata prefix without a
  name after it (`x-amz-meta-`), and a key that differs from another only in
  case (`X-Amz-Meta-Role` and `x-amz-meta-role`, `Content-Type` and
  `content-type`). It returns no map for an entry without metadata.
- `golang.org/x/net` becomes a direct requirement (same version, v0.63.0).
- `docs/extensions/fan-out/README.md`: the new limits.
- `fork/test/exploits/fanout-entry-count/`: the live exploit, with
  results.

## Why

Note 102 bounded the list's bytes and took that for a bound on memory. It
was not: the list was decoded while the form was read, before the signature
was checked, so any client could make the server decode it.

Measured on media-gw with the exploit, on the published
`RELEASE.2026-12-06T05-43-55Z.aursu.9` image, one server, peak memory
(cgroup `memory.peak`) added by unauthenticated requests of 20 MiB:

| Requests | `aursu.9` | this change |
|---|---|---|
| 1, minimal entries `{"key":"a"}` (1.75 million) | +818 MB, +1038 MB | +87 MB, +89 MB |
| 1, one entry, its metadata filled with short keys | +310 MB, +311 MB | +67 MB, +72 MB |
| 4 in parallel, minimal entries, limit 2 GB | **OOM-killed** | +282 MB, +320 MB |

The second row is why a limit on the number of entries alone, the
review's first proposal, would not do: one entry's metadata map fills the
whole budget. Decoding after authentication is the review's second
proposal. What remains before the signature check is the cost of reading
the list's bytes into a buffer and a string, as for any form field.

Keys that differ only in case: a plain request cannot send both (header
names are canonical), but a JSON object can. Both were stored, and
`setObjectHeaders` writes each under its lower-case name in map order, so
GET and HEAD returned either value. For the entity headers, one silently
replaced the other. Keys that are not valid header names were stored, and
GET dropped them.

Upstream MinIO has the same code, without even the byte limit.

### The limit of 10000

minio-go (v7.4.1) does not limit the entries of `PutObjectFanOut`. Each
entry is an upload of the same data. 10000 entries of 136 bytes
(`PutObjectFanOutEntry`) take about 1.4 MB besides their strings, which the
list's bytes bound. A larger fan-out is split into several requests.

## Alternatives rejected

- **A limit on the number of entries, still decoded before the signature
  check:** misses one entry with a large metadata map (measured above).
- **A byte limit below the form budget (4 MiB):** a smaller bound for the
  same decoding before authentication; the entries' cost per byte stays.
- **Merging case twins into one value** (the review's patch): a request
  that names one header twice is ambiguous; a plain request cannot make it.
  Refusing says so.
- **No empty `X-Amz-Tagging` for an entry without tags** (the review):
  `fanOutPutObject` stores an empty tagging value, but
  `cleanMetadataKeys` drops it from `UserDefined` and empty tags read as no
  tags; it is not visible through the S3 API. Not changed.

## Not covered

- **Tag conditions** (`s3:RequestObjectTag/*`) are evaluated from the
  request's headers, for a plain POST (whose tags come from the `tagging`
  form field) as for a fan-out entry's `tags`. That is upstream's POST
  policy, not a fan-out gap. MinIO's PUT does not ask for
  `s3:PutObjectTagging` either.
- **The size of an entry's user metadata.** A plain PUT is limited to
  2 KiB by the header size check; a plain POST's form fields are not. An
  authenticated signer allowed fan-out can still put up to the list's
  budget into one entry's metadata.

## Tests

- `TestFanOutMetadata`: invalid names, prefixes without a name, case
  twins (three pairs), no map for empty metadata.
- `TestParseFanOutList`: 10000 entries accepted, 10001 refused; JSON
  errors; an entry with refused metadata.
- `TestPostPolicyFanOut`: a list that cannot be decoded gets
  `SignatureDoesNotMatch` with a wrong secret and `AccessDenied` for a
  form key outside the signer's policy (the list is not decoded before
  either check); 10001 entries refused and none written; case twins
  refused and not written.

On `master` (with a two-line shim for the new names) the new cases fail:
the invalid names and twins are stored, both bad-list requests get 400
from the list, and 10001 entries are accepted and written (556 s).

On media-gw: `go vet ./cmd/`, the fan-out and PostPolicy tests with and
without `-race`, `go build ./...`, golangci-lint v2.15.0 on `./cmd/...`;
the exploit on the published image and on an image of this branch.

**Later (note 113):** a non-blank list that decoded to no entry (`}`,
`]`) passed the fan-out checks and was stored as a plain upload of the
form's key, without `s3:PutObject`. Note 113 refuses a list with no entry.
