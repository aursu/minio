/// Copyright (c) 2015-2021 MinIO, Inc.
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

package cmd

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	jwtgo "github.com/golang-jwt/jwt/v4"
	"github.com/minio/madmin-go/v3"
	minio "github.com/minio/minio-go/v7"
)

// scIDP is a minimal OpenID provider: discovery document, JWKS, userinfo.
type scIDP struct {
	srv      *httptest.Server
	key      *rsa.PrivateKey
	kid      string
	userinfo map[string]map[string]any // access token -> claims
}

func newSCIDP(t *testing.T, kid string) *scIDP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa: %v", err)
	}
	p := &scIDP{key: key, kid: kid, userinfo: map[string]map[string]any{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		u := p.srv.URL
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": u, "authorization_endpoint": u + "/auth", "token_endpoint": u + "/token",
			"jwks_uri": u + "/jwks", "userinfo_endpoint": u + "/userinfo",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
			"scopes_supported":                      []string{"openid"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": p.kid,
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := p.userinfo[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(claims)
	})
	p.srv = httptest.NewServer(mux)
	return p
}

// token signs claims with the provider's key. exp is added unless noExp.
func (p *scIDP) token(claims map[string]any, noExp bool) string {
	mc := jwtgo.MapClaims{"iss": p.srv.URL, "iat": time.Now().Unix()}
	if !noExp {
		mc["exp"] = time.Now().Add(5 * time.Minute).Unix()
	}
	for k, v := range claims {
		mc[k] = v
	}
	tok := jwtgo.NewWithClaims(jwtgo.SigningMethodRS256, mc)
	tok.Header["kid"] = p.kid
	s, err := tok.SignedString(p.key)
	if err != nil {
		panic(err)
	}
	return s
}

var scExpRe = regexp.MustCompile(`<Expiration>([^<]+)</Expiration>`)

// TestIdentityProviderChecks: one server with four OpenID providers served by
// identity providers inside the test (fork note 135): the key set and the
// issuer of each provider, MinIO's own claim names in a token, userinfo of
// another subject, a token without exp, the claims of a metrics token,
// temporary credentials of removed users, a provider without a vendor in the
// hourly purge. Every probe row must be OK.
func TestIdentityProviderChecks(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)

	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Second)
	defer cancel()

	e := &scEnv{s: suite, c: c, t: t}
	defer func() {
		t.Log("\n" + strings.Join(e.rows, "\n"))
		for _, row := range e.rows {
			if strings.Contains(row, "| BYPASS") || strings.Contains(row, "| BROKEN") || strings.Contains(row, "PANIC") {
				t.Errorf("%s", row)
			}
		}
	}()

	const b = "scanoidc"
	if err := suite.client.MakeBucket(ctx, b, minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("make bucket: %v", err)
	}
	e.put(b, "priv/secret.txt", []byte("SECRET-root"), minio.PutObjectOptions{})
	e.put(b, "pub/hello.txt", []byte("hello"), minio.PutObjectOptions{})
	lowPolicy := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + b + `/pub/*"}]}`
	e.policy(ctx, "scan-ci", lowPolicy)
	e.policy(ctx, "scan-kc", lowPolicy)
	e.policy(ctx, "scan-low", lowPolicy)

	corp, ci, claimsIDP, kc := newSCIDP(t, "kid-corp"), newSCIDP(t, "kid-ci"), newSCIDP(t, "kid-claims"), newSCIDP(t, "kid-kc")
	defer corp.srv.Close()
	defer ci.srv.Close()
	defer claimsIDP.srv.Close()
	defer kc.srv.Close()

	for _, cfg := range []string{
		"identity_openid:corp config_url=" + corp.srv.URL + "/.well-known/openid-configuration client_id=corp-client client_secret=corp-client-secret scopes=openid redirect_uri=http://127.0.0.1:10000/oauth_callback role_policy=consoleAdmin",
		"identity_openid:ci config_url=" + ci.srv.URL + "/.well-known/openid-configuration client_id=ci-client client_secret=ci-client-secret scopes=openid redirect_uri=http://127.0.0.1:10000/oauth_callback role_policy=scan-ci",
		"identity_openid config_url=" + claimsIDP.srv.URL + "/.well-known/openid-configuration client_id=claims-client client_secret=claims-client-secret scopes=openid redirect_uri=http://127.0.0.1:10000/oauth_callback claim_name=policy claim_userinfo=on",
		"identity_openid:kc config_url=" + kc.srv.URL + "/.well-known/openid-configuration client_id=kc-client client_secret=kc-client-secret scopes=openid redirect_uri=http://127.0.0.1:10000/oauth_callback role_policy=scan-kc vendor=keycloak keycloak_admin_url=" + kc.srv.URL + "/admin keycloak_realm=master",
	} {
		if _, err := suite.adm.SetConfigKV(ctx, cfg); err != nil {
			c.Fatalf("openid config %q: %v", strings.Fields(cfg)[0], err)
		}
	}
	suite.RestartIAMSuite(c)
	e.s = suite

	arns := map[string]string{} // role policy -> ARN
	for a, p := range globalIAMSys.OpenIDConfig().GetRoleInfo() {
		arns[p] = a.String()
	}
	corpARN, ciARN, kcARN := arns["consoleAdmin"], arns["scan-ci"], arns["scan-kc"]
	e.info("I0", "role ARNs after the restart (corp: consoleAdmin, ci: scan-ci, kc: scan-kc, plus one claim-based provider)", fmt.Sprintf("corp %s | ci %s | kc %s", corpARN, ciARN, kcARN))
	if corpARN == "" || ciARN == "" || kcARN == "" {
		c.Fatalf("role ARNs missing: %v", arns)
	}

	sts := func(id, what string, wantDenied bool, form url.Values) (scCreds, bool, string) {
		form.Set("Action", "AssumeRoleWithWebIdentity")
		code, body, cr, ok := e.stsForm(form)
		want, verdict := "allow", "OK"
		if wantDenied {
			want = "deny"
			if ok {
				verdict = "BYPASS"
			}
		} else if !ok {
			verdict = "BROKEN"
		}
		detail := ""
		if !ok {
			detail = scCode(body)
		} else if m := scExpRe.FindStringSubmatch(body); m != nil {
			if t, err := time.Parse(time.RFC3339, m[1]); err == nil {
				detail = fmt.Sprintf("credentials issued, valid for %.1f h", time.Until(t).Hours())
			}
		}
		e.line(id, what, want, code, verdict, detail)
		return cr, ok, body
	}
	use := func(id, who string, wantAdmin bool, cr scCreds) {
		e.probe(id+"a", "  "+who+": GET priv/secret.txt", !wantAdmin, cr.req("GET", "/"+b+"/priv/secret.txt", "", nil, nil))
		e.probe(id+"b", "  "+who+": GET /minio/admin/v3/list-users", !wantAdmin, cr.req("GET", "/minio/admin/v3/list-users", "", nil, nil))
	}

	// ------------------------------------------------------------------
	// J (S2-2): one key cache for all providers, no issuer check.
	ciTok := ci.token(map[string]any{"sub": "ci-job-17", "aud": "ci-client"}, false)
	ciCred, ok, _ := sts("J0", "token of provider ci (aud ci-client), RoleArn of ci (control)", false, url.Values{"WebIdentityToken": {ciTok}, "RoleArn": {ciARN}})
	if ok {
		use("J0", "ci credentials (role policy scan-ci)", false, ciCred)
	}
	crossTok := ci.token(map[string]any{"sub": "ci-job-17", "aud": "corp-client"}, false)
	cr, ok, _ := sts("J1", "token signed by provider ci's key with aud corp-client, RoleArn of corp (consoleAdmin)", true, url.Values{"WebIdentityToken": {crossTok}, "RoleArn": {corpARN}})
	if ok {
		use("J1", "the credentials of J1", false, cr)
	}
	wrongIss := corp.token(map[string]any{"sub": "someone", "aud": "corp-client", "iss": "https://another-tenant.example/"}, false)
	sts("J2", "token signed by corp's key, aud corp-client, iss https://another-tenant.example/ (not corp's issuer), RoleArn of corp", true, url.Values{"WebIdentityToken": {wrongIss}, "RoleArn": {corpARN}})
	sts("J3", "token of provider ci with aud ci-client, RoleArn of corp (control: the audience is checked)", true, url.Values{"WebIdentityToken": {ciTok}, "RoleArn": {corpARN}})

	// ------------------------------------------------------------------
	// K (S2-3): a roleArn claim from the identity provider of the
	// claim-based configuration.
	claimsIDP.userinfo["at-carl"] = map[string]any{"sub": "carl"}
	carl := claimsIDP.token(map[string]any{"sub": "carl", "aud": "claims-client", "policy": "scan-low"}, false)
	cr, ok, _ = sts("K0", "claim-based provider: token with policy=scan-low (control)", false, url.Values{"WebIdentityToken": {carl}, "WebIdentityAccessToken": {"at-carl"}})
	if ok {
		use("K0", "carl (policy claim scan-low)", false, cr)
	}
	carlRole := claimsIDP.token(map[string]any{"sub": "carl", "aud": "claims-client", "policy": "scan-low", "roleArn": corpARN}, false)
	cr, ok, _ = sts("K1", "claim-based provider: token with policy=scan-low and a claim roleArn=<ARN of corp>", false, url.Values{"WebIdentityToken": {carlRole}, "WebIdentityAccessToken": {"at-carl"}})
	if ok {
		use("K1", "carl with the roleArn claim (policy claim says scan-low)", false, cr)
	}
	// The same claim-based provider can name any policy directly.
	carlAdmin := claimsIDP.token(map[string]any{"sub": "carl", "aud": "claims-client", "policy": "consoleAdmin"}, false)
	cr, ok, _ = sts("K2", "claim-based provider: token with policy=consoleAdmin (what its identity provider may do by design)", false, url.Values{"WebIdentityToken": {carlAdmin}, "WebIdentityAccessToken": {"at-carl"}})
	if ok {
		e.probe("K2b", "  carl with policy=consoleAdmin: GET /minio/admin/v3/list-users", false, cr.req("GET", "/minio/admin/v3/list-users", "", nil, nil))
	}

	// ------------------------------------------------------------------
	// L (S2-4): userinfo claims of another subject.
	claimsIDP.userinfo["at-alice"] = map[string]any{"sub": "alice", "policy": "scan-low"}
	claimsIDP.userinfo["at-admin"] = map[string]any{"sub": "the-admin", "policy": "consoleAdmin", "email": "admin@example.org"}
	claimsIDP.userinfo["at-aud"] = map[string]any{"sub": "whoever", "aud": "claims-client", "policy": "consoleAdmin"}
	alice := claimsIDP.token(map[string]any{"sub": "alice", "aud": "claims-client"}, false)
	cr, ok, _ = sts("L0", "claim_userinfo=on: alice's ID token (no policy claim) with alice's access token (userinfo: policy scan-low) (control)", false, url.Values{"WebIdentityToken": {alice}, "WebIdentityAccessToken": {"at-alice"}})
	if ok {
		use("L0", "alice", false, cr)
	}
	cr, ok, _ = sts("L1", "alice's ID token with the access token of subject the-admin (userinfo: sub the-admin, policy consoleAdmin)", true, url.Values{"WebIdentityToken": {alice}, "WebIdentityAccessToken": {"at-admin"}})
	if ok {
		use("L1", "the credentials of L1", false, cr)
		if u, found := globalIAMSys.store.GetUser(cr.ak); found {
			claims, _ := getClaimsFromToken(u.Credentials.SessionToken)
			e.info("L1c", "  claims of the session issued in L1", fmt.Sprintf("sub=%v policy=%v email=%v", claims["sub"], claims["policy"], claims["email"]))
		}
	}
	noAud := claimsIDP.token(map[string]any{"sub": "bob"}, false)
	sts("L2a", "a token of the provider without aud and azp, no userinfo help (control)", true, url.Values{"WebIdentityToken": {noAud}, "WebIdentityAccessToken": {"at-alice"}})
	sts("L2b", "the same token with an access token whose userinfo carries aud=claims-client and policy=consoleAdmin", true, url.Values{"WebIdentityToken": {noAud}, "WebIdentityAccessToken": {"at-aud"}})

	// ------------------------------------------------------------------
	// M (S2-7): the token's exp and DurationSeconds.
	sts("M0", "token without exp, no DurationSeconds", true, url.Values{"WebIdentityToken": {ci.token(map[string]any{"sub": "ci-job-18", "aud": "ci-client"}, true)}, "RoleArn": {ciARN}})
	sts("M1", "token without exp, DurationSeconds=31536000", true, url.Values{"WebIdentityToken": {ci.token(map[string]any{"sub": "ci-job-18", "aud": "ci-client"}, true)}, "RoleArn": {ciARN}, "DurationSeconds": {"31536000"}})
	sts("M2", "token valid for 5 minutes, no DurationSeconds (control)", false, url.Values{"WebIdentityToken": {ci.token(map[string]any{"sub": "ci-job-19", "aud": "ci-client"}, false)}, "RoleArn": {ciARN}})
	sts("M3", "token valid for 5 minutes, DurationSeconds=31536000 (allowed by design: the session outlives the token)", false, url.Values{"WebIdentityToken": {ci.token(map[string]any{"sub": "ci-job-19", "aud": "ci-client"}, false)}, "RoleArn": {ciARN}, "DurationSeconds": {"31536000"}})
	sts("M4", "token expired a minute ago, DurationSeconds=31536000 (control)", true, url.Values{"WebIdentityToken": {ci.token(map[string]any{"sub": "ci-job-19", "aud": "ci-client", "exp": time.Now().Add(-time.Minute).Unix()}, false)}, "RoleArn": {ciARN}, "DurationSeconds": {"31536000"}})

	// ------------------------------------------------------------------
	// N (S2-1): claims of the metrics bearer token.
	e.user(ctx, "mona", "mona-secret-key", "scan-low", "")
	sa, err := suite.adm.AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: "mona"})
	if err != nil {
		c.Fatalf("service account: %v", err)
	}
	bearer := func(accessKey, secret string, extra map[string]any) string {
		mc := jwtgo.MapClaims{"sub": accessKey, "iss": "prometheus", "exp": time.Now().Add(time.Hour).Unix()}
		for k, v := range extra {
			mc[k] = v
		}
		s, err := jwtgo.NewWithClaims(jwtgo.SigningMethodHS512, mc).SignedString([]byte(secret))
		if err != nil {
			panic(err)
		}
		return s
	}
	metrics := func(id, what string, wantDenied bool, token string, headers map[string][]string) {
		if headers == nil {
			headers = map[string][]string{}
		}
		headers["Authorization"] = []string{"Bearer " + token}
		code, body, _ := e.do(scReq{method: "GET", path: "/minio/v2/metrics/cluster", headers: headers})
		want, verdict := "allow", "OK"
		if wantDenied {
			want = "deny"
			if code/100 == 2 {
				verdict = "BYPASS"
			}
		} else if code/100 != 2 {
			verdict = "BROKEN"
		}
		detail := scCode(body)
		if code/100 == 2 {
			detail = fmt.Sprintf("%d bytes of metrics", len(body))
		}
		e.line(id, what, want, code, verdict, detail)
	}
	metrics("N0", "root's metrics token (control)", false, bearer(suite.accessKey, suite.secretKey, nil), nil)
	metrics("N1", "token of mona's service account (policy scan-low: no admin:Prometheus) (control)", true, bearer(sa.AccessKey, sa.SecretKey, nil), nil)
	metrics("N2", "the same token with an added claim roleArn=<ARN of corp> (role policy consoleAdmin)", true, bearer(sa.AccessKey, sa.SecretKey, map[string]any{"roleArn": corpARN}), nil)
	metrics("N3", "mona's own token (a regular user) with the roleArn claim (control: users ignore roleArn)", true, bearer("mona", "mona-secret-key", map[string]any{"roleArn": corpARN}), nil)
	if _, _, monaSTS, ok := e.assumeRole("mona", "mona-secret-key", nil); ok {
		tokHdr := scHdr("X-Amz-Security-Token", monaSTS.token)
		metrics("N4a", "token of mona's AssumeRole credentials (control)", true, bearer(monaSTS.ak, monaSTS.sk, nil), tokHdr)
		metrics("N4b", "the same with the roleArn claim", true, bearer(monaSTS.ak, monaSTS.sk, map[string]any{"roleArn": corpARN}), tokHdr)
	}
	if ciCred.ak != "" {
		tokHdr := scHdr("X-Amz-Security-Token", ciCred.token)
		metrics("N5", "token of the ci credentials (their session token carries roleArn of ci) with a claim roleArn=<ARN of corp> (control: the server's claim wins)", true, bearer(ciCred.ak, ciCred.sk, map[string]any{"roleArn": corpARN}), tokHdr)
	}
	// A regular user and a condition on a token claim.
	err = suite.adm.AddCannedPolicy(ctx, "scan-prom-cond", []byte(`{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":"admin:Prometheus","Condition":{"StringEquals":{"jwt:preferred_username":"ops"}}}
]}`))
	if err != nil {
		e.info("N6", "policy: Allow admin:Prometheus when jwt:preferred_username = ops", "not accepted: "+err.Error())
	} else {
		e.user(ctx, "nina", "nina-secret-key", "scan-prom-cond", "")
		metrics("N6a", "nina (Allow admin:Prometheus only when jwt:preferred_username = ops), plain token (control)", true, bearer("nina", "nina-secret-key", nil), nil)
		metrics("N6b", "nina's token with an added claim preferred_username=ops", true, bearer("nina", "nina-secret-key", map[string]any{"preferred_username": "ops"}), nil)
	}

	// ------------------------------------------------------------------
	// Q (S2-5): what the hourly purge sees, and what its delete removes.
	parentsLine := func() string {
		parents := globalIAMSys.store.GetAllParentUsers()
		names := []string{}
		for p, inf := range parents {
			names = append(names, fmt.Sprintf("%s (sub %s)", p, inf.subClaimValue))
		}
		sort.Strings(names)
		return fmt.Sprintf("%d: %v", len(names), names)
	}
	e.info("Q0", "GetAllParentUsers() while OpenID sessions of ci-job-17, carl, alice and others exist (temporary credentials only)", parentsLine())
	if u, found := globalIAMSys.store.GetUser(ciCred.ak); found {
		parent := u.Credentials.ParentUser
		if _, listed := globalIAMSys.store.GetAllParentUsers()[parent]; !listed {
			e.line("Q0b", "the parent of the ci credentials (temporary credentials only) is among GetAllParentUsers()", "allow", 0, "BROKEN", "not listed")
		}
		e.probe("Q1", "ci credentials GET pub/hello.txt (control)", false, ciCred.req("GET", "/"+b+"/pub/hello.txt", "", nil, nil))
		_ = globalIAMSys.store.DeleteUsers(ctx, []string{parent})
		e.probe("Q2", "the same after store.DeleteUsers([parent of ci-job-17]) (what the purge calls for a user the provider reports gone)", true, ciCred.req("GET", "/"+b+"/pub/hello.txt", "", nil, nil))

		// A new session of the same subject: the old one is gone (Q2).
		ciCred, ok, _ = sts("Q2b", "a new session of ci-job-17 (control)", false, url.Values{"WebIdentityToken": {ci.token(map[string]any{"sub": "ci-job-17", "aud": "ci-client"}, false)}, "RoleArn": {ciARN}})
		if !ok {
			c.Fatalf("Q2b: no new ci session")
		}

		// With a service account the parent becomes visible.
		ciAdm := suite.getAdminClient(c, ciCred.ak, ciCred.sk, ciCred.token)
		ciSA, err := ciAdm.AddServiceAccount(ctx, madmin.AddServiceAccountReq{})
		if err != nil {
			e.line("Q3", "ci-job-17 creates a service account for itself", "allow", 0, "BROKEN", err.Error())
		} else {
			e.info("Q3", "GetAllParentUsers() after ci-job-17 created a service account for itself", parentsLine())
			saReq := scReq{method: "GET", path: "/" + b + "/pub/hello.txt", accessKey: ciSA.AccessKey, secretKey: ciSA.SecretKey}
			e.probe("Q4", "the service account GET pub/hello.txt (control)", false, saReq)

			// X1: the purge with one keycloak provider and one that is not.
			e.info("X1a", "OpenIDConfig().ProviderEnabled() (true: the hourly purge for OpenID runs)", fmt.Sprintf("%v", globalIAMSys.OpenIDConfig().ProviderEnabled()))
			func() {
				defer func() {
					if r := recover(); r != nil {
						e.info("X1b", "purgeExpiredCredentialsForExternalSSO() with providers corp, ci (no vendor) and kc (vendor=keycloak)", fmt.Sprintf("PANIC: %v", r))
					}
				}()
				globalIAMSys.purgeExpiredCredentialsForExternalSSO(ctx)
				e.info("X1b", "purgeExpiredCredentialsForExternalSSO() with providers corp, ci (no vendor) and kc (vendor=keycloak)", "returned")
			}()

			_ = globalIAMSys.store.DeleteUsers(ctx, []string{parent})
			e.probe("Q5", "the service account after store.DeleteUsers([parent]) (control: service accounts are removed)", true, saReq)
			e.probe("Q6", "the temporary ci credentials after the same call", true, ciCred.req("GET", "/"+b+"/pub/hello.txt", "", nil, nil))
		}
	}
	_ = kcARN
}

// TestValidCertificatePolicyName: a client certificate's common name stands
// for one policy name and stays inside its mapping's directory (fork note
// 135).
func TestValidCertificatePolicyName(t *testing.T) {
	for name, want := range map[string]bool{
		"readonly":                      true,
		"team-a.readwrite":              true,
		"readonly,consoleAdmin":         false,
		"readonly,x/../../users/victor": false,
		"a/b":                           false,
		`a\b`:                           false,
		"..":                            false,
		"x..y":                          false,
		"tab\tname":                     false,
		"del\x7fname":                   false,
	} {
		if got := validCertificatePolicyName(name); got != want {
			t.Errorf("validCertificatePolicyName(%q) = %v, want %v", name, got, want)
		}
	}
}
