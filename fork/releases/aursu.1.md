first release: OIDC token and unsigned-trailer upload fixes

The first release of the aursu/minio fork: the last community server release, RELEASE.2025-10-15T17-29-55Z, with the full web console, plus:

- **CVE-2026-33322 (OIDC):** an ID token signed with HMAC using the OIDC client secret was accepted, so anyone knowing that secret could sign a token with any claims and exchange it for credentials. Symmetric and mismatched JWT algorithms are now refused (#43).
- **CVE-2026-40344, CVE-2026-41145:** uploads with unsigned trailers, including the query-string and Snowball paths, were written without checking the request signature. They are now authenticated (#44).
- **Snowball (extract) uploads:** a data race in the per-entry permission check is fixed (#45).
- **github.com/gobwas/ws 1.5.0** for GO-2026-6940 (#46).
