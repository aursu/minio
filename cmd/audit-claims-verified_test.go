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
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3/logger/audit"
	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/logger"
	targethttp "github.com/minio/minio/internal/logger/target/http"
	xnet "github.com/minio/pkg/v3/net"
)

// TestAuditClaimsVerified: an audit entry records the claims of the session
// token authentication verified, not of any token the request carries: an
// expiring service account, which ignores the request's token, sending
// another user's STS token is audited without that user's claims (fork
// note 213).
func TestAuditClaimsVerified(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testAuditClaimsVerified})
}

func testAuditClaimsVerified(obj ObjectLayer, instanceType, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	entries := make(chan audit.Entry, 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var e audit.Entry
		if json.NewDecoder(r.Body).Decode(&e) == nil {
			select {
			case entries <- e:
			default:
			}
		}
	}))
	defer srv.Close()
	endpoint, err := xnet.ParseHTTPURL(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if errs := logger.UpdateAuditWebhooks(t.Context(), map[string]targethttp.Config{"claims": {
		Enabled: true, Name: "claims", Endpoint: endpoint, QueueSize: 64, BatchSize: 1,
		Transport: http.DefaultTransport, HTTPTimeout: 5 * time.Second,
		LogOnceIf: func(context.Context, error, string, ...any) {},
	}}); len(errs) > 0 {
		t.Fatal(errs)
	}
	defer logger.UpdateAuditWebhooks(context.Background(), nil)

	rw := fmt.Sprintf(`{"Version":"2012-10-17","Statement":[
		{"Effect":"Allow","Action":["s3:*"],"Resource":["arn:aws:s3:::%[1]s","arn:aws:s3:::%[1]s/*"]}]}`, bucket)
	u1 := fanOutTestUserPolicy(t, rw)
	u2 := fanOutTestUserPolicy(t, rw)

	secret, err := getTokenSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	sts, err := auth.GetNewCredentialsWithMetadata(map[string]any{
		expClaim: UTCNow().Add(time.Hour).Unix(), parentClaim: u2.AccessKey,
	}, secret)
	if err != nil {
		t.Fatal(err)
	}
	sts.ParentUser = u2.AccessKey
	if _, err = globalIAMSys.SetTempUser(t.Context(), sts.AccessKey, sts, ""); err != nil {
		t.Fatal(err)
	}
	expiry := UTCNow().Add(time.Hour)
	svc, _, err := globalIAMSys.NewServiceAccount(t.Context(), u1.AccessKey, nil, newServiceAccountOpts{expiration: &expiry})
	if err != nil {
		t.Fatal(err)
	}

	list := getListObjectsV2URL("", bucket, "", "", "", "", "")
	for _, c := range []struct {
		name       string
		cred       auth.Credentials
		secret     string
		token      string
		code       int
		wantAccess string // the accessKey claim recorded, "" for no claims
	}{
		{"service account with another user's STS token", svc, svc.SecretKey, sts.SessionToken, http.StatusOK, ""},
		{"service account", svc, svc.SecretKey, "", http.StatusOK, ""},
		{"STS credential", sts, sts.SecretKey, sts.SessionToken, http.StatusOK, sts.AccessKey},
		{"STS credential, wrong secret", sts, "wrong" + sts.SecretKey, sts.SessionToken, http.StatusForbidden, ""},
	} {
		headers := map[string]string{}
		if c.token != "" {
			headers["X-Amz-Security-Token"] = c.token
		}
		req, err := newTestSignedRequestV4(http.MethodGet, list, 0, nil, c.cred.AccessKey, c.secret, headers)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != c.code {
			t.Errorf("%s: %s: HTTP %d, want %d", instanceType, c.name, rec.Code, c.code)
			continue
		}
		id := rec.Header().Get("X-Amz-Request-Id")
		var entry *audit.Entry
		for entry == nil {
			select {
			case e := <-entries:
				if e.RequestID == id {
					entry = &e
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("%s: %s: no audit entry for request %s", instanceType, c.name, id)
			}
		}
		got, _ := entry.ReqClaims["accessKey"].(string)
		if got != c.wantAccess || (c.wantAccess == "" && len(entry.ReqClaims) > 0) {
			t.Errorf("%s: %s: audited claims %v, want accessKey %q", instanceType, c.name, entry.ReqClaims, c.wantAccess)
		}
	}
}
