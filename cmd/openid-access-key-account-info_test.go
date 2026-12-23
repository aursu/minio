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
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	minio "github.com/minio/minio-go/v7"
)

// AccountInfo of an access key an OpenID session created shows the policy
// the key is authorized by: the user's latest login, not the claim of the
// session it came from (fork note 223).
func TestOpenIDAccessKeyAccountInfo(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	e := &ipEnv{s: suite, c: c, t: t}

	idp := newIPIDP(t, "kid-ai")
	defer idp.srv.Close()
	cfg := "identity_openid config_url=" + idp.srv.URL + "/.well-known/openid-configuration client_id=ai-client " +
		"client_secret=ai-client-secret scopes=openid redirect_uri=http://127.0.0.1:10000/oauth_callback claim_name=policy"
	if _, err := suite.adm.SetConfigKV(ctx, cfg); err != nil {
		c.Fatalf("openid config: %v", err)
	}
	suite.RestartIAMSuite(c)
	e.s = suite
	if err := suite.client.MakeBucket(ctx, "aidata", minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("make bucket: %v", err)
	}

	login := func(policyName string) ipCreds {
		tok := idp.token(map[string]any{"sub": "ai-user", "aud": "ai-client", "policy": policyName})
		code, body, cr, ok := e.stsForm(url.Values{"Action": {"AssumeRoleWithWebIdentity"}, "WebIdentityToken": {tok}})
		if !ok {
			c.Fatalf("login with %s: %d %s", policyName, code, ipCode(body))
		}
		return cr
	}
	s1 := login("readonly")
	key, err := suite.getAdminClient(c, s1.ak, s1.sk, s1.token).AddServiceAccount(ctx, madmin.AddServiceAccountReq{})
	if err != nil {
		c.Fatalf("access key from the readonly session: %v", err)
	}
	k := ipCreds{ak: key.AccessKey, sk: key.SecretKey}

	for _, latest := range []string{"readwrite", "readonly"} {
		login(latest)
		want := http.StatusForbidden
		if latest == "readwrite" {
			want = http.StatusOK
		}
		if code, _, _ := e.do(k.req(http.MethodPut, "/aidata/obj-"+latest, "", nil, []byte("x"))); code != want {
			t.Errorf("after a %s login: the access key's PUT %d, want %d", latest, code, want)
		}
		info, err := suite.getAdminClient(c, k.ak, k.sk, "").AccountInfo(ctx, madmin.AccountOpts{})
		if err != nil {
			t.Fatalf("after a %s login: account info: %v", latest, err)
		}
		if got := policyKind(string(info.Policy)); got != latest {
			t.Errorf("after a %s login: AccountInfo of the access key shows %s, want %s", latest, got, latest)
		}
	}
}
