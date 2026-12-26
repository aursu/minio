// Copyright (c) 2015-2026 MinIO, Inc.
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
	"crypto/sha256"
	"encoding/base64"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	minio "github.com/minio/minio-go/v7"
	"github.com/minio/minio/internal/auth"
)

func openIDParentHash(sub, iss string) string {
	h := sha256.Sum256([]byte("openid:" + sub + ":" + iss))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// openIDPurgeEnv starts a server with a Keycloak-style stub provider and a
// bucket with one object the policy "purge-low" may read.
func openIDPurgeEnv(t *testing.T) (*ipEnv, *ipIDP, func()) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	e := &ipEnv{s: suite, c: c, t: t}
	if err := suite.client.MakeBucket(ctx, "purge", minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("make bucket: %v", err)
	}
	e.put("purge", "pub/hello.txt", []byte("hello"), minio.PutObjectOptions{})
	e.policy(ctx, "purge-low", `{"Version":"2012-10-17","Statement":[`+
		`{"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::purge/pub/*"},`+
		`{"Effect":"Allow","Action":"admin:CreateServiceAccount"},`+
		`{"Effect":"Deny","Action":"sts:AssumeRoleWithWebIdentity","Condition":{"NumericGreaterThan":{"sts:DurationSeconds":"3600"}}}]}`)
	kc := newIPIDP(t, "kid-kc")
	if _, err := suite.adm.SetConfigKV(ctx, "identity_openid config_url="+kc.srv.URL+"/.well-known/openid-configuration"+
		" client_id=kc-client client_secret=kc-client-secret scopes=openid redirect_uri=http://127.0.0.1:10000/oauth_callback"+
		" claim_name=policy vendor=keycloak keycloak_admin_url="+kc.srv.URL+"/admin keycloak_realm=master"); err != nil {
		c.Fatalf("openid config: %v", err)
	}
	suite.RestartIAMSuite(c)
	e.s = suite
	return e, kc, func() {
		kc.srv.Close()
		suite.TearDownSuite(c)
	}
}

// The Keycloak purge asks the provider about an OpenID parent's subject, not
// about an ldapActualUser claim its token carried, and it reaches
// credentials made without iss (fork note 232).
func TestKeycloakPurgeOpenIDParents(t *testing.T) {
	e, kc, done := openIDPurgeEnv(t)
	defer done()
	ctx := t.Context()

	type subject struct {
		sub      string
		extra    map[string]any
		noIss    bool // made as before aursu.14: no iss, parent hashed with ""
		legacy   bool // made directly, as by a server that kept the claims
		enabled  bool // Keycloak at the purge
		session  ipCreds
		key      madmin.Credentials
		keyMade  bool
		wantGone bool
	}
	subjects := []*subject{
		{sub: "kc-off", wantGone: true},
		{sub: "kc-here", enabled: true},
		{sub: "kc-gone2", extra: map[string]any{"ldapActualUser": "kc-here"}, wantGone: true},
		{sub: "bare-gone", noIss: true, wantGone: true},
		{sub: "bare-here", noIss: true, enabled: true},
		// A session from before the sign-in dropped ldapActualUser.
		{sub: "kc-gone3", extra: map[string]any{"ldapActualUser": "kc-here"}, legacy: true, wantGone: true},
	}
	signingKey, err := getTokenSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range subjects {
		kc.setUser(s.sub, true)
		if s.noIss || s.legacy {
			iss := kc.srv.URL
			if s.noIss {
				iss = ""
			}
			parent := openIDParentHash(s.sub, iss)
			claims := map[string]any{"sub": s.sub, "aud": "kc-client", "policy": "purge-low", expClaim: UTCNow().Add(time.Hour).Unix()}
			if iss != "" {
				claims["iss"] = iss
			}
			for k, v := range s.extra {
				claims[k] = v
			}
			cred, err := auth.GetNewCredentialsWithMetadata(claims, signingKey)
			if err != nil {
				t.Fatal(err)
			}
			cred.ParentUser = parent
			if _, err := globalIAMSys.SetTempUser(ctx, cred.AccessKey, cred, "purge-low"); err != nil {
				t.Fatal(err)
			}
			s.session = ipCreds{ak: cred.AccessKey, sk: cred.SecretKey, token: cred.SessionToken}
			keyClaims := maps.Clone(claims)
			delete(keyClaims, expClaim)
			k, _, err := globalIAMSys.NewServiceAccount(ctx, parent, nil, newServiceAccountOpts{claims: keyClaims})
			if err != nil {
				t.Fatal(err)
			}
			s.key, s.keyMade = madmin.Credentials{AccessKey: k.AccessKey, SecretKey: k.SecretKey}, true
			continue
		}
		claims := map[string]any{"sub": s.sub, "aud": "kc-client", "policy": "purge-low"}
		for k, v := range s.extra {
			claims[k] = v
		}
		code, body, cr, ok := e.stsForm(url.Values{"Action": {"AssumeRoleWithWebIdentity"}, "WebIdentityToken": {kc.token(claims)}})
		if !ok {
			t.Fatalf("%s: sign-in: %d %s", s.sub, code, body)
		}
		s.session = cr
		if _, ok := s.extra["ldapActualUser"]; ok {
			sessionClaims, err := getClaimsFromTokenWithSecret(cr.token, signingKey)
			if err != nil {
				t.Fatal(err)
			}
			if _, kept := sessionClaims.Lookup("ldapActualUser"); kept {
				t.Errorf("%s: the session keeps the ID token's ldapActualUser claim", s.sub)
			}
		}
		k, err := e.s.getAdminClient(e.c, cr.ak, cr.sk, cr.token).AddServiceAccount(ctx, madmin.AddServiceAccountReq{})
		if err != nil {
			t.Fatalf("%s: access key: %v", s.sub, err)
		}
		s.key, s.keyMade = k, true
	}

	for _, s := range subjects {
		if !s.enabled {
			kc.setUser(s.sub, false)
		}
	}
	kc.mu.Lock()
	kc.lookups = nil
	kc.mu.Unlock()
	globalIAMSys.purgeExpiredCredentialsForExternalSSO(ctx)
	kc.mu.Lock()
	asked := append([]string(nil), kc.lookups...)
	kc.mu.Unlock()
	for _, sub := range []string{"kc-gone2", "kc-gone3"} {
		if !slices.Contains(asked, sub) {
			t.Errorf("the purge did not ask about %s, whose token named ldapActualUser=kc-here: asked %v", sub, asked)
		}
	}

	get := func(ak, sk, token string) int {
		code, _, _ := e.do(ipReq{method: "GET", path: "/purge/pub/hello.txt", accessKey: ak, secretKey: sk, sessionToken: token})
		return code
	}
	for _, s := range subjects {
		for what, code := range map[string]int{
			"session":    get(s.session.ak, s.session.sk, s.session.token),
			"access key": get(s.key.AccessKey, s.key.SecretKey, ""),
		} {
			if works := code/100 == 2; works == s.wantGone {
				t.Errorf("%s (Keycloak enabled=%t): %s answers %d after the purge, want it gone=%t", s.sub, s.enabled, what, code, s.wantGone)
			}
		}
	}
}

