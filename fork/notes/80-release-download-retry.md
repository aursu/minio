# 80 — Release binaries: the download check retries the asset CDN

Date: 2026-12-01.

## What

`.github/workflows/release-binaries.yml`, job "Attach", step "Check the
download": the three downloads per architecture (binary, `.sha256sum`,
`.minisig`) use `curl --retry 5 --retry-all-errors --retry-delay 2`.

## Why

On 2026-12-01 `release-assets.githubusercontent.com` answered
`618 jwt:expired` several times: the typos action's download in #116
(two attempts), a test download of `mc-linux-amd64`, and the dry run of the
site's update-information step. A plain `curl -fsSL` fails on the first
such answer, and the release run would then report a failure after the
assets were attached correctly. `curl --retry` alone does not retry an
unknown 6xx status; `--retry-all-errors` does.

The same fix is in aursu/mc's `release-binaries.yml` (#18) and in the
site's Pages workflow (aursu/aursu.github.io #4).

## Tests

actionlint 1.7.7: clean. The download runs only on a release tag.
