# 230 — Key rotation filters select what they name; Validate keeps the KMS context

Date: 2026-12-23. aursu.20 S31 (review 17b M1).

## What

`cmd/batch-rotate.go`, the batch key rotation job:

- **`createdAfter` and `createdBefore`** are compared as batch
  replication compares them.
  - An object created before `createdAfter` is skipped.
  - An object created after `createdBefore` is skipped.
  - Both were the wrong way round.
- **`kmskey`** selects the objects sealed under that key.
  - The key is read from the object's internal metadata
    (`kmsKeyIDFromMetadata`, `X-Minio-Internal-Server-Side-Encryption-S3-Kms-Key-Id`),
    and compared with or without the `arn:aws:kms:` prefix.
  - An object with no key ID is not under the named key and is skipped.
  - The check runs before the tags and metadata filters, which return
    "rotate" on their first match.
- **`BatchJobKeyRotateEncryption.Validate`** has a pointer receiver, so
  the KMS context it parses from `encryption.context` stays on the job.
  The rotation passes it to `rotateKey`.

## Why

Review 17b M1, verified on aursu.19 with a Go test running the job's
`Start` (home repo
`workspace/minio-fork/review-17-broad-verification.md`).

- **`kmskey` filtered nothing.** It read the AWS response header
  `X-Amz-Server-Side-Encryption-Aws-Kms-Key-Id`, which the stored metadata
  never has. On a missing key the object was let through, so a job
  limited to one key rotated every object it walked.
- **The dates were inverted.** `createdAfter` one hour ahead rotated;
  `createdBefore` one hour ahead did not.
- **The context was dropped.** A value receiver parsed it into a copy, so
  a rotation to SSE-KMS sealed the new key without the context the job
  named.
- **The aursu.16 text needs a correction.** It said that a job
  "re-encrypted every object it matched instead of only those under the
  named key", and that "both forms are now accepted". Note 168 fixed the
  parsing of `kmskey` and of durations like `7d`, but the filter itself
  still did not filter. The aursu.20 release text corrects this.
- **Found here, same class.** With a tag filter that matches, `kmskey`
  was never reached: the tags block returns on a match.

## Alternatives rejected

- **Look the key up by the AWS header and fall back to the internal
  one.** The header is a response header; no stored object has it.
- **Keep the order and make the tags and metadata blocks fall through.**
  Those blocks are upstream's "any of" semantics, which batch replication
  shares. Moving the one check that narrows by key changes nothing else.
- **Re-parse the context at rotation time.** `Validate` already parses it
  for every object of a KMS rotation; keeping its result is the smaller
  change.

## Limits

- An SSE-S3 object is sealed under the server's default KMS key, so
  `kmskey` with that key selects SSE-S3 objects too. That is what the
  stored metadata says.
- No live stand. Rotating SSE-S3 keeps SSE-S3, so `mc stat` cannot show a
  rotation; the review 17b live run could not tell even its control. The
  test runs the job's own `Start` on an erasure object layer and compares
  the sealed key.

## Tests

`cmd/batch-rotate-filters_test.go`:

| Test | On `master`'s production file |
|---|---|
| `TestBatchKeyRotateFilters`: ten jobs, each on its own SSE-S3 object; rotated when the sealed key changes | six cases wrong: an unused `kmskey` rotates; both dates the wrong way, both ways; tag match with another key rotates |
| `TestBatchKeyRotateValidateKeepsContext` | `kmsContext` empty after `Validate` |

The other cases pass on both: the object's own key, as a plain ID and
as an ARN; a tag match with the object's key; no filter.

Mutations, each caught:

- `createdAfter` inverted;
- `createdBefore` inverted;
- an object with no key ID let through;
- `kmskey` skipped when a tag filter is set;
- the ARN prefix not trimmed from the filter;
- `Validate` back to a value receiver.

One mutation survives, and it is equivalent in practice: letting an object
with no key ID through `kmskey`. The job skips every object that is
neither SSE-S3 nor SSE-KMS before the filters run. Every sealed object the
server writes has a key ID, so only an object sealed without one, which
no API call can make, would tell the two apart.

Also lint, `-race`, full `./cmd`.
