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
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	minio "github.com/minio/minio-go/v7"
)

// TestOpenIDSessionOwnPolicy (fork note 196): an OpenID session keeps the
// policy it was issued with when the same user logs in again with another
// policy claim, wider or narrower, and the admin API shows that policy for
// it. Access keys created by a session, with or without an expiry, follow
// the user's latest login.
func TestOpenIDSessionOwnPolicy(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	e := &ipEnv{s: suite, c: c, t: t}

	idp := newIPIDP(t, "kid-s2")
	defer idp.srv.Close()
	cfg := "identity_openid config_url=" + idp.srv.URL + "/.well-known/openid-configuration client_id=s2-client " +
		"client_secret=s2-client-secret scopes=openid redirect_uri=http://127.0.0.1:10000/oauth_callback claim_name=policy"
	if _, err := suite.adm.SetConfigKV(ctx, cfg); err != nil {
		c.Fatalf("openid config: %v", err)
	}
	suite.RestartIAMSuite(c)
	e.s = suite
	if err := suite.client.MakeBucket(ctx, "s2data", minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("make bucket: %v", err)
	}

	login := func(policyName string) ipCreds {
		tok := idp.token(map[string]any{"sub": "s2-user", "aud": "s2-client", "policy": policyName})
		code, body, cr, ok := e.stsForm(url.Values{"Action": {"AssumeRoleWithWebIdentity"}, "WebIdentityToken": {tok}})
		if !ok {
			c.Fatalf("login with %s: %d %s", policyName, code, ipCode(body))
		}
		return cr
	}
	n := 0
	put := func(cr ipCreds) int {
		n++
		code, _, _ := e.do(cr.req(http.MethodPut, fmt.Sprintf("/s2data/obj-%d", n), "", nil, []byte("x")))
		return code
	}
	expect := func(what string, cr ipCreds, want int) {
		if got := put(cr); got != want {
			t.Errorf("%s: PUT %d, want %d", what, got, want)
		}
	}
	shown := func(what, accessKey, want string) {
		tmp, err := suite.adm.TemporaryAccountInfo(ctx, accessKey)
		if err != nil {
			t.Fatalf("%s: temporary account info: %v", what, err)
		}
		info, err := suite.adm.InfoAccessKey(ctx, accessKey)
		if err != nil {
			t.Fatalf("%s: info access key: %v", what, err)
		}
		for api, p := range map[string]string{"TemporaryAccountInfo": tmp.Policy, "InfoAccessKey": info.Policy} {
			if got := policyKind(p); got != want {
				t.Errorf("%s: %s shows %s, want %s", what, api, got, want)
			}
		}
	}

	s1 := login("readonly")
	expect("session 1 (readonly)", s1, http.StatusForbidden)
	adm1 := suite.getAdminClient(c, s1.ak, s1.sk, s1.token)
	k1resp, err := adm1.AddServiceAccount(ctx, madmin.AddServiceAccountReq{})
	if err != nil {
		c.Fatalf("access key from session 1: %v", err)
	}
	exp := time.Now().Add(time.Hour)
	k2resp, err := adm1.AddServiceAccount(ctx, madmin.AddServiceAccountReq{Expiration: &exp})
	if err != nil {
		c.Fatalf("expiring access key from session 1: %v", err)
	}
	k1 := ipCreds{ak: k1resp.AccessKey, sk: k1resp.SecretKey}
	k2 := ipCreds{ak: k2resp.AccessKey, sk: k2resp.SecretKey}
	expect("access key k1 before the second login", k1, http.StatusForbidden)
	expect("expiring access key k2 before the second login", k2, http.StatusForbidden)

	s2 := login("readwrite")
	expect("session 2 (readwrite)", s2, http.StatusOK)
	expect("session 1 (readonly) after a readwrite login", s1, http.StatusForbidden)
	expect("access key k1 after a readwrite login", k1, http.StatusOK)
	expect("expiring access key k2 after a readwrite login", k2, http.StatusOK)
	shown("session 1 after a readwrite login", s1.ak, "readonly")

	login("readonly")
	expect("session 2 (readwrite) after a readonly login", s2, http.StatusOK)
	expect("access key k1 after a readonly login", k1, http.StatusForbidden)
	shown("session 2 after a readonly login", s2.ak, "readwrite")
}

// policyKind tells the two canned policies of the test apart.
func policyKind(policyJSON string) string {
	if strings.Contains(policyJSON, `"s3:*"`) {
		return "readwrite"
	}
	return "readonly"
}
