# 207 — The certificate STS maps the certificate TLS proved

Date: 2026-12-22. aursu.20 S15a (T0, pgsty `1a890313d`); phase 0 proposes
P1.

## What

`AssumeRoleWithCertificate` (`cmd/sts-handlers.go`):

- **The first certificate of the client's chain must be the leaf.** The
  handshake proves the key of that certificate only. A chain that starts
  with a CA is refused with `InvalidClientCertificate` ("the client
  certificate must be the first of the TLS chain"), with or without
  `InsecureSkipVerify`.
- **The chain is counted, not filtered in place.** CA certificates still go
  to the intermediates pool (at most 10) and there must be exactly one
  leaf, as before; `r.TLS.PeerCertificates` is no longer overwritten.

## Why

The handler dropped every CA certificate from the chain and mapped the
policy of the first certificate left. A client holding any self-signed CA
key sent [its CA, the victim's leaf]: TLS proved the CA's key, the server
verified and mapped the victim's leaf. Phase 0 on the published aursu.19
(home repo `workspace/minio-fork/tools/aursu20-phase0/s15/`,
`s15a-aursu19.log`): that chain got the victim's credentials and listed its
bucket. A client certificate is public: a TLS client shows it to every
server. Only deployments with `MINIO_IDENTITY_TLS_ENABLE=on` ask for client
certificates.

`r.TLS` is the connection's state; the write-back changed the chain the
later requests of a keep-alive connection see.

The code is upstream's.

## Alternatives rejected

- **Pick the leaf whose key TLS proved by comparing public keys:** the same
  result for every honest client (Go, OpenSSL and browsers send the leaf
  first) with more code.
- **Accept a CA-first chain when verification is off:** the CN mapping
  would still name a certificate whose key nobody proved.

## Limits

- A client that sends its leaf after a CA is refused; no TLS library does
  this by default.
- The effect of the old write-back on later requests was not measured.

## Tests

- `cmd/sts-certificate-chain_test.go`, `TestAssumeRoleWithCertificateChain`:
  8 chains (leaf, leaf + intermediate, [self-signed CA, victim's leaf] with
  and without verification, intermediate before its leaf, none, CA only,
  two leaves); each must leave `r.TLS.PeerCertificates` unchanged.
- On `master` (`f990eb89a`) 5 of the 8 fail (credentials for the attacking
  chains, the chain rewritten).
- Mutations, each caught: the CA-first check off; the write-back restored.
- Live, the branch binary over the aursu.19 image (home repo
  `workspace/minio-fork/tools/aursu20-phase0/s15/s15a-branch.log`): the
  chain [attacker's CA, victim's leaf] is refused ("the client certificate
  must be the first of the TLS chain"); the victim's own leaf still gets
  credentials and lists its bucket. aursu.19: the attacking chain lists the
  victim's bucket.
