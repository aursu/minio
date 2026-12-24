# 243 — DeleteObjects answers a caller who can delete nothing before the read

Date: 2026-12-24. aursu.21 S35, decision D63 (Hans, by the rule of
2026-12-23); follows note 238 (review 19 B2) and note 205.

## What

`DeleteMultipleObjectsHandler` (`cmd/bucket-handlers.go`) no longer
ignores the result of its first `checkRequestAuthType` (object `""`).
`deleteObjectsRefusedUnread` answers that result before the body is read
when:

- **the authentication failed:** any code but `ErrNone` and
  `ErrAccessDenied` (`SignatureDoesNotMatch`, `InvalidAccessKeyId`, an
  expired presigned request and the like). Every entry would fail alike;
  for the two signature codes the per-object loop already ended the whole
  request with the same error, after the read;
- **an anonymous caller is refused** (`AccessDenied`) and no statement of
  the bucket's policy can allow an anonymous `s3:DeleteObject`:
  `anonymousDeleteAllowedSomewhere` looks for an `Allow` statement whose
  principal matches an anonymous caller and whose actions include
  `s3:DeleteObject` (and `NotAction` does not). Its resources and
  conditions are not evaluated. No bucket policy means nothing is allowed.

An authenticated caller refused on the bucket as a whole (an IAM user
allowed on some keys only), and an anonymous caller whose bucket policy
has such a statement, are read and answered per object, as before.

## Why

Note 238 bounded the body (6.4 MB) because the handler read it before it
answered anyone: an anonymous request made a node hold the whole body.
Its limits kept the attack, about thirty times dearer. Measured live
(home repo `workspace/minio-fork/tools/s35-aursu21/d63-delete-objects-unread.sh`),
aursu.20 with 64 KiB of a 6 MB body sent and the rest held back: no answer
in 5 s for an anonymous caller without a policy and for a wrong
signature; after the rest, 200 with `AccessDenied` per entry and 403
`SignatureDoesNotMatch` (`d63-delete-objects-unread-aursu20.log`).

Honest callers lose nothing: such a request deletes nothing today. Only
the shape of the refusal changes for an anonymous caller without any
anonymous delete right: one 403 `AccessDenied` instead of a 200 that
lists each entry as `AccessDenied`.

## Alternatives rejected

- **Keep the bound only (note 238):** the attack stays, thirty times
  dearer.
- **Refuse every caller refused on the bucket as a whole:** an IAM user
  or a bucket policy may grant `s3:DeleteObject` on some keys only; the
  check on object `""` refuses them, and they must keep their per-object
  answers.
- **Evaluate the statement's resources and conditions for "some key":**
  resources are patterns with policy variables, conditions depend on the
  request; deciding "some key matches" exactly is a policy engine of its
  own. Skipping them can only let a caller through to the per-object
  checks, never refuse one who has a right.
- **Refuse only the two signature codes:** an expired presigned request
  or a disabled key would still make the node read the body for answers
  that are all the same.

## Limits

- An anonymous caller still makes the node read the body when the bucket
  policy has any anonymous delete statement, whatever its resources; an
  authenticated caller with valid credentials still does, as note 238
  bounds.
- The early answer leaves the rest of the body unread; Go's server then
  does not reuse the connection (read from its documentation, not
  measured).

## Tests

- `cmd/delete-objects-refused-unread_test.go`,
  `TestDeleteObjectsRefusedUnread` (a body reader that counts the bytes
  the handler reads): a wrong secret, an unknown access key, an anonymous
  caller without a policy and with a policy that allows only
  `s3:GetObject` get 403 (`SignatureDoesNotMatch`, `InvalidAccessKeyId`,
  `AccessDenied`) with 0 bytes read; a user allowed to delete under
  `public/` and an anonymous caller allowed under `public/` get
  `public/object` deleted and `private/object` refused in a 200, after
  the whole body; the owner deletes both.
- On `master` (`b9e87f050`) the test fails: all four refusals read the
  100-byte body first, and the two anonymous ones answer 200.
- Mutations, each caught: authentication failures not refused early; the
  anonymous refusal removed; a statement's actions ignored (any anonymous
  `Allow` counts); every `AccessDenied` refused early (the user allowed
  under `public/` gets 403).
- `TestAPIDeleteMultipleObjectsHandler`, `TestDeleteObjectsBodyLimit`,
  `TestDeleteObjectsClientReplicationState`, `TestDirObjectLockDeleteObjects`
  and `TestDirSuffixKeyRefused` pass.
- Live, the branch binary over the aursu.20 image, the same stand
  (`d63-delete-objects-unread-branch.log`): cases 1 and 2 answered 403 at
  once, after 64 KiB of the 6 MB; case 3 waited for the body, then
  deleted `public/object` and refused `private/object`, as on aursu.20.