// An OpenID sign-in without DurationSeconds is checked against the lifetime
// it gets, the token's: a Deny on sts:DurationSeconds > 3600 refuses a token
// valid 12 hours (fork note 232).
func TestAssumeRoleWithWebIdentityDurationOmitted(t *testing.T) {
	e, kc, done := openIDPurgeEnv(t)
	defer done()

	for _, c := range []struct {
		name     string
		duration string
		wantOK   bool
	}{
		{"omitted, token valid 12 h", "", false},
		{"7200", "7200", false},
		{"900 (control)", "900", true},
	} {
		claims := map[string]any{"sub": "dur-user", "aud": "kc-client", "policy": "purge-low", "exp": time.Now().Add(12 * time.Hour).Unix()}
		form := url.Values{"Action": {"AssumeRoleWithWebIdentity"}, "WebIdentityToken": {kc.token(claims)}}
		if c.duration != "" {
			form.Set("DurationSeconds", c.duration)
		}
		code, body, _, ok := e.stsForm(form)
		if ok != c.wantOK {
			t.Errorf("DurationSeconds %s: issued %t (%d %s), want %t", c.name, ok, code, body, c.wantOK)
		}
	}
}

// An internal user's groups are aws:groups condition values, also for its
// access keys, and follow its membership (fork note 232).
func TestAWSGroupsOfInternalUser(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)
	ctx := t.Context()
	e := &ipEnv{s: suite, c: c, t: t}

	if err := suite.client.MakeBucket(ctx, "groups", minio.MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	e.policy(ctx, "groups-put", `{"Version":"2012-10-17","Statement":[`+
		`{"Effect":"Allow","Action":["s3:PutObject"],"Resource":["arn:aws:s3:::groups/*"]},`+
		`{"Effect":"Allow","Action":["admin:CreateServiceAccount"]},`+
		`{"Effect":"Deny","Action":"s3:PutObject","Resource":"arn:aws:s3:::groups/*","Condition":{"ForAnyValue:StringEquals":{"aws:groups":["blocked"]}}}]}`)
	e.user(ctx, "inblocked", "inblocked-secret-123", "groups-put", "")
	e.user(ctx, "outside", "outside-secret-123", "groups-put", "")
	if err := suite.adm.UpdateGroupMembers(ctx, madmin.GroupAddRemove{Group: "blocked", Members: []string{"inblocked"}}); err != nil {
		t.Fatal(err)
	}
	key, err := suite.getAdminClient(c, "inblocked", "inblocked-secret-123", "").AddServiceAccount(ctx, madmin.AddServiceAccountReq{})
	if err != nil {
		t.Fatal(err)
	}

	n := 0
	put := func(ak, sk string) int {
		n++
		code, _, _ := e.do(ipReq{method: "PUT", path: "/groups/obj-" + strconv.Itoa(n), body: []byte("x"), accessKey: ak, secretKey: sk})
		return code
	}
	if code := put("inblocked", "inblocked-secret-123"); code != 403 {
		t.Errorf("member of blocked: PUT %d, want 403", code)
	}
	if code := put(key.AccessKey, key.SecretKey); code != 403 {
		t.Errorf("access key of a member of blocked: PUT %d, want 403", code)
	}
	if code := put("outside", "outside-secret-123"); code/100 != 2 {
		t.Errorf("not a member (control): PUT %d, want success", code)
	}
	// A policy variable takes the first value: the order is stable.
	for _, g := range []string{"team-e", "team-c", "team-a", "team-d", "team-b"} {
		if err := suite.adm.UpdateGroupMembers(ctx, madmin.GroupAddRemove{Group: g, Members: []string{"inblocked"}}); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := globalIAMSys.policyConditionGroups("inblocked"), []string{"blocked", "team-a", "team-b", "team-c", "team-d", "team-e"}; !slices.Equal(got, want) {
		t.Errorf("groups of inblocked: %v, want %v", got, want)
	}
	if err := suite.adm.UpdateGroupMembers(ctx, madmin.GroupAddRemove{Group: "blocked", Members: []string{"inblocked"}, IsRemove: true}); err != nil {
		t.Fatal(err)
	}
	if code := put("inblocked", "inblocked-secret-123"); code/100 != 2 {
		t.Errorf("removed from blocked: PUT %d, want success", code)
	}
}
