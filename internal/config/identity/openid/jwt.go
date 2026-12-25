// Copyright (c) 2015-2022 MinIO, Inc.
//
// This file is part of MinIO Object Storage stack
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>.

package openid

import (
	"context"
	"crypto/ecdsa"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	jwtgo "github.com/golang-jwt/jwt/v4"
	"github.com/minio/minio/internal/arn"
	"github.com/minio/minio/internal/auth"
	xnet "github.com/minio/pkg/v3/net"
	"github.com/minio/pkg/v3/policy"
)

type publicKeys struct {
	*sync.RWMutex

	// The keys of each provider, by role ARN, then kid: a token is checked
	// only with the keys of the provider whose role it asks for (fork note
	// 135).
	pkMap map[arn.ARN]map[string]any

	// When each provider's JWKS was fetched (fork note 192). Config clones
	// share it with the keys, so LookupConfig makes it before any clone.
	fetches map[arn.ARN]*jwksFetch
}

// jwksFetch is the fetch state of one provider's JWKS.
type jwksFetch struct {
	// One fetch at a time.
	mu sync.Mutex

	// Guarded by the publicKeys lock: the last attempt, and the last fetch
	// that replaced the keys.
	tried, fetched time.Time
}

const (
	// jwksMaxAge is how long a provider's key set is used before it is
	// fetched again: a key the provider removed stops working after it,
	// whether or not a token misses (fork note 192).
	jwksMaxAge = 5 * time.Minute

	// jwksRetryInterval spaces the fetches tokens cause, so failed tokens
	// cannot make the server flood the provider (fork note 192).
	jwksRetryInterval = 5 * time.Second
)

// jwksFetchTimeout bounds a whole JWKS fetch, the body included: a provider
// that sends the headers and stops the body would otherwise hold the fetch
// lock, and every login waiting for it, until the connection breaks (fork
// note 220). A variable for the tests.
var jwksFetchTimeout = 30 * time.Second

// parseAndReplace decodes a JWKS and makes it the provider's key set. The
// set is replaced only if every key of a supported type decodes: otherwise
// the last good set stays. Keys of a type or curve the server does not
// support are left out, unless the set has no other key (fork note 260).
// An empty "keys" array clears the set; a document without one is an
// error.
func (pk *publicKeys) parseAndReplace(roleArn arn.ARN, b io.Reader) error {
	var jwk JWKS
	err := json.NewDecoder(b).Decode(&jwk)
	if err != nil {
		return err
	}
	if jwk.Keys == nil {
		return errors.New("JWKS has no keys array")
	}

	keys := make(map[string]any, len(jwk.Keys))
	var unsupported []error
	for _, key := range jwk.Keys {
		if key == nil {
			return errors.New("JWKS has a null key")
		}
		pkey, err := key.DecodePublicKey()
		if errors.Is(err, errUnsupportedJWK) {
			unsupported = append(unsupported, err)
			continue
		}
		if err != nil {
			return err
		}
		keys[key.Kid] = pkey
	}
	if len(keys) == 0 && len(unsupported) > 0 {
		return fmt.Errorf("JWKS has no supported key: %w", errors.Join(unsupported...))
	}

	pk.Lock()
	defer pk.Unlock()
	pk.pkMap[roleArn] = keys
	pk.fetchLocked(roleArn).fetched = time.Now()
	return nil
}

func (pk *publicKeys) add(roleArn arn.ARN, keyID string, key any) {
	pk.Lock()
	defer pk.Unlock()

	keys := pk.pkMap[roleArn]
	if keys == nil {
		keys = map[string]any{}
		pk.pkMap[roleArn] = keys
	}
	keys[keyID] = key
}

func (pk *publicKeys) get(roleArn arn.ARN, kid string) any {
	pk.RLock()
	defer pk.RUnlock()
	return pk.pkMap[roleArn][kid]
}

// fetchLocked returns the provider's fetch state; the caller holds the
// write lock.
func (pk *publicKeys) fetchLocked(roleArn arn.ARN) *jwksFetch {
	if pk.fetches == nil {
		pk.fetches = map[arn.ARN]*jwksFetch{}
	}
	f := pk.fetches[roleArn]
	if f == nil {
		f = &jwksFetch{}
		pk.fetches[roleArn] = f
	}
	return f
}

func (pk *publicKeys) fetch(roleArn arn.ARN) *jwksFetch {
	pk.Lock()
	defer pk.Unlock()
	return pk.fetchLocked(roleArn)
}

