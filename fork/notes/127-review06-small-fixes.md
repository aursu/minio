# 127 — Small fixes from review 06

Date: 2026-12-09. Items of an external review of #169–#180 that an
independent check confirmed and that need a change; the larger ones are
notes 125 (#170) and 126 (#178).

## What

1. **`Config.ResolvedTargets`** (`internal/config/config.go`, note 121):
   - refuses a subsystem outside `resolvableSubsystems` with an error; for
     any other subsystem `ResolveConfigParam` gives nothing, and the result
     had every value empty with no error;
   - keeps a stored key that is not one of the subsystem's parameters — a
     comment, or a key the subsystem does not know — as stored. Before, only
     the default parameters were rebuilt, so `IAMSys.Init` dropped a stored
     `unknown_key=readonly` (any key the subsystem does not know, a misspelt `role_policy` for example) before `openid.LookupConfig`
     checked the keys: OpenID started (with the claim-based policy) where it
     used to fail with "found invalid keys"; and a stored `comment` was lost
     in IAM's copy.
   Test `TestResolvedTargetsKeepsUnknownKeys` (`resolved_targets_test.go`).
2. **Fan-out documentation** (`docs/extensions/fan-out/README.md`): the
   "Size" item no longer says that "a list with no entry" is refused next to
   "a blank list is a plain upload". A non-blank list always holds an entry
   or is not JSON (refused as text that is not an entry, `[]` included); the
   `len(entries) == 0` branch of `parseFanOutList` is not reachable from the
   handler (145 749 fuzz runs).
3. **Note 117 corrected** (marked): the POST quota estimate exceeds the file
   by 1209 to 12 109 bytes measured, not "a few hundred bytes"; it is always
   an over-estimate.
4. **Release workflows** (`release-image.yml`, both checks of
   `release-binaries.yml`): the version check also requires a single line
   (`$version != *$'\n'*`); the pattern's `*` matched a newline.

## Why

Review 06 items 1.3 (1) and (2), 2.1, 3.4 and 2.5, each confirmed by the
independent check (`review-06` in the maintainers' records): 1.3 (1) only as
a mechanism — `mc admin config set` cannot store an unknown key, so such a
configuration comes from a hand-edited or foreign config; (2) is latent
(the only caller passes `identity_openid`).

## Alternatives rejected

- **Validate the keys inside `ResolvedTargets`:** the callers already run
  `CheckValidKeys` through `LookupConfig` / `LookupRoles`; keeping the keys
  lets them do it in one place.
- **Count the bytes read to make the POST quota exact** (the review's 4.2):
  `multipart.Reader` reads ahead through a 4 KiB buffer, so a counting reader
  under-estimates the file by up to 2827 bytes (measured) and would let a
  POST slip past the quota.

## Tests

On a Linux build host with `golang:1.27.4`:

- `TestResolvedTargetsKeepsUnknownKeys` and `TestResolvedTargets` with
  `-race`; `go test -race ./internal/config/...`; every `cmd` test matching
  `OpenID|IAMInit|LookupRoles|ConfigClone` with `-race`: ok.
- Mutations: without keeping the stored keys, the test fails three ways
  (`unknown_key` and `comment` missing, `CheckValidKeys` accepts the result);
  without the subsystem check, `ResolvedTargets(api)` returns no error.
- `go vet`, golangci-lint v2.15.0 on `./internal/config/...` and `./cmd/...`:
  0 issues; actionlint 1.7.7 on both workflows: clean.
