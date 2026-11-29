---
name: server-cves-aistor-only
description: MinIO server CVEs published after 2025-10 are fixed upstream only in closed AIStor; the fork fixes them itself — all seven fixed as of 2026-11-29; re-query OSV before every release.
metadata:
  type: gotcha
---

Seven advisories against MinIO's own server code list upstream `master`
`7aac2a2c5` as affected and name only MinIO AIStor releases as fixed
(checked 2026-11-19). **All seven are fixed in the fork** (2026-11-29;
plan 04 phase 4, releases `aursu.1` and `aursu.2`):

| CVE | Area | Fork |
|---|---|---|
| CVE-2026-33322 | OIDC JWT algorithm confusion | #43, note 19 |
| CVE-2026-40344, CVE-2026-41145 | unauthenticated write via unsigned-trailer uploads | #44, note 20 |
| CVE-2026-34204 | SSE metadata injection via replication headers | #48, note 23 |
| CVE-2026-39414 | S3 Select unbounded record → OOM | #49, #50, notes 24–25 |
| CVE-2026-33419 | LDAP STS enumeration and brute force | #54–#57, notes 29–32 |
| CVE-2026-42600 | `ReadMultiple` path traversal | #64, note 35 |

How they were fixed changed on 2026-11-24 (plan 04, phase 4): the first
four are cherry-picks of public fixes from relvo-labs/granary; from the
LDAP one on, the problem is analysed in our own code first and the forks'
fixes are a checklist to compare against, their code taken only where a
piece is better (the note says why). There is no original upstream fix to
cherry-pick for any of them.

`govulncheck` does **not** report these: it skips the main module. Check
OSV for `github.com/minio/minio` (Go ecosystem) and the GitHub advisories
directly, **before every release**:

    curl -s -X POST https://api.osv.dev/v1/query \
      -d '{"package":{"name":"github.com/minio/minio","ecosystem":"Go"}}'

As of 2026-11-29 OSV lists eight CVEs published since 2025-10: these seven
and CVE-2025-62506, which the base release already fixes. Nothing new has
been published since 2026-06-25.

Library advisories can be missing from OSV and the global GitHub database
for days or weeks, and then `govulncheck` and Dependabot do not see them
either (go-sql-driver/mysql GHSA-9qjq-77h9-895w, note 43; pkg/sftp
GHSA-2cq8-f6vp-3rjq, note 53): read the release notes and repository
advisories of the libraries a dependency group moves.

Related: [[console-module-boundary]], [[aistor-not-usable]].
