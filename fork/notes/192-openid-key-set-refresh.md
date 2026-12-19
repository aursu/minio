# 192 — The OpenID key set follows the provider's JWKS

Date: 2026-12-19.

## Why

The server kept each OpenID provider's signing keys from its JWKS and only ever
added to them (`publicKeys.parseAndAdd` in
`internal/config/identity/openid/jwt.go`). The JWKS was fetched at start and
again whenever a token failed to parse. Measured on the published aursu.18 image
(`master` has the same code), with two providers, one by role and one by claim,
on a stub provider whose JWKS the test changes:
- **A key the provider removed kept working until the server restarted.** This
  held with no token missing, after 330 s, and after a token with an unknown
  `kid` made the server fetch again. The holder of a retired or compromised
  signing key could keep signing ID tokens for any identity and any policy claim.
- **A JWKS with a key that does not decode was half added:** the keys before
  it were added and the keys after it were not.
- **An empty JWKS removed nothing.**
- **Every token that failed made the server fetch the JWKS**, with no limit.
  This included expired tokens and malformed ones. 100 tokens with an unknown
  `kid` caused 100 fetches; 50 sent at once caused 50.

The first two points are pgsty/silo `f983ffc87`, the last is `cbd453a4c`.

## What

Decisions D17 (b) and D18 (i), Alexander 2026-12-19.

1. **A fetch replaces the provider's key set** (`parseAndReplace`).
   - The set is built from the whole JWKS and then replaces the old one; other
     providers keep theirs. An empty `keys` array clears the set.
   - If any key fails to decode, the whole document is refused and the last
     good set stays. The same applies to a null key, a document without a
     `keys` array, and a response that is not 200. A null key used to panic.
2. **A key set older than 5 minutes is fetched again before a token is checked**
   (`jwksMaxAge`). A key the provider removed stops working within 5 minutes
   even if no token misses: for example, when a compromised key is withdrawn and
   the provider goes on signing with a key the server already has.
   - If that fetch fails, the last good set is used.
   - Only one login makes the fetch. Logins that arrive meanwhile go on with the
     set they have, so a provider that hangs does not hold every login.
3. **Fetches caused by tokens are limited** (`refreshPublicKey`).
   - One fetch per provider at a time, and at most one per 5 seconds
     (`jwksRetryInterval`). A login that waited for a fetch uses the keys that
     fetch left.
   - Only a failed key lookup or signature check causes a fetch
     (`ErrTokenUnverifiable`, `ErrTokenSignatureInvalid`). Malformed tokens,
     expired tokens and failed claims do not.
4. The fetch state is kept with the keys in `publicKeys`, so config clones share
   it as they share the keys.

Why these values:
- **5 minutes** is the default cache lifetime of the Nimbus JOSE `DefaultJWKSetCache`.
  It costs at most one JWKS request per provider and server every 5 minutes, and
  only while logins come in.
- **5 seconds** is pgsty's interval; Keycloak's adapter uses 10 seconds
  (`min-time-between-jwks-requests`). At this interval a flood of bad tokens
  costs the provider at most 12 requests a minute per server.

## Alternatives rejected

- **Replace on a miss only (D17 (a), pgsty).** A withdrawn key keeps working while
  its `kid` is still in the set and no token misses. That is exactly the case of a
  compromised key withdrawn without a new key.
- **Skip keys that do not decode (D18 (ii), RFC 7517 §5).** This would make the
  server accept a JWKS it accepts nowhere today. It can come later if a provider
  needs it.
- **A background goroutine that refreshes each provider.** It would need its own
  lifecycle across config reloads and clones. The lazy check costs one time
  comparison per login.
- **Make every login wait for the fetch of an aged set.** A provider that hangs
  would then hold every login, each for up to the transport's one-minute timeout.

## Limits

- **Removing a key does not revoke credentials already issued with it.** STS
  credentials issued before live until they expire.
- **Each server keeps its own key set and its own 5-minute clock.**
- **Logins during a fetch of an aged set use the old set.** The window lasts as
  long as the fetch: at most the transport's timeout if the provider hangs.
- **After a burst of bad tokens, a login with a newly published `kid` can be
  refused for up to 5 seconds.** It succeeds on retry.
- **A token signed with an algorithm the server does not accept still causes a
  fetch.** The library reports it as an invalid signature. It falls under the
  same limit.
- **A JWKS that is refused at start fails the OpenID configuration**, as a
  malformed key did before. The background retry of note 115 applies. Before,
  a document without a `keys` array started the provider with no keys; now it
  is refused like a malformed key.

## Tests

- `internal/config/identity/openid/jwks_refresh_test.go`: a stub provider whose
  JWKS the test changes.
  - A removed key is refused after a fetch, also through a config clone.
  - A malformed key, a document without `keys`, or status 500 keeps the last
    good set.
  - An empty set clears.
  - The other provider keeps its keys.
  - Fetch counts: 100 unknown `kid`s in a row and 50 at once give at most one
    fetch; expired and malformed tokens give none; a new key is found after
    the interval.
  - On `master` the removal, malformed-key, empty-set and fetch-count rows fail.
    The 500, no-`keys` and other-provider rows pass on both.
- `internal/config/identity/openid/jwks_maxage_test.go`: an aged set is fetched
  again and drops the removed key; a failed fetch keeps the set; a login does not
  wait for another login's fetch. It uses the new fetch state, so it does not
  build on `master`. Live K7 covers `master`.
- Live: `tools/aursu19-phase0/s17/` in the home knowledge base, cases K0 to K7,
  on aursu.18 and on this branch.
