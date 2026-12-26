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
	"sync"
	"testing"
	"time"

	jwtgo "github.com/golang-jwt/jwt/v4"
	"github.com/minio/madmin-go/v3"
	minio "github.com/minio/minio-go/v7"
)

// ipIDP is a minimal OpenID provider: discovery document, JWKS, userinfo,
// a token endpoint and a Keycloak-style admin API for user lookups.
type ipIDP struct {
	srv      *httptest.Server
	mu       sync.Mutex
	keys     []*rsa.PrivateKey // the last one signs
	kids     []string
	issuer   string                    // the discovery document's issuer; empty: the server's URL
	userinfo map[string]map[string]any // access token -> claims
	users    map[string]bool           // Keycloak admin API: user id -> enabled
	lookups  []string                  // user ids the admin API was asked for
}

func newIPIDP(t *testing.T, kid string) *ipIDP {
	p := &ipIDP{userinfo: map[string]map[string]any{}, users: map[string]bool{}}
	p.addKey(t, kid)
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		u := p.srv.URL
		issuer := p.issuer
		if issuer == "" {
			issuer = u
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": issuer, "authorization_endpoint": u + "/auth", "token_endpoint": u + "/token",
			"jwks_uri": u + "/jwks", "userinfo_endpoint": u + "/userinfo",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
			"scopes_supported":                      []string{"openid"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		keys := []map[string]string{}
		for i, key := range p.keys {
			keys = append(keys, map[string]string{
				"kty": "RSA", "use": "sig", "alg": "RS256", "kid": p.kids[i],
				"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := p.userinfo[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(claims)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "kc-admin-token", "expires_in": 300})
	})
	mux.HandleFunc("/admin/realms/master/users/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer kc-admin-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/admin/realms/master/users/")
		p.mu.Lock()
		p.lookups = append(p.lookups, id)
		enabled, known := p.users[id]
		p.mu.Unlock()
		if !known {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "username": id, "enabled": enabled})
	})
	// The realm's user list: the provider asks it after a 404 for a user,
	// to tell a removed user from a wrong admin URL or realm.
	mux.HandleFunc("/admin/realms/master/users", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer kc-admin-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("[]"))
	})
	p.srv = httptest.NewServer(mux)
	return p
}

// setUser sets whether the provider knows and enables a user. The server's
// background purge asks the provider about users at any time, so the map is
// written under the lock its handler reads it with.
func (p *ipIDP) setUser(id string, enabled bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.users[id] = enabled
}

func (p *ipIDP) addKey(t *testing.T, kid string) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa: %v", err)
	}
	p.mu.Lock()
	p.keys, p.kids = append(p.keys, key), append(p.kids, kid)
	p.mu.Unlock()
}