// stale reports whether the provider's key set is older than jwksMaxAge.
func (pk *publicKeys) stale(f *jwksFetch) bool {
	pk.RLock()
	defer pk.RUnlock()
	return time.Since(f.fetched) > jwksMaxAge
}

// refreshPublicKey fetches the provider's JWKS for a token, at most once
// per jwksRetryInterval. With wait, a caller waits for a fetch in progress
// and then uses the keys it left; without, it goes on with the current set
// at once, so a provider that hangs does not hold every login.
func (r *Config) refreshPublicKey(roleArn arn.ARN, wait bool) error {
	f := r.pubKeys.fetch(roleArn)
	if wait {
		f.mu.Lock()
	} else if !f.mu.TryLock() {
		return nil
	}
	defer f.mu.Unlock()

	r.pubKeys.RLock()
	recent := time.Since(f.tried) < jwksRetryInterval
	r.pubKeys.RUnlock()
	if recent {
		return nil
	}

	err := r.PopulatePublicKey(roleArn)
	r.pubKeys.Lock()
	f.tried = time.Now()
	r.pubKeys.Unlock()
	return err
}

// PopulatePublicKey fetches the provider's JWKS and replaces its key set.
func (r *Config) PopulatePublicKey(arn arn.ARN) error {
	pCfg := r.arnProviderCfgsMap[arn]
	if pCfg.JWKS.URL == nil || pCfg.JWKS.URL.String() == "" {
		return nil
	}

	// Only asymmetric keys published by the provider's JWKS are used to
	// verify tokens. The client secret must never be registered as an HMAC
	// verification key: it is shared with relying parties, so anybody who
	// knows it could otherwise forge tokens for any identity
	// (CVE-2026-33322 / GHSA-5cx5-wh4m-82fh).

	client := &http.Client{
		Transport: r.transport,
		Timeout:   jwksFetchTimeout,
	}

	resp, err := client.Get(pCfg.JWKS.URL.String())
	if err != nil {
		return err
	}
	defer r.closeRespFn(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}

	return r.pubKeys.parseAndReplace(arn, resp.Body)
}

// ErrTokenExpired - error token expired
var (
	ErrTokenExpired = errors.New("token expired")
)

func updateClaimsExpiry(dsecs string, claims map[string]any) error {
	// A token must say when it expires (fork note 135): without "exp" the
	// requested duration alone, up to a year, would decide.
	exp, ok := claims["exp"]
	if !ok || exp == nil || exp == "" {
		return errors.New("STS JWT Token has no `exp` claim")
	}
	expAt, err := auth.ExpToInt64(exp)
	if err != nil {
		return err
	}
	// The JWT library reads 0 as "no expiry".
	if expAt <= 0 {
		return errors.New("STS JWT Token has no valid `exp` claim")
	}

	// No custom duration requested, the claims can be used as is.
	if dsecs == "" {
		return nil
	}

	defaultExpiryDuration, err := GetDefaultExpiration(dsecs)
	if err != nil {
		return err
	}

	claims["exp"] = time.Now().UTC().Add(defaultExpiryDuration).Unix() // update with new expiry.
	return nil
}

const (
	audClaim = "aud"
	azpClaim = "azp"
)

// validSigningMethods lists the only JWT algorithms accepted for OpenID
// tokens. All are asymmetric; symmetric (HS*) and "none" are never accepted.
var validSigningMethods = []string{
	"RS256", "RS384", "RS512",
	"ES256", "ES384", "ES512",
	"RS3256", "RS3384", "RS3512",
	"ES3256", "ES3384", "ES3512",
}

// verificationKeyFor returns key if it is a valid verification key for the
// token's signing method, i.e. an RSA public key for RS* and an ECDSA public
// key for ES*. Any other combination is rejected so that an attacker cannot
// pick an algorithm that reinterprets a published key.
func verificationKeyFor(method jwtgo.SigningMethod, key any) (any, error) {
	switch method.(type) {
	case *jwtgo.SigningMethodRSA:
		if k, ok := key.(*rsa.PublicKey); ok {
			return k, nil
		}
	case *jwtgo.SigningMethodECDSA:
		if k, ok := key.(*ecdsa.PublicKey); ok {
			return k, nil
		}
	default:
		return nil, fmt.Errorf("unsupported JWT signing algorithm %q", method.Alg())
	}
	return nil, fmt.Errorf("JWT signing algorithm %q does not match the key type %T", method.Alg(), key)
}

