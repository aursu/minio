# 260 — A JWKS key of an unsupported type is left out, not a reason to refuse the set

Date: 2026-12-25. aursu.21, found by the pre-tag watch of the other forks
(lesson 3): pgsty/silo issue #441, fix #442 (`554d9f8a8`). Follows note 192.

## What

- `DecodePublicKey` (`internal/config/identity/openid/jwks.go`) returns
  `errUnsupportedJWK`, wrapped with the key type or curve, for a key it
  cannot verify with: a `kty` other than `RSA` and `EC` that is not an
  Ed25519 key with `"alg": "EdDSA"`, and an EC curve other than P-224,
  P-256, P-384 and P-521. It was a plain error ("Unknown JWK key type …",
  "Unknown curve type: …").
- `publicKeys.parseAndReplace` (`jwt.go`) leaves such keys out of the
  provider's key set. If the set has no other key, it fails with "JWKS has
  no supported key" and the last good set stays, as note 192 does for any
  failed fetch. A key of a supported type that does not decode still fails
  the whole set, as before; an empty `keys` array still clears it.

## Why

A provider publishes one JWKS for all its clients, and may publish keys
of types this server does not support: an ML-DSA-65 key (`"kty": "AKP"`,
RFC 9964; Pocket ID publishes one once any of its clients uses ML-DSA), an
EC key on secp256k1, an X25519 encryption key. The first such key failed
the whole set, and at start `loadOpenID` (`cmd/iam.go`) retries for ever.
RFC 7517 §5 says a JWK Set reader should ignore keys whose `kty` it does
not understand. Upstream's `parseAndAdd` also returned at the first error.

Measured on aursu.20 (home repo
`workspace/minio-fork/tools/minio-r21-release-check/lesson3/jwks-unsupported-key.sh`,
log `jwks-unsupported-key-aursu20.log`; article
`iam-identity/jwks-unsupported-key.md`): a stub provider with an RSA key
and an ML-DSA-65 key: about 110 "Unable to initialize OpenID: Unknown JWK
key type AKP" in 45 s, and `AssumeRoleWithWebIdentity` answered 503
`STSIAMNotInitialized` "OpenID is being initialized". OpenID sign-in was
off; root and IAM users worked.

Read from the code, not measured: a provider that adds such a key after
the server started made every later fetch fail, so a key it rotated in
afterwards was never loaded.

## Alternatives rejected

- **Skip every key that fails to decode:** a malformed RSA or EC key is
  the provider's error, and note 192 keeps the last good set for it; a
  set that half decodes is not the set the provider means.
- **Accept a set of unsupported keys only as an empty set:** that clears
  the provider's keys, and every login fails, because of keys the server
  never used. An error keeps the last good set; an explicit empty `keys`
  array still clears it.
- **Support ML-DSA:** the JWT library has no ML-DSA verifier; a provider
  that signs MinIO's tokens with it is a feature, not this defect.

## Limits

- An Ed25519 key without `"alg": "EdDSA"` is still not used (unchanged);
  it is now left out instead of failing the set.
- A token whose `kid` names a left-out key fails as an unknown `kid`
  does.

## Tests

- `internal/config/identity/openid/jwks_unsupported_key_test.go` (the
  rotating test provider of note 192, which now also publishes the keys of
  `unsupportedJWKs`: AKP, EC secp256k1, OKP X25519):
  - `TestJWKSUnsupportedKeysIgnored`: the first fetch of a set with an RSA
    key and the three others succeeds, a token of the RSA key is accepted,
    the others are not kept; after the provider rotates to another RSA key
    beside an AKP key, the new key is accepted and the old one refused;
  - `TestJWKSOnlyUnsupportedKeysKeepsLastGoodSet`: a set of AKP and X25519
    keys only keeps the last good set;
  - `TestJWKSMalformedSupportedKeyStillRefused`: a malformed RSA key
    beside an AKP key still refuses the set.
- On `master` (`7c26d6356`) `TestJWKSUnsupportedKeysIgnored` fails:
  "Unknown JWK key type AKP".
- Mutations, each caught: every decode error skipped (the malformed-key
  test); no error when only unsupported keys remain (the last good set
  lost: "No public key found for kid k2"); an unknown EC curve an error
  again ("Unknown curve type: secp256k1").
- `-race` on the package; golangci-lint 2.15.0: 0 issues.
- Live, the branch binary over the aursu.20 image, the same stand (log
  `jwks-unsupported-key-branch.log`): with the AKP key, 0 OpenID errors,
  and the unsigned token got 400 "crypto/rsa: public modulus is even" (the
  stub's random modulus): OpenID is set up. Root and IAM users work.