// token signs claims with the provider's newest key. iss and exp are added
// unless the claims carry them; a nil value removes the claim.
func (p *ipIDP) token(claims map[string]any) string {
	mc := jwtgo.MapClaims{"iss": p.srv.URL, "iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix()}
	for k, v := range claims {
		if v == nil {
			delete(mc, k)
			continue
		}
		mc[k] = v
	}
	p.mu.Lock()
	key, kid := p.keys[len(p.keys)-1], p.kids[len(p.kids)-1]
	p.mu.Unlock()
	tok := jwtgo.NewWithClaims(jwtgo.SigningMethodRS256, mc)
	tok.Header["kid"] = kid
	s, err := tok.SignedString(key)
	if err != nil {
		panic(err)
	}
	return s
}

var ipExpRe = regexp.MustCompile(`<Expiration>([^<]+)</Expiration>`)

// TestIdentityPurgeAndIssuer: the hourly OpenID purge with a Keycloak
// provider next to internal users, the issuer check with the provider's
// issuer setting, exp, session policies, metrics claims, deleted users'
// temporary credentials (fork note 135). Every row must be OK.
func TestIdentityPurgeAndIssuer(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)

	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Second)
	defer cancel()

	e := &ipEnv{s: suite, c: c, t: t}
	defer func() {
		t.Log("\n" + strings.Join(e.rows, "\n"))
		for _, row := range e.rows {
			if strings.Contains(row, "| BYPASS") || strings.Contains(row, "| BROKEN") || strings.Contains(row, "PANIC") {
				t.Errorf("%s", row)
			}
		}
	}()

	const b = "r4oidc"
	if err := suite.client.MakeBucket(ctx, b, minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("make bucket: %v", err)
	}
	e.put(b, "priv/secret.txt", []byte("SECRET-root"), minio.PutObjectOptions{})
	e.put(b, "pub/hello.txt", []byte("hello"), minio.PutObjectOptions{})
	lowPolicy := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + b + `/pub/*"}]}`
	e.policy(ctx, "r4-low", lowPolicy)
	e.policy(ctx, "r4-ms", lowPolicy)
	e.policy(ctx, "r4-goog", lowPolicy)

	// corp: role policy consoleAdmin. kc: the claim-based provider with
	// vendor=keycloak (the documented Keycloak setup: policy claim plus the
	// admin URL). ms: a discovery issuer with {tenantid}. goog: a discovery
	// issuer https://accounts.r4.example.
	corp, kc, ms, goog := newIPIDP(t, "kid-corp"), newIPIDP(t, "kid-kc"), newIPIDP(t, "kid-ms"), newIPIDP(t, "kid-goog")
	defer corp.srv.Close()
	defer kc.srv.Close()
	defer ms.srv.Close()
	defer goog.srv.Close()
	ms.issuer = "https://login.r4.example/{tenantid}/v2.0"
	goog.issuer = "https://accounts.r4.example"

	for _, cfg := range []string{
		"identity_openid:corp config_url=" + corp.srv.URL + "/.well-known/openid-configuration client_id=corp-client client_secret=corp-client-secret scopes=openid redirect_uri=http://127.0.0.1:10000/oauth_callback role_policy=consoleAdmin issuer=" + corp.srv.URL + "," + strings.Replace(corp.srv.URL, "127.0.0.1", "localhost", 1),
		"identity_openid config_url=" + kc.srv.URL + "/.well-known/openid-configuration client_id=kc-client client_secret=kc-client-secret scopes=openid redirect_uri=http://127.0.0.1:10000/oauth_callback claim_name=policy vendor=keycloak keycloak_admin_url=" + kc.srv.URL + "/admin keycloak_realm=master",
		"identity_openid:ms config_url=" + ms.srv.URL + "/.well-known/openid-configuration client_id=ms-client client_secret=ms-client-secret scopes=openid redirect_uri=http://127.0.0.1:10000/oauth_callback role_policy=r4-ms issuer=https://login.r4.example/{tenantid}/v2.0,https://sts.windows.net/{tenantid}/",
		"identity_openid:goog config_url=" + goog.srv.URL + "/.well-known/openid-configuration client_id=goog-client client_secret=goog-client-secret scopes=openid redirect_uri=http://127.0.0.1:10000/oauth_callback role_policy=r4-goog",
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
	corpARN, msARN, googARN := arns["consoleAdmin"], arns["r4-ms"], arns["r4-goog"]
	if corpARN == "" || msARN == "" || googARN == "" {
		c.Fatalf("role ARNs missing: %v", arns)
	}

	sts := func(id, what string, wantDenied bool, form url.Values) (ipCreds, bool) {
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
			detail = ipCode(body)
		} else if m := ipExpRe.FindStringSubmatch(body); m != nil {
			if t, err := time.Parse(time.RFC3339, m[1]); err == nil {
				detail = fmt.Sprintf("credentials issued, valid for %.1f h", time.Until(t).Hours())
			}
		}
		e.line(id, what, want, code, verdict, detail)
		return cr, ok
	}

	// ------------------------------------------------------------------
	// B: the issuer check and the setups it meets.
	corpTok := func(extra map[string]any) string {
		claims := map[string]any{"sub": "corp-user", "aud": "corp-client"}
		for k, v := range extra {
			claims[k] = v
		}
		return corp.token(claims)
	}
	corpCred, corpOK := sts("B0", "corp: token with iss = the discovery issuer (control)", false, url.Values{"WebIdentityToken": {corpTok(nil)}, "RoleArn": {corpARN}})
	otherName := strings.Replace(corp.srv.URL, "127.0.0.1", "localhost", 1)
	sts("B1", "corp: token with iss "+otherName+" (the same provider under another host name, as Keycloak answers by request host)", false, url.Values{"WebIdentityToken": {corpTok(map[string]any{"iss": otherName})}, "RoleArn": {corpARN}})
	sts("B2", "corp: token with iss = the discovery issuer plus a trailing slash", false, url.Values{"WebIdentityToken": {corpTok(map[string]any{"iss": corp.srv.URL + "/"})}, "RoleArn": {corpARN}})
	sts("B3", "corp: token without iss", true, url.Values{"WebIdentityToken": {corpTok(map[string]any{"iss": nil})}, "RoleArn": {corpARN}})
	msTok := func(tid, iss any) string {
		return ms.token(map[string]any{"sub": "ms-user", "aud": "ms-client", "tid": tid, "iss": iss})
	}
	sts("B4", "ms (discovery issuer https://login.r4.example/{tenantid}/v2.0): tid T1, iss .../T1/v2.0", false, url.Values{"WebIdentityToken": {msTok("T1", "https://login.r4.example/T1/v2.0")}, "RoleArn": {msARN}})
	sts("B5", "ms: tid T2, iss .../T2/v2.0 (another tenant of the same service: accepted by a {tenantid} issuer)", false, url.Values{"WebIdentityToken": {msTok("T2", "https://login.r4.example/T2/v2.0")}, "RoleArn": {msARN}})
	sts("B6", "ms: tid T1, iss .../T2/v2.0", true, url.Values{"WebIdentityToken": {msTok("T1", "https://login.r4.example/T2/v2.0")}, "RoleArn": {msARN}})
	sts("B7", "ms: no tid, iss .../T1/v2.0", true, url.Values{"WebIdentityToken": {msTok(nil, "https://login.r4.example/T1/v2.0")}, "RoleArn": {msARN}})
	sts("B8", "ms: tid T1, iss https://sts.windows.net/T1/ (a v1.0 token against a v2.0 discovery document)", false, url.Values{"WebIdentityToken": {msTok("T1", "https://sts.windows.net/T1/")}, "RoleArn": {msARN}})
	googTok := func(iss string) string {
		return goog.token(map[string]any{"sub": "g-user", "aud": "goog-client", "iss": iss})
	}
	sts("B9", "goog (discovery issuer https://accounts.r4.example): iss https://accounts.r4.example", false, url.Values{"WebIdentityToken": {googTok("https://accounts.r4.example")}, "RoleArn": {googARN}})
	sts("B10", "goog: iss accounts.r4.example (no scheme, as Google documents for its own issuer)", false, url.Values{"WebIdentityToken": {googTok("accounts.r4.example")}, "RoleArn": {googARN}})
	sts("B11", "goog: iss http://accounts.r4.example", true, url.Values{"WebIdentityToken": {googTok("http://accounts.r4.example")}, "RoleArn": {googARN}})

	// Key rotation: the provider signs with a key added after the server
	// read its key set.
	corp.addKey(t, "kid-corp-2")
	sts("B12", "corp: token signed with a key the provider added after the server started (key rotation)", false, url.Values{"WebIdentityToken": {corpTok(nil)}, "RoleArn": {corpARN}})
	// The other provider's new key must not open corp's role.
	goog.addKey(t, "kid-goog-2")
	sts("B13", "token signed with goog's new key, aud corp-client, iss of corp, RoleArn of corp", true,
		url.Values{"WebIdentityToken": {goog.token(map[string]any{"sub": "g-user", "aud": "corp-client", "iss": corp.srv.URL})}, "RoleArn": {corpARN}})

	// ------------------------------------------------------------------
	// X: exp.
	sts("X0", "corp: token with exp 0, DurationSeconds=31536000 (jwt-go reads exp 0 as no exp)", true, url.Values{"WebIdentityToken": {corpTok(map[string]any{"exp": 0})}, "RoleArn": {corpARN}, "DurationSeconds": {"31536000"}})
	sts("X1", "corp: token with exp 0, no DurationSeconds", true, url.Values{"WebIdentityToken": {corpTok(map[string]any{"exp": 0})}, "RoleArn": {corpARN}})
	sts("X2", "corp: token with exp as a string of digits, DurationSeconds=31536000", true, url.Values{"WebIdentityToken": {corpTok(map[string]any{"exp": fmt.Sprintf("%d", time.Now().Add(5*time.Minute).Unix())})}, "RoleArn": {corpARN}, "DurationSeconds": {"31536000"}})

	// ------------------------------------------------------------------
	// S: a session policy of the request survives the removal of MinIO's
	// own claim names; such a claim from the token does not.
	narrow := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + b + `/pub/*"}]}`
	if cr, ok := sts("S0", "corp (consoleAdmin): request with Policy=<GetObject on pub/* only>", false, url.Values{"WebIdentityToken": {corpTok(nil)}, "RoleArn": {corpARN}, "Policy": {narrow}}); ok {
		e.probe("S0a", "  the session of S0: GET pub/hello.txt", false, cr.req("GET", "/"+b+"/pub/hello.txt", "", nil, nil))
		e.probe("S0b", "  the session of S0: GET priv/secret.txt (outside the session policy)", true, cr.req("GET", "/"+b+"/priv/secret.txt", "", nil, nil))
		e.probe("S0c", "  the session of S0: GET /minio/admin/v3/list-users (outside the session policy)", true, cr.req("GET", "/minio/admin/v3/list-users", "", nil, nil))
	}

	// ------------------------------------------------------------------
	// M: the metrics endpoint for derived credentials whose role allows it.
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
		e.probe(id, what, wantDenied, ipReq{method: "GET", path: "/minio/v2/metrics/cluster", headers: headers})
	}
	if corpOK {
		metrics("M0", "metrics with the corp session (role policy consoleAdmin allows admin:Prometheus)", false, bearer(corpCred.ak, corpCred.sk, nil), ipHdr("X-Amz-Security-Token", corpCred.token))
	}
	e.user(ctx, "prom", "prom-secret-key", "r4-prom", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"admin:Prometheus"}]}`)
	metrics("M1", "metrics with the token of user prom (policy allows admin:Prometheus)", false, bearer("prom", "prom-secret-key", nil), nil)
	if sa, err := suite.adm.AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: "prom"}); err == nil {
		metrics("M2", "metrics with the token of prom's service account (inherits prom's policy)", false, bearer(sa.AccessKey, sa.SecretKey, nil), nil)
	}

	// ------------------------------------------------------------------
	// P: the hourly purge for OpenID with a Keycloak-vendor claim-based
	// provider, and the internal users of the same server.
	for _, u := range []string{"ivan", "sven", "otto"} {
		e.user(ctx, u, u+"-secret-key", "r4-low", "")
	}
	_, _, ivanSTS, ivanOK := e.assumeRole("ivan", "ivan-secret-key", nil)
	svenSA, svenErr := suite.adm.AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: "sven"})
	kc.setUser("kc-user-here", true)
	kcTok := func(sub string) string {
		return kc.token(map[string]any{"sub": sub, "aud": "kc-client", "policy": "r4-low"})
	}
	hereCred, hereOK := sts("P0", "kc (claim-based, vendor=keycloak): user kc-user-here signs in (Keycloak knows the user, enabled)", false, url.Values{"WebIdentityToken": {kcTok("kc-user-here")}})
	goneCred, goneOK := sts("P1", "kc: user kc-user-gone signs in (Keycloak will answer 404 for this user id afterwards)", false, url.Values{"WebIdentityToken": {kcTok("kc-user-gone")}})
	parentsLine := func() string {
		names := []string{}
		for p, inf := range globalIAMSys.store.GetAllParentUsers() {
			names = append(names, fmt.Sprintf("%s (sub %s)", p, inf.subClaimValue))
		}
		sort.Strings(names)
		return fmt.Sprintf("%d: %v", len(names), names)
	}
	e.info("P2", "GetAllParentUsers() before the purge (ivan: AssumeRole credentials only; sven: a service account; otto: neither)", parentsLine())
	exists := func(user string) string {
		if _, ok := globalIAMSys.GetUser(ctx, user); ok {
			return "exists"
		}
		return "DELETED"
	}
	e.info("P3", "internal users before the purge", fmt.Sprintf("ivan %s, sven %s, otto %s", exists("ivan"), exists("sven"), exists("otto")))
	kc.mu.Lock()
	kc.lookups = nil
	kc.mu.Unlock()
	func() {
		defer func() {
			if r := recover(); r != nil {
				e.info("P4", "purgeExpiredCredentialsForExternalSSO()", fmt.Sprintf("PANIC: %v", r))
			}
		}()
		globalIAMSys.purgeExpiredCredentialsForExternalSSO(ctx)
		e.info("P4", "purgeExpiredCredentialsForExternalSSO() (what the hourly routine calls when a provider has a vendor)", "returned")
	}()
	kc.mu.Lock()
	asked := append([]string(nil), kc.lookups...)
	kc.mu.Unlock()
	sort.Strings(asked)
	e.info("P5", "user ids the purge asked the Keycloak admin API for", fmt.Sprintf("%d: %v", len(asked), asked))
	userLine := func(id, user string) {
		verdict := "OK"
		state := exists(user)
		if state != "exists" {
			verdict = "BROKEN"
		}
		e.line(id, "internal user "+user+" after the purge", "exist", 0, verdict, state)
	}
	userLine("P6", "ivan")
	userLine("P7", "sven")
	userLine("P8", "otto")
	e.probe("P9", "ivan GET pub/hello.txt with his own access key after the purge", false, ipReq{method: "GET", path: "/" + b + "/pub/hello.txt", accessKey: "ivan", secretKey: "ivan-secret-key"})
	if ivanOK {
		e.probe("P10", "ivan's AssumeRole credentials after the purge", false, ivanSTS.req("GET", "/"+b+"/pub/hello.txt", "", nil, nil))
	}
	if svenErr == nil {
		e.probe("P11", "sven's service account after the purge", false, ipReq{method: "GET", path: "/" + b + "/pub/hello.txt", accessKey: svenSA.AccessKey, secretKey: svenSA.SecretKey})
	}
	if hereOK {
		e.probe("P12", "the session of kc-user-here after the purge (Keycloak: enabled)", false, hereCred.req("GET", "/"+b+"/pub/hello.txt", "", nil, nil))
	}
	if goneOK {
		e.probe("P13", "the session of kc-user-gone after the purge (Keycloak: 404)", true, goneCred.req("GET", "/"+b+"/pub/hello.txt", "", nil, nil))
	}

	// ------------------------------------------------------------------
	// D: an internal user is deleted; the temporary credentials go too.
	e.user(ctx, "dora", "dora-secret-key", "r4-low", "")
	e.user(ctx, "dan", "dan-secret-key", "r4-low", "")
	_, _, doraSTS, doraOK := e.assumeRole("dora", "dora-secret-key", nil)
	_, _, danSTS, danOK := e.assumeRole("dan", "dan-secret-key", nil)
	if doraOK && danOK {
		e.probe("D0", "dora's AssumeRole credentials (control)", false, doraSTS.req("GET", "/"+b+"/pub/hello.txt", "", nil, nil))
		if err := suite.adm.RemoveUser(ctx, "dora"); err != nil {
			c.Fatalf("remove dora: %v", err)
		}
		e.probe("D1", "the same after the admin removed dora", true, doraSTS.req("GET", "/"+b+"/pub/hello.txt", "", nil, nil))
		e.user(ctx, "dora", "dora-new-secret-key", "r4-low", "")
		e.probe("D2", "the old credentials after a new user dora was created", true, doraSTS.req("GET", "/"+b+"/pub/hello.txt", "", nil, nil))
		e.probe("D3", "dan's AssumeRole credentials (control: another user's are not touched)", false, danSTS.req("GET", "/"+b+"/pub/hello.txt", "", nil, nil))
	}
}
