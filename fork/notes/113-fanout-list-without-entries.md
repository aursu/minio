# 113 — A fan-out list with no entry is refused, not stored as a plain upload

Date: 2026-12-08. Follow-up of note 106 (#155), from a review of #155–#162.

## What

- **`parseFanOutList`** (`cmd/post-policy-fan-out.go`) decodes the list to
  its end (`Decoder.Decode` until `io.EOF`) instead of while
  `Decoder.More` reports another value, and refuses a list that holds no
  entry with `MalformedPOSTRequest` ("no fan-out entries").
- `fork/test/exploits/fanout-empty-list/`: the live exploit, with results.

## Why

Note 106 moved the decoding of `x-minio-fanout-list` after authentication.
To do so, `PostPolicyBucketHandler` now chooses between a fan-out request
and a plain upload by whether the list is blank
(`strings.TrimSpace(fanOutList) != ""`), not, as before, by the number of
decoded entries:

- a non-blank list: the signer needs `s3:PutObjectFanOut` on the form's
  key, then on every entry's key;
- otherwise: `s3:PutObject` on the form's key.

`Decoder.More` reports no further value when the next character is `}` or
`]`, without an error. So a list `}` or `]` decoded to no entry, every check
passed, and further down the handler, which again decides by the number
of entries, stored the request as a plain upload of the form's key. A user
allowed `s3:PutObjectFanOut` but not `s3:PutObject` on a key could put an
object there, with the data limit of a plain POST instead of the 16 MiB of
a fan-out request. The signed POST policy still applies.

Measured with the exploit on media-gw: on `master` (`8213e161e`), such a
user's request with the list `}` and 64 MiB of data got 204, and the form's
key was stored with its 64 MiB. The published `aursu.9` refuses it with 403:
it chose by the number of decoded entries, so an empty result went to the
`s3:PutObject` check. The defect was never released.

The same `More` loop, already in upstream, ended a list at a `}` or `]`
between entries and dropped the entries after it without an error
(`{"key":"a"}` `}` `{"key":"b"}` wrote `a` only). Decoding to the end
refuses that list too.

## How

```go
for {
	var e minio.PutObjectFanOutEntry
	err := dec.Decode(&e)
	if errors.Is(err, io.EOF) {
		break
	}
	if err != nil { /* MalformedPOSTRequest, as before */ }
	if len(entries) == maxFanOutEntries { /* more than 10000, as before */ }
	...
}
if len(entries) == 0 { /* MalformedPOSTRequest, no fan-out entries */ }
```

`Decode` skips white space between values and returns `io.EOF` only at the
end of the input; a `}` or `]` where a value should start is a syntax error.
The handler calls `parseFanOutList` only for a list that is not blank, and
JSON white space is a subset of what `strings.TrimSpace` removes, so such a
list always yields an entry or an error. The check for no entry states the
rule in the function itself, which is what the handler depends on.

The 10001st entry is now decoded before the request is refused, one entry
more than before; the answer is the same.

## Alternatives

- **Decide by the number of entries again**, as `aursu.9` did. That needs
  the entries before the permission check, which is the pre-authentication
  decoding note 106 removed.
- **Check `s3:PutObject` when the list has no entry.** A user with both
  permissions would then get a plain upload for a broken list, silently.
  A list that was sent and holds nothing is a malformed request.
- **Keep `More` and check the rest of the input** (`Decoder.Token`,
  `InputOffset`). More code for what the standard loop already does.
- **Decode each entry into `json.RawMessage` and require an object**, the
  review's proposal. It would also refuse an entry `null`, at the cost of a
  second decoding per entry. An entry `null` is an entry with no key, as in
  upstream: its key is checked for the signer's permission like any other
  key. Not part of this defect; not changed.

## Tests

- `TestParseFanOutList`: `}`, `]`, `}` and `]` between two entries, and an
  empty list are refused with `MalformedPOSTRequest`.
- `TestPostPolicyFanOut`: a user allowed `s3:PutObjectFanOut` only on
  `fanoutonly/`; the list `}` gets 400 `MalformedPOSTRequest` and the
  form's key is not written; a blank list is a plain upload and gets 403
  `AccessDenied`; a list with one entry gets 200.

On `master`'s code the new cases fail: the list `}` gets 204 and the form's
key is written; the `}`/`]` lists decode to no entry or one entry without
an error.

On media-gw: `go vet ./cmd/`, the fan-out and PostPolicy tests with
`-race`, golangci-lint v2.15.0 on `./cmd/...`, and the exploit on the
published `aursu.9` image, on an image of `master` and on an image of this
branch.