// Validate - validates the id_token.
func (r *Config) Validate(ctx context.Context, arn arn.ARN, token, accessToken, dsecs string, claims map[string]any) error {
	jp := &jwtgo.Parser{ValidMethods: validSigningMethods}

	keyFuncCallback := func(jwtToken *jwtgo.Token) (any, error) {
		kid, ok := jwtToken.Header["kid"].(string)
		if !ok {
			return nil, fmt.Errorf("Invalid kid value %v", jwtToken.Header["kid"])
		}
		pubkey := r.pubKeys.get(arn, kid)
		if pubkey == nil {
			return nil, fmt.Errorf("No public key found for kid %s", kid)
		}
		return verificationKeyFor(jwtToken.Method, pubkey)
	}

	pCfg, ok := r.arnProviderCfgsMap[arn]
	if !ok {
		return fmt.Errorf("Role %s does not exist", arn)
	}

	// A key set older than jwksMaxAge is fetched again first; if that
	// fetch fails, the last good set is used (fork note 192).
	if r.pubKeys.stale(r.pubKeys.fetch(arn)) {
		_ = r.refreshPublicKey(arn, false)
	}

	mclaims := jwtgo.MapClaims(claims)
	jwtToken, err := jp.ParseWithClaims(token, &mclaims, keyFuncCallback)
	if err != nil {
		// A new key set can change only the key lookup and the signature
		// check: a malformed token, an expired one or a failed claim does
		// not make the server fetch the JWKS (fork note 192).
		if !errors.Is(err, jwtgo.ErrTokenUnverifiable) && !errors.Is(err, jwtgo.ErrTokenSignatureInvalid) {
			return err
		}
		if err = r.refreshPublicKey(arn, true); err != nil {
			return err
		}
		// Use the same restricted parser; the package-level parser has
		// no algorithm allow-list.
		jwtToken, err = jp.ParseWithClaims(token, &mclaims, keyFuncCallback)
		if err != nil {
			return err
		}
	}

	if !jwtToken.Valid {
		return ErrTokenExpired
	}

	// The issuer and the audience are the ID token's own: they are checked
	// before userinfo can add claims (fork note 135).
	if err = checkIssuers(pCfg.Issuers, pCfg.DiscoveryDoc.Issuer, mclaims); err != nil {
		return err
	}

	// Validate that matching clientID appears in the aud or azp claims.

	// REQUIRED. Audience(s) that this ID Token is intended for.
	// It MUST contain the OAuth 2.0 client_id of the Relying Party
	// as an audience value. It MAY also contain identifiers for
	// other audiences. In the general case, the aud value is an
	// array of case sensitive strings. In the common special case
	// when there is one audience, the aud value MAY be a single
	// case sensitive
	audValues, ok := policy.GetValuesFromClaims(mclaims, audClaim)
	if !ok {
		return errors.New("STS JWT Token has `aud` claim invalid, `aud` must match configured OpenID Client ID")
	}
	if !audValues.Contains(pCfg.ClientID) {
		// if audience claims is missing, look for "azp" claims.
		// OPTIONAL. Authorized party - the party to which the ID
		// Token was issued. If present, it MUST contain the OAuth
		// 2.0 Client ID of this party. This Claim is only needed
		// when the ID Token has a single audience value and that
		// audience is different than the authorized party. It MAY
		// be included even when the authorized party is the same
		// as the sole audience. The azp value is a case sensitive
		// string containing a StringOrURI value
		azpValues, ok := policy.GetValuesFromClaims(mclaims, azpClaim)
		if !ok {
			return errors.New("STS JWT Token has `azp` claim invalid, `azp` must match configured OpenID Client ID")
		}
		if !azpValues.Contains(pCfg.ClientID) {
			return errors.New("STS JWT Token has `azp` claim invalid, `azp` must match configured OpenID Client ID")
		}
	}

	if err = updateClaimsExpiry(dsecs, mclaims); err != nil {
		return err
	}

	return r.updateUserinfoClaims(ctx, arn, accessToken, mclaims)
}

// checkIssuers checks the token's "iss" against the issuers the
// administrator configured for the provider (`issuer`), or else against the
// discovery document's issuer.
func checkIssuers(configured []string, discovery string, claims jwtgo.MapClaims) error {
	if len(configured) == 0 {
		return checkIssuer(discovery, claims)
	}
	for _, issuer := range configured {
		if checkIssuer(issuer, claims) == nil {
			return nil
		}
	}
	return errors.New("STS JWT Token has `iss` claim invalid, `iss` must be one of the provider's configured issuers")
}

