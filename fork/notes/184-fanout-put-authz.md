# 184 — POST fan-out entries authorized as the PUTs they are (CVE-2026-55801)

Date: 2026-12-18.

## What

A PostPolicy upload with an `x-minio-fanout-list` writes one object per
entry, each with its own key, metadata and tags. Each entry is now checked
as the PUT it performs, before any entry is written; one refusal refuses the
whole form (`cmd/bucket-handlers.go`, `PostPolicyBucketHandler`):

- **Permission.** Every entry needs `s3:PutObjectFanOut` **and
  `s3:PutObject`** on its key. `s3:PutObject` is evaluated with the entry's
  own tags as the request tags (`requestTaggingHeader`, as for archive
  entries), not the form's: the entry stores its tags, the form's are not
  stored. The form's own key is not written and still needs
  `s3:PutObjectFanOut` only.
- **Signed policy.** `checkPostPolicyEntry` (`cmd/post-policy-fan-out.go`)
  holds each entry to the policy's conditions on the fields the entry gives
  for its own object: the entity headers of `fanOutMetadataHeaders`
  (`Content-Type`, `Cache-Control`, ...), user metadata (`x-amz-meta-*`,
  `x-minio-meta-*`) and `$tagging` (compared as tag sets). A field the entry
  does not set is checked as empty, as a form without the field is. This
  extends note 134, which did the same for `$key`.
- **Encryption.** The checks that refuse SSE-C together with SSE-S3 or
  SSE-KMS, and SSE-C copy fields, read the form's fields instead of the
  POST's HTTP headers: the upload takes its encryption from the form
  (`crypto.IsRequested(formValues)`), and so do conditions
  (`postFormFieldsKey`). A form naming two kinds is refused with 400, as a
  PUT naming them in its headers is; before, one kind was stored while
  conditions also saw the other. #248 (note 178), merged first, made the
  same change to these three checks; after the merge the code is one, and
  `TestPostPolicyEncryptionKinds` guards it.

## Why

CVE-2026-55801 (public, fixed in relvo-labs/granary since 2026-12-04, #105,
#120, #127): a fan-out checked only `s3:PutObjectFanOut`. That action has
no tag or encryption condition keys (minio-pkg `policy/action.go`), and a
`Deny` on `s3:PutObject` does not name it, so any user with `s3:*` or
`readwrite` wrote past a `Deny s3:PutObject` on a prefix or a tag. In an
unversioned bucket an overwrite is data loss. Found missing in the
re-evaluation of 2026-12-17 (P0 #1).

The exploit (`fork/test/exploits/fanout-put-deny/`) on the published
aursu.17 image: an entry under a denied prefix, an entry with a denied tag,
an entry stored as `text/html` against a policy signed for `image/*`, and a
user with `s3:PutObjectFanOut` only — all written (200). With this change
all four are refused (403) and nothing is written; allowed fan-outs and
plain POSTs are unchanged.

The other axes granary fixed are already closed here: entry metadata that
names internal state, Object Lock or response headers is refused (note
102), a list without entries is not a plain upload (note 113), POST retention comes only from the bucket default (note 118),
the list is decoded after the signature and named in the signed policy
(notes 106, 134).

An existing test (`TestPostPolicyFanOut`, "fan-out only, one entry")
asserted that a user with `s3:PutObjectFanOut` and no `s3:PutObject`
writes an entry: it ratified the defect. It now asserts 403 and that
nothing is written.

## Behaviour changes

- A fan-out needs `s3:PutObject` on every entry's key, in addition to
  `s3:PutObjectFanOut`. Policies that grant `s3:*` or `readwrite` are
  unaffected; a policy that grants `s3:PutObjectFanOut` alone stops working.
- An entry must meet the signed policy's conditions on `Content-Type`, the
  other entity headers, user metadata and `$tagging`: a form whose policy
  pins such a field writes only entries that carry the same value.
- A POST form that names SSE-C and SSE-S3 (or SSE-KMS) is refused with
  400 `InvalidArgument`.

## Alternatives rejected

- **Refuse fan-out altogether.** A few lines, but breaks clients that use
  it; Alexander chose to keep it working (D9, 2026-12-18).
- **Check `s3:PutObject` instead of `s3:PutObjectFanOut`.** A policy that
  allows `s3:PutObject` but not fan-out would then fan out; both are needed.
- **Treat an entry's missing field as unconstrained.** An entry without
  `Content-Type` gets one from its key's extension (`a.html` → `text/html`),
  which escapes a `$Content-Type` condition; absent is checked as empty, as
  for a plain form.
- **Evaluate entry tags against the form's tagging condition by string.**
  The entry gives a map, the form an XML document; the same set in another
  order would differ. Compared as tag sets.

## Tests

`cmd/post-policy-fanout-authz_test.go` (new) and
`cmd/post-policy-fan-out_test.go`, on both object layers:

- `TestPostPolicyFanOutPutObject`: denied prefix, denied tag, form key under
  a denied prefix (allowed: not written), plain POST with denied form tags
  (control), `s3:PutObject` without `s3:PutObjectFanOut`;
- `TestPostPolicyFanOutEntryConditions`: `$Content-Type` (other value,
  missing with an `.html` key, matching), `$x-amz-meta-level` (other,
  missing, matching), `$tagging` (other, none, matching);
- `TestPostPolicyEncryptionKinds`: SSE-S3 + SSE-C plain and fan-out,
  SSE-KMS + SSE-C plain;
- `TestPostPolicyFanOut`: fan-out-only user now refused.

On `master` before #248 (`e4b6274e0`) every new case fails (entries
written with 200; the encryption forms get 501 or 200 instead of 400); on
the branch all pass. With #248 merged, the encryption cases pass on
`master` too, the fan-out cases still fail there. Full
`go test ./cmd/` and `golangci-lint` v2.15.0: see the PR.
