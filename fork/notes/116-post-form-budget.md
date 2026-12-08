# 116 — One memory budget for the fields of a POST form

Date: 2026-12-08. From a review of #155–#162 (finding F6); the defect is
upstream's.

## What

- **`PostPolicyBucketHandler`** (`cmd/bucket-handlers.go`) keeps one budget
  of 20 MiB for the names, a per-field overhead and the values of all plain
  fields of a form, declared before the loop over the parts, instead of a
  fresh 20 MiB for each field. A plain value is read at most
  `min(budget, maxFormFieldSize) + 1` bytes. A form over the budget is
  refused with `MalformedPOSTRequest` ("multipart: message too large")
  before the signature is checked, as a field over `maxFormFieldSize`
  already was.
- The fan-out list keeps its own limit, computed as before
  (`maxFormMemory` less its name and overhead, note 106).
- `fork/test/exploits/post-form-budget/`: the live exploit, with results.

## Why

The server reads a PostPolicy form's fields before it checks the policy
signature: the signature and the credential are fields of the form. The
loop is a copy of Go's `mime/multipart` `readForm`, where `maxMemoryBytes`
is declared once before the loop and reduced by every part: a budget for
the whole form. Upstream's copy (`ef2fc0f99`, #17206, 2023) declares it
inside the loop, so each field had its own 20 MiB. What bounded a form
was 1000 parts and 1 MiB per value (`maxFormFieldSize`, checked after up
to 20 MiB + 1 were read): about 1 GB held per unauthenticated request until
it ended. Upstream's last commit (`7aac2a2c5`, 2026-02-11) has the same
code.

Measured with the exploit on media-gw (one server, one tmpfs drive, CPUs
8–11), 990 fields of 1 MiB per request, peak memory added (cgroup
`memory.peak`):

| Requests | aursu.10 | this change |
|---|---|---|
| 1 | +1043.8 MB, +1042.3 MB | +25.1 MB, +27.6 MB |
| 4 in parallel, limit 2 GB | **OOM-killed** | +124.8 MB, running |

No amplification: the server holds what was sent. But a few parallel
requests stopped a server with a 2 GB limit, without credentials.

## How

```go
const maxFormMemory = 2 * int64(10<<20)
maxMemoryBytes := maxFormMemory
for {
	...
	maxMemoryBytes -= int64(len(name))
	maxMemoryBytes -= mapEntryOverhead
	...
	// the fan-out list
	listLimit := maxFormMemory - int64(len(name)) - mapEntryOverhead
	n, err := io.CopyN(buf, part, listLimit+1)
	...
	// a plain field
	n, err := io.CopyN(buf, part, min(maxMemoryBytes, maxFormFieldSize)+1)
	maxMemoryBytes -= n
	...
}
```

The check `maxMemoryBytes < 0` after the name and overhead stays; with a
shared budget it can now be taken, once the values have used the budget.

A legitimate form takes a few kilobytes of fields (policy, signature,
credential, key, metadata).

## Alternatives

- **Count the fan-out list in the same budget.** One limit instead of two,
  but a list near its documented size (about 20 MiB, note 106) would be
  refused once the other fields take their few kilobytes:
  `fanout-entry-count`'s 20 967 424-byte list leaves 4 096 bytes for them.
  The list keeps its own limit; total before the signature check is about
  20 MiB of fields plus about 20 MiB of list.
- **Lower `maxParts`.** 1000 parts of 20 KiB would still pass a per-field
  budget; the number of parts is not what is wrong.
- **Read the fields into a file, as `readForm` does with large file
  parts.** More code for fields that a legitimate form keeps small.
- **Only read a value up to `maxFormFieldSize` + 1** (the second part of
  this change) **without the shared budget.** Lowers the transient cost of
  one oversized field, but leaves the 1000 × 1 MiB.

## Tests

- `TestPostPolicyFormBudget` (`cmd/post-policy-form-budget_test.go`): 25
  fields of 1 MiB with a valid and with a wrong signature get 400
  `MalformedPOSTRequest`; 10 fields of 1 MiB with a wrong secret reach
  `SignatureDoesNotMatch`; no object is written. On `master`'s code the
  25-field form is read in full and refused only with 403 by the
  policy/signature check.
- The PostPolicy and fan-out tests pass (`TestPostPolicy*`,
  `TestParseFanOutList`, `TestFanOutMetadata`,
  `TestAPIPostPolicySSEReplicationHeaders`).
- On media-gw: those tests with `-race`, `go vet ./cmd/`, golangci-lint
  v2.15.0 on `./cmd/...` (0 issues); the exploit on the published aursu.10
  image and on an image of this branch; `fanout-entry-count/e2e.sh` with a
  20 967 424-byte list on this branch: +88.7 MB, reaches the signature
  check, as with note 106.
