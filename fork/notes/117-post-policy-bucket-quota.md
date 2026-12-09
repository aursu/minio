# 117 — PostPolicy uploads obey the bucket's hard quota

Date: 2026-12-08. From a review of #155–#162 (finding F7b); the gap is
upstream's, listed under "Not covered" in note 102.

## What

`PostPolicyBucketHandler` (`cmd/bucket-handlers.go`) checks the bucket's
hard quota with `enforceBucketQuotaHard`, as PUT does:

- **plain upload:** before `PutObject`, with the file's size: `actualSize`
  when the file was read into memory (inline), otherwise
  `r.ContentLength - headerLen`;
- **fan-out:** after the data is read (at most 16 MiB) and before the
  first entry is written, with the data size × the number of entries.

Over the quota the request gets `XMinioAdminBucketQuotaExceeded` (400), the
answer PUT gives, and nothing is written.

`fork/test/exploits/post-quota/`: the live exploit, with results.

## Why

`enforceBucketQuotaHard` (`cmd/bucket-quota.go`) is called by PUT,
CopyObject, the snowball extract upload and multipart parts, not by the
PostPolicy handler. A writer could bypass a hard quota with POST: up to
5 GiB per plain request, and through fan-out up to 10000 copies of up to
16 MiB in one request — more than any single PUT may write.

Measured with the exploit on media-gw, bucket with a hard quota of 1 MiB:

| Request | aursu.10 | this change |
|---|---|---|
| plain POST, 1 KiB (control) | 204, stored | 204, stored |
| PUT, 32 MB (control) | refused | refused |
| plain POST, 2 MiB | **204, stored** | 400, not stored |
| fan-out, 4 × 512 KiB | **200, all stored** | 400, none stored |

## How

The quota check needs a size before the data is written. A plain upload
that is not inlined is streamed into `PutObject`, so its size is not known
in advance; the request body less the form fields read so far is an upper
bound, larger than the file by the multipart boundaries and the file
part's headers ~~(a few hundred bytes). A file a few hundred bytes below the
remaining quota may therefore be refused~~ (**corrected 2026-12-09**, review
06, measured: the upper bound exceeds the file by 1209 bytes for a 9-field
form, 3389 for 29 fields, 12 109 for 109: the boundaries and headers of every
form part count, not only the file's; under a 1 MiB hard quota files 300,
600 and 1000 bytes below it were refused by POST and accepted by PUT, 1500
and 3000 below accepted by both). A file that close to the remaining quota
may therefore be refused where a PUT of the same file is not; it is always
an over-estimate, so the quota cannot be bypassed; the quota is approximate
anyway (its usage part follows the scanner).

A fan-out writes one copy of the data per entry; the check counts all of
them before the first is written, so a request is refused as a whole, as
its other checks (permissions, metadata) already are.

## Alternatives

- **Check each fan-out entry as a separate PUT.** Each 512 KiB copy passes
  a 1 MiB quota; the bucket's usage is updated only by the scanner, so the
  copies of one request would never see each other.
- **Check after the plain file is read.** For a streamed file that means
  writing it first; PUT also checks before.
- **Use `hashReader`'s size.** It is -1 for a file that is not inlined,
  and `enforceQuotaHard` skips a negative size.

Not changed: a bucket's default retention (Object Lock) is still not
applied to POST uploads (note 102); that is a question of behaviour, not of
the quota.

## Tests

- `TestPostPolicyBucketQuota` (`cmd/post-policy-quota_test.go`): a hard
  quota of 1 MiB set through the bucket metadata; a 2 MiB plain POST and a
  fan-out of 4 × 512 KiB get 400 `XMinioAdminBucketQuotaExceeded` and write
  nothing; a 1 KiB plain POST (204) and a fan-out of 2 × 1 KiB (200)
  succeed. On `master`'s code the two over-quota uploads are written.
- On media-gw: the PostPolicy and fan-out tests and every `cmd` test
  matching `Quota|PutObject|Bucket` with `-race`, `go vet ./cmd/`,
  golangci-lint v2.15.0 (0 issues); the exploit on the published aursu.10
  image and on an image of this branch.
