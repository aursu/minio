# 118 — PostPolicy uploads get the bucket's default retention

Date: 2026-12-08. The gap is upstream's, listed under "Not covered" in note
102.

## What

- **`postPolicyDefaultRetention`** (`cmd/bucket-object-lock.go`, new): for a
  bucket with Object Lock and a default retention, the object-lock metadata
  of that retention — the bucket's mode and `objectlock.UTCNowNTP()` plus its
  validity ~~— after checking `s3:PutObjectRetention` on every key the request
  writes~~. Nothing for other buckets. **Corrected 2026-12-10 (note 125):**
  no permission is checked.
- **`PostPolicyBucketHandler`** (`cmd/bucket-handlers.go`) calls it after the
  form's metadata is extracted, with the form's key for a plain upload or
  every entry's key for a fan-out, adds the result to the plain upload's
  metadata, and passes it to the fan-out as `fanOutOptions.Retention`;
  `fanOutPutObject` adds it to every entry's metadata.
- `fork/test/exploits/post-retention/`: the live exploit, with results.

## Why

PUT, CopyObject, the snowball extract upload and multipart create call
`checkPutObjectLockAllowed`, which gives a new version the bucket's default
retention. The PostPolicy handler called none of it, and its form fields
cannot carry `x-amz-object-lock-*` (`extractMetadataFromMime` keeps only the
supported headers and user metadata; fan-out entries refuse those keys, note
102). On a bucket meant to be WORM, any writer stored unprotected versions
by using POST. Measured with the exploit on media-gw (default retention
GOVERNANCE 1d):

| Upload | aursu.10 | this change |
|---|---|---|
| PUT (control) | locked, delete refused | locked, delete refused |
| plain POST | **no retention, deleted without bypass** | locked, delete refused |
| fan-out, 2 entries | **no retention, both deleted** | locked, delete refused |

## How

~~The permission follows PUT (Alexander, 2026-12-08: option A):
`checkPutObjectLockAllowed` refuses a PUT that would get a default retention
when the signer lacks `s3:PutObjectRetention` on the key. The POST does the
same on the form's key, or on each fan-out entry's key (the form's key is not
written by a fan-out). The check uses the handler's `isAllowed`, because
`isPutActionAllowed` does not know the PostPolicy authentication type.~~

**Corrected 2026-12-09 (note 125):** this premise was false.
`isPutActionAllowed` returns `ErrNone` for `s3:PutObjectRetention` when a
request carries no retention headers (`cmd/auth-handler.go`, "Can happen
when bucket has default lock config set"), so a PUT that only gets the
bucket's default retention needs no such permission. Option A, chosen on
that premise, made POST stricter than PUT; note 125 removes the check
(option B).

The retention date comes from `objectlock.UTCNowNTP`, and an error there
answers `ErrObjectLocked`, as for a PUT. A bucket whose lock configuration
cannot be read answers `ErrInvalidBucketObjectLockConfiguration`, as for a
PUT.

## Alternatives

- **Apply the default retention without `s3:PutObjectRetention`** (option
  B). ~~Closer to AWS, but POST would behave differently from PUT on the same
  server.~~ **Corrected 2026-12-10:** PUT does the same (see How); note 125
  takes this option.
- **Call `checkPutObjectLockAllowed` itself.** It reads retention and legal
  hold from the request's HTTP headers, which a POST never honoured: a new
  feature, not a fix. It also takes the PUT authentication path for its
  permission checks.

Not changed: a retention or legal hold requested by a POST client is still
not accepted.

## Tests

- `TestPostPolicyDefaultRetention` (`cmd/post-policy-retention_test.go`): a
  bucket with Object Lock and default retention GOVERNANCE 1 day. As root a
  plain POST and a 2-entry fan-out get GOVERNANCE for about a day; ~~a user
  with `s3:PutObject` and `s3:PutObjectFanOut` but not `s3:PutObjectRetention`
  gets 403 for both and nothing is written; with `s3:PutObjectRetention` the
  plain POST succeeds and is locked;~~ a bucket without Object Lock is
  unchanged. On `master`'s code: no retention~~, and the user without the
  permission writes~~. **Corrected 2026-12-10 (note 125):** the test now
  checks that the user without `s3:PutObjectRetention` gets the lock on PUT,
  plain POST and fan-out.
- On media-gw: the PostPolicy and fan-out tests and every `cmd` test
  matching `ObjectLock|Retention|LegalHold|PutObject|Bucket` with `-race`,
  `go vet ./cmd/`, golangci-lint v2.15.0 (0 issues); the exploit on the
  published aursu.10 image and on an image of this branch.
