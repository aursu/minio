# 107 — A login limit batch from a peer is counted while it is decoded

Date: 2026-12-07. Follow-up of notes 92 and 104, from a cross review of
#139–#152.

## What

`loginLimitBatch` (`cmd/login-limit-share.go`) has its own `UnmarshalJSON`.
It decodes the `ldap` and `builtin` lists event by event and refuses the
batch (`errLoginLimitBatch`) at the event past `loginLimitShareMaxEvents`
(10000), before it decodes the rest. A field it does not know is skipped,
as `encoding/json` skips it; a list may be `null`. Anything else that is
not a batch is refused.

`applyLoginLimitBatch` keeps its own check; a batch decoded here never
fails it.

## Why

`JSON[loginLimitBatch].UnmarshalMsg` (`internal/grid/types.go`) passed the
whole frame to `json.Unmarshal`, and `applyLoginLimitBatch` counted the
events only afterwards. An empty event, `{}`, is 3 bytes of JSON and a
`loginlimit.Event` of 40 bytes. Measured on `master` (`35217bd1e`,
media-gw, `golang:1.27.4`), `{"builtin":[{},{},…]}`:

| JSON | events decoded | allocated | live after | this change: allocated |
|---|---|---|---|---|
| 1 MiB | 349,521 | 69.8 MB (66.6x) | 25.5 MB | 2.3 MB, refused |
| 4 MiB | 1,398,097 | 337.5 MB (80.5x) | 200.1 MB | 2.3 MB, refused |
| 16 MiB | 5,592,401 | 1,292.0 MB (77.0x) | 631.3 MB | 2.3 MB, refused |

Sending such a frame needs the internode token: a peer, or whoever holds
its credentials. That is the threat model of note 98, under which
`URLValues` was bounded in note 103. The grid itself does not bound a
message's size (note 94).

## Alternatives rejected

- **A byte limit on the frame before `json.Unmarshal`** (the review: 4 MiB):
  events carry account names of any length. 10000 events of real JSON,
  measured: 0.74 MB with 20-byte names, 3.1 MB with 256, 10.8 MB with
  1 KiB. A byte limit low enough to matter refuses real batches, and a
  limit above 10.8 MB still lets 3-byte events through at 77x.
- **A limit on the account name's length** besides the event count: the
  names are the limiter's own keys from a successful lookup; their length
  is not ours to choose here, and the bytes already bound them.

## Tests

`TestLoginLimitBatchEventCount` (`cmd/login-limit-share_test.go`):
10000 events across both lists decode; 10001 are refused; empty batches,
`null` lists and an unknown field decode; non-batches are refused; 16 MiB
of empty events is refused with at most 4 MiB allocated (2.3 MB measured).
On `master` the 10001-event batch decodes, and the 16 MiB frame decodes
5.6 million events.

On media-gw: `go vet ./cmd/`, the login limit tests with and without
`-race`, golangci-lint v2.15.0 on `./cmd/...`.
