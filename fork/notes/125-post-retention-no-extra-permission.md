# 125 — A POST needs no s3:PutObjectRetention for the bucket's default retention

Date: 2026-12-09. Corrects note 118 (#170, aursu.11).

## What

- `postPolicyDefaultRetention` (`cmd/bucket-object-lock.go`) takes only the
  bucket: it returns the bucket's default retention for a POST, with no
  permission check. Its `keys` and `isAllowed` parameters and the loop that
  required `s3:PutObjectRetention` on every key are gone.
- `PostPolicyBucketHandler` (`cmd/bucket-handlers.go`) no longer builds the
  list of keys for that check.
- `TestPostPolicyDefaultRetention`: a user with `s3:PutObject` and
  `s3:PutObjectFanOut` only now gets the bucket's retention on a PUT, a plain
  POST and a 2-entry fan-out alike.
- Corrections, marked as such: note 118 ("How"), `fork/releases/aursu.11.md`
  (the "Changes you may notice" and "Upgrade notes" lines on
  `s3:PutObjectRetention`), `fork/reports/16-release-aursu.11.md`.

## Why

Note 118 chose to require `s3:PutObjectRetention` (option A) because "a PUT
that would get a default retention is refused when the signer lacks it".
That premise was false. `isPutActionAllowed` (`cmd/auth-handler.go`) returns
`ErrNone` for that permission when the request asks for no retention of its
own ("Can happen when bucket has default lock config set", upstream since
2020), and every PUT-like path — PUT, CopyObject, the extract upload,
multipart create — passes that result to `checkPutObjectLockAllowed`, which
then applies the default retention. So since aursu.11 a POST was refused
with 403 where a PUT by the same user passed.

An independent check of a review of #169–#180 measured it: on a bucket with
default retention GOVERNANCE 1 day, a user with only `s3:PutObject` (and
`s3:PutObjectFanOut`) got 200 and a locked version for PUT, CopyObject and
CreateMultipartUpload, and 403 for a plain POST and a fan-out.

The aursu.11 upgrade note made it worse: it told administrators to grant
`s3:PutObjectRetention` to uploaders, which also lets them set their own
retention, COMPLIANCE included, on new versions.

## Alternatives rejected

- **Keep the check and correct only the text:** POST would stay stricter
  than PUT for no protection: the default retention is the bucket owner's
  setting, not the uploader's choice.
- **Check `s3:PutObjectRetention` only when a POST asks for a retention:** a
  POST never accepts one, so there is nothing to check. Form fields
  `x-amz-object-lock-*` are refused (403) when the policy does not name
  them, as any form field is, and ignored when it does (corrected
  2026-12-10, note 128: "dropped" said only the second).
- **Also check `retentionCfg.Mode.Valid()`** (the review's suggestion):
  dead code — the lock configuration parser refuses any other mode.

## Tests

On a Linux build host with `golang:1.27.4`:

- `TestPostPolicyDefaultRetention` with `-race`: root and the user without
  `s3:PutObjectRetention` get GOVERNANCE for about a day on PUT, plain POST
  and both fan-out entries; a bucket without Object Lock is unchanged.
- Mutation: refusing the POST again (`ErrAccessDenied` after the
  default-retention lookup) fails the test with 403 `AccessDenied`.
- Every `cmd` test matching `PostPolicy|ObjectLock|Retention|FanOut` with
  `-race`: ok; `go vet ./cmd/`, golangci-lint v2.15.0 on `./cmd/...`: 0
  issues.
