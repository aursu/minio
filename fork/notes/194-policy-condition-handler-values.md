# 194 — A condition value is the value the handler acts on

Date: 2026-12-19.

## Why

`getConditionValues` (`cmd/bucket-policy.go`) gave policies the request's
spelling of a value. The handlers act on a parsed value. Wherever the two
differ, a Deny on one value can be bypassed by a spelling that the handler
reads as that value. Measured on `master` `c52072101`, one user per case, each
with `s3:*` on its bucket and one Deny:

| Case | Deny | Bypass on `master` |
|---|---|---|
| L1 | `s3:object-lock-mode` = `COMPLIANCE` | `compliance`, `Compliance` on PUT, CopyObject and multipart: 200, COMPLIANCE stored |
| L2 | `s3:object-lock-legal-hold` = `ON` | `on`, `On` on the same paths: 200, legal hold ON |
| L3 | `s3:PutObjectRetention` when `s3:object-lock-remaining-retention-days` > 30 | retention by header on PUT, CopyObject and multipart: 200 for 3650 days; the key was not a value there |
| V1 | `s3:versionid` = ID | GET and DELETE with ` ID`, `ID `, upper case: 200, the version deleted. **DeleteObjects with the exact ID: 200, the version deleted** |
| E1 | `s3:x-amz-server-side-encryption` = `AES256` | `aes256`, `Aes256`: 200, AES256 stored |
| E2 | `s3:x-amz-server-side-encryption-aws-kms-key-id` = key | `arn:aws:kms:key`: 200, encrypted with that key |
| F4 | `s3:x-amz-content-sha256` = `UNSIGNED-PAYLOAD` | presigned V4 PUT that names no hash: 200; the server takes it as `UNSIGNED-PAYLOAD` |
| C1 | an OpenID policy that needs SSE, denies one version, lists only `public/` | ID token claims named `x-amz-server-side-encryption`, `versionid`, `prefix`: all three Denies bypassed |

String claims became values under their lower-case names, after the server's
values. The policy engine looks a key up in its header spelling and then in
its lower-case name. So a claim replaced `username`, `versionid`,
`principaltype`, `prefix`, `delimiter`, `max-keys` and the `object-lock-*`
values. It also stood in for an `x-amz-*` header the request did not send.

DeleteObjects checked each entry with `checkRequestAuthTypeWithVID`, which
puts the entry's version in the request info only. The condition value came
from the query, which names no version, so a Deny on `s3:versionid` never held
there.

## What

Decision D20 (b), Alexander 2026-12-19: every case above that lives in
`getConditionValues`.

1. **Lock mode and legal hold headers** are values in upper case, as
   `parseRetMode` and `parseLegalHoldStatus` read them.
2. **A retain-until-date header gives `object-lock-remaining-retention-days`**,
   counted as `enforceRetentionBypassForPut` counts it for
   `isPutRetentionAllowed`: whole days from now, rounded up. A write that sets
   retention by header is checked for `s3:PutObjectRetention` with it, as
   PutObjectRetention is.
3. **The version ID is canonical** (`canonicalVersionID`). It is trimmed and,
   for a UUID in any form `uuid.Parse` takes, put in lower-case dashed form.
   The server looks a version up by its 16 bytes, so `{ID}`, `urn:uuid:ID` and
   32 hex digits name it too. `null` stays `null`.
4. **DeleteObjects passes each entry's version** in `requestVersionIDHeader`
   for the checks on that entry and removes it after the loop, as
   `checkCopySourceAuth` does for a copy source.
5. **SSE**: any `x-amz-server-side-encryption` value that asks for SSE-S3
   (`crypto.S3.IsRequested`: anything but `aws:kms` in any case) is `AES256`.
   The KMS key ID is two values: the ID without the ARN prefix, which
   `crypto.S3KMS.ParseHTTP` uses, and the ARN, which the server reports. The
   engine matches a Deny on either name.
6. **`x-amz-content-sha256` is the hash the signature check takes**
   (`getContentSha256Cksum`) on every V4 request but POST: on a presigned
   request the query's, else the header's, else `UNSIGNED-PAYLOAD`; on a
   header-signed request the header's, else the hash of an empty payload.
7. **Claims do not replace a value or name a request value.** A string claim
   is added under its lower-case name without an `ldap` prefix only if no value
   has that name yet and the name is not one a request sets (`x-amz-*`,
   `object-lock-*`, `prefix`, `delimiter`, `max-keys`). The one exception is
   upstream's: for LDAP credentials (claim `ldapUser` equal to the parent user)
   `ldapUsername` is `username`, which `ldap:username` reads. `jwt:*` keys,
   `ldap:user`, LDAP attributes and `groups` are as before.

## Alternatives rejected

- **Only L1 to L3 (D20 (a)).** The other cases are the same class in the same
  function. Fixing them later means the same review twice.
- **Normalize in the policy engine** (`aursu/minio-pkg`, case-insensitive
  matching for some keys). The engine does not know how the server parses a
  value: version IDs, SSE values and payload hashes are not case questions.
  The server knows, so it gives the parsed value.
- **Reject the spellings the handler accepts** (lower-case mode, upper-case
  version ID). It would break clients that work today.
- **Give claims their own prefix (`jwt:`) only.** Upstream policies read
  claims under bare names (`${jwt:sub}` is `sub`), so this breaks them.
- **Let no claim set `username`.** `ldap:username` would then read the DN.
- **A payload hash for SigV2.** SigV2 has none and the server does not check
  the payload, so a V2 request without the header has no value, as before. A
  policy that requires signed payloads also needs `s3:signatureversion` =
  `AWS4-HMAC-SHA256`. boto3 presigns with SigV2 unless told `s3v4`: phase 0
  first measured F4 with it.

## Limits

- **Two values for the KMS key ID.** `ForAllValues:StringEquals` with one name
  of the key does not hold; plain `StringEquals`, `StringNotEquals` and
  `ForAnyValue` do.
- **An OpenID token's `username` claim no longer replaces `aws:username`.** A
  policy that relied on that reads the parent user now; `jwt:preferred_username`
  and the other `jwt:*` keys are as before.
- **The retain-until-date value itself is unchanged.** Date conditions parse
  it, and phase 0 L4 found every spelling compared correctly.
- **Q2 (`aws:groups` of internal users) and Q3 (`sts:DurationSeconds` when
  omitted)** are outside this function: aursu.20.

## Tests

- `cmd/condition-values-handler_test.go`, built on `master` too:
  - `TestConditionValuesAreHandlerValues`: lock mode and legal hold case,
    retention days, SSE-S3 case, KMS key ID and ARN, presigned and signed
    payload hash, version ID with spaces, upper case and URN form.
  - `TestConditionValuesVersionHeader`: a version a handler passes is canonical.
  - `TestConditionValuesClaims`: claims named after request and server values
    do not apply; `email` and `preferred_username` do; for LDAP credentials
    `username` is the short name and `user` the DN.
  - On `master` exactly the target rows fail. The controls pass on both:
    `aws:kms`, a signed header hash, `null`, the other claims, the LDAP rows.
- Live: `tools/aursu19-phase0/s18/` in the home knowledge base, on `master`
  and on this branch. L1 to L3 on PUT, CopyObject and multipart, V1 with
  DeleteObjects, E1, E2, F4 (V4 and V2), C1 change from 200 to 403; the
  controls stay 200; the two-pool lock cases (P1) are unchanged.
