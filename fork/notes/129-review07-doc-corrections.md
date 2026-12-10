# 129 — Documentation corrections from review 07

Date: 2026-12-10. The documentation items of an external review of
#181–#184 and what an independent check of it added. The code items are in
note 128. No code change.

## What

- **Note 118**: the strike-through of the removed `s3:PutObjectRetention`
  check now covers the whole paragraph; the correction follows it. Three
  more statements of that check are marked: "What", option B listed as
  rejected, and the test description.
- **Report 17**: marked where it says the server binary changes only in
  the version output, and where it lists `-vv`, `-vvv`, `--copyright` as
  checked. The command-line regressions of aursu.12 (notes 126, 128) and the
  retention check of #170 (note 125) are named.
- **Note 125**: lock form fields are refused unless the policy names them,
  and ignored when it does; "dropped" said only the second.
- **Note 126**: its statement that `-v server /data` stays as before is
  superseded by note 128.
- **Fan-out README**: the overview no longer says "other retention
  settings" next to the limit that entries' retention is not applied; the
  "Size" item says what `null` and `{}` do (one entry with an empty key:
  200 with that entry's error, or `AccessDenied`), not that every
  non-entry text is refused.

## Why

Review 07 items 2.1, 2.2, 2.3 and the check's additions (three more places
in note 118, report 17's second place, lock fields refused when not named,
the HTTP answer to `null` and `{}`). Each was checked by reading the files
and, for the behaviour, by running the handler.

## Alternatives rejected

- **Refuse `null` and `{}` in `parseFanOutList`** so that the README stays
  true: the handler's per-entry error is the fan-out's way to report a bad
  entry, and the list is the client's; the documentation now follows the
  code.