// checkIssuer compares the token's "iss" with the issuer of the provider's
// discovery document (OpenID Connect Core 3.1.3.7): keys may be shared by
// the tenants of one identity service (fork note 135). A discovery issuer
// with the placeholder {tenantid} (Microsoft's multi-tenant endpoints) is
// matched with the token's "tid". A provider without a discovery document
// has no issuer to compare.
func checkIssuer(issuer string, claims jwtgo.MapClaims) error {
	if issuer == "" {
		return nil
	}
	if strings.Contains(issuer, "{tenantid}") {
		tid, _ := claims["tid"].(string)
		if tid == "" {
			return errors.New("STS JWT Token has no `tid` claim for the provider's issuer")
		}
		issuer = strings.ReplaceAll(issuer, "{tenantid}", tid)
	}
	// Google documents ID tokens with "accounts.google.com" for the
	// issuer "https://accounts.google.com": the same host, no scheme.
	// A trailing slash is not part of the identity: proxies add or drop it.
	iss, _ := claims["iss"].(string)
	iss, issuer = strings.TrimSuffix(iss, "/"), strings.TrimSuffix(issuer, "/")
	if iss != issuer && "https://"+iss != issuer {
		return fmt.Errorf("STS JWT Token has `iss` claim %q, the OpenID provider's issuer is %q (set `issuer` for the provider if its tokens carry another)", iss, issuer)
	}
	return nil
}

// userinfoProtectedClaims are the ID token's own: userinfo never supplies
// them (fork note 135).
var userinfoProtectedClaims = map[string]bool{
	"iss": true, "sub": true, "aud": true, "azp": true,
	"exp": true, "iat": true, "nbf": true, "nonce": true,
}

func (r *Config) updateUserinfoClaims(ctx context.Context, arn arn.ARN, accessToken string, claims map[string]any) error {
	pCfg, ok := r.arnProviderCfgsMap[arn]
	// If claim user info is enabled, get claims from userInfo
	// and overwrite them with the claims from JWT.
	if ok && pCfg.ClaimUserinfo {
		if accessToken == "" {
			return errors.New("access_token is mandatory if user_info claim is enabled")
		}
		uclaims, err := pCfg.UserInfo(ctx, accessToken, r.transport)
		if err != nil {
			return err
		}
		// The access token may be another subject's: its userinfo is
		// used only for the ID token's subject (OpenID Connect Core
		// 5.3.4).
		sub, _ := claims["sub"].(string)
		if usub, _ := uclaims["sub"].(string); sub == "" || usub != sub {
			return errors.New("STS userinfo `sub` does not match the ID token's `sub`")
		}
		for k, v := range uclaims {
			if userinfoProtectedClaims[k] {
				continue
			}
			if _, ok := claims[k]; !ok { // only add to claims not update it.
				claims[k] = v
			}
		}
	}
	return nil
}

// DiscoveryDoc - parses the output from openid-configuration
// for example https://accounts.google.com/.well-known/openid-configuration
type DiscoveryDoc struct {
	Issuer                           string   `json:"issuer,omitempty"`
	AuthEndpoint                     string   `json:"authorization_endpoint,omitempty"`
	TokenEndpoint                    string   `json:"token_endpoint,omitempty"`
	EndSessionEndpoint               string   `json:"end_session_endpoint,omitempty"`
	UserInfoEndpoint                 string   `json:"userinfo_endpoint,omitempty"`
	RevocationEndpoint               string   `json:"revocation_endpoint,omitempty"`
	JwksURI                          string   `json:"jwks_uri,omitempty"`
	ResponseTypesSupported           []string `json:"response_types_supported,omitempty"`
	SubjectTypesSupported            []string `json:"subject_types_supported,omitempty"`
	IDTokenSigningAlgValuesSupported []string `json:"id_token_signing_alg_values_supported,omitempty"`
	ScopesSupported                  []string `json:"scopes_supported,omitempty"`
	TokenEndpointAuthMethods         []string `json:"token_endpoint_auth_methods_supported,omitempty"`
	ClaimsSupported                  []string `json:"claims_supported,omitempty"`
	CodeChallengeMethodsSupported    []string `json:"code_challenge_methods_supported,omitempty"`
}

func parseDiscoveryDoc(u *xnet.URL, transport http.RoundTripper, closeRespFn func(io.ReadCloser)) (DiscoveryDoc, error) {
	d := DiscoveryDoc{}
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return d, err
	}
	clnt := http.Client{
		Transport: transport,
	}
	resp, err := clnt.Do(req)
	if err != nil {
		return d, err
	}
	defer closeRespFn(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return d, fmt.Errorf("unexpected error returned by %s : status(%s)", u, resp.Status)
	}
	dec := json.NewDecoder(resp.Body)
	if err = dec.Decode(&d); err != nil {
		return d, err
	}
	return d, nil
}
