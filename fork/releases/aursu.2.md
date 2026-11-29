security fixes: replication headers, S3 Select, client address, LDAP login

aursu.1 plus:

- **CVE-2026-34204:** SSE metadata sent in replication headers is accepted only from authorized replication requests (#48).
- **CVE-2026-39414:** S3 Select reads CSV and JSON Lines records of at most 1 MiB; a longer record ends the query with `OverMaxRecordSize` instead of being read into memory whole (#49, #50).
- **Client address only from trusted proxies:** `X-Forwarded-For`, `X-Real-IP` and `Forwarded` were taken from any client, so the `aws:SourceIp` condition of a bucket policy could be forged with one header. They are now read only from proxies listed in `api trusted_proxies` (#51–#53, #58, #59, #61, #62).
- **CVE-2026-33419 (LDAP):** a failed LDAP login answers the same way whatever the reason, takes 1 s, and is limited per account and per client address (#54–#57).
- **CVE-2026-42600:** the storage REST call `ReadMultiple`, which allowed path traversal between nodes, is removed (#64).

**Changes you may notice:**

- Behind a proxy that is not on the local host, list it in `api trusted_proxies` (`MINIO_API_TRUSTED_PROXIES`); until then the client address is the proxy's. `_MINIO_API_XFF_HEADER` is removed. See `docs/config/README.md`.
- Failed LDAP logins are delayed and limited (`docs/sts/ldap.md`).
- Errors in the middle of an S3 Select stream carry their own code (`OverMaxRecordSize`, `JSONParsingError`) instead of `InternalError`.
