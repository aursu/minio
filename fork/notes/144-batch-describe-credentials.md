# 144 — batch job descriptions redact every credential and token

Date: 2026-12-12.

## What

`RedactSensitive` of the batch job types (`cmd/batch-handlers.go`,
`cmd/batch-expire.go`), run by `DescribeBatchJob` before it returns the
stored job:

- **replicate:** the secret key and session token of the source as well as
  of the target, and the notification token;
- **key rotation:** the notification token (it redacted nothing before);
- **expire:** unchanged (the notification token), now through the same
  helper.

Access keys and endpoints stay. They name the account and the place and
are not secrets.

## Why

Lead A363 of the AIStor release notes, rechecked on aursu.14. A replicate
job that pulls from another deployment stores that deployment's
credentials in `source.credentials`. Upstream redacted only
`target.credentials` and the expire job's token. A user allowed only
`admin:ListBatchJobs` and `admin:DescribeBatchJob` read, in clear:

- the remote source's secret key;
- the notification token of replicate and key-rotation jobs.

These are credentials of another system and a webhook secret, neither of
which the describe right is meant to give.

## Alternatives rejected

- **Refuse to describe jobs started by someone else.** Describing other
  users' jobs is the point of the action for operators. The secrets are
  what is wrong, not the description.
- **Stop storing the credentials with the job.** The job needs them to
  resume after a restart.

## Tests

- `TestBatchJobRedactSensitive`. A replicate, a key-rotation and an expire
  job with source and target secrets, session tokens and notification
  tokens are redacted and marshalled to YAML as `DescribeBatchJob` does.
  No secret may remain; access keys and the notification endpoint must.
  It passes here. With master's code it fails on the source secret key,
  the source session token, and the replicate and key-rotation tokens.
- Live: `fork/test/exploits/batch-describe/` (README has the table).
