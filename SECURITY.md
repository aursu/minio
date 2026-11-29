# Security Policy

## Supported Versions

Security and dependency updates for this fork are provided on the `master` branch and in the [latest release](https://github.com/aursu/minio/releases) (`RELEASE.*.aursu.*` tags).
When a security update is published, upgrade to the latest release or rebuild from `master`.

## Reporting a Vulnerability

Please report security issues affecting [aursu/minio](https://github.com/aursu/minio) (or its companion fork components [`aursu/console`](https://github.com/aursu/console) and [`aursu/mc`](https://github.com/aursu/mc)) privately rather than opening a public GitHub issue:

- By email: **alexander.ursu@gmail.com**
- Or via [GitHub Security Advisories](https://github.com/aursu/minio/security)

Please include a detailed explanation of the issue:

- Affected component or dependency (`minio`, `console`, `mc`, or Go module)
- Vulnerability class (DoS, authentication bypass, information disclosure, etc.)
- Assumptions, preconditions, and reproduction steps or proof-of-concept

## Handling Process

Vulnerability reports are handled on a best-effort maintainer basis:

1. Acknowledge the report and verify reproduction steps and impact.
2. Audit related code paths to check for similar issues.
3. Prepare a fix (with a regression test when applicable) targeting `aursu/minio:master`.
4. Publish an updated release and security summary under `fork/notes/` and [GitHub Releases](https://github.com/aursu/minio/releases).

Please indicate in your report whether you would like to be credited in the release notes; by default reporter details are kept private.
For additional policy details, see [VULNERABILITY_REPORT.md](VULNERABILITY_REPORT.md).
