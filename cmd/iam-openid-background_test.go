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
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/minio/internal/arn"
	"github.com/minio/minio/internal/config"
	"github.com/minio/pkg/v3/env"
	"github.com/minio/pkg/v3/policy"
)

// An OpenID provider that does not answer at start-up does not hold back
// the IAM sub-system (fork note 111): OpenID is retried in the background;
// until it answers, OpenID logins are not ready and a credential with a
// role ARN finds no role policy and is denied; once it answers, its role
// ARNs are served.
func TestOpenIDInitializedInBackground(t *testing.T) {
	var providerUp atomic.Bool
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !providerUp.Load() {
			http.Error(w, "provider down", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":"%s/auth","token_endpoint":"%s/token",`+
				`"userinfo_endpoint":"%s/userinfo","jwks_uri":"%s/jwks","scopes_supported":["openid"]}`,
				srv.URL, srv.URL, srv.URL, srv.URL, srv.URL)
		case "/jwks":
			fmt.Fprint(w, `{"keys":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// config.New shares the package's default KVS slices: copy before
	// changing, or every later test gets this OpenID configuration.
	cfg := newServerConfig()
	kvs := slices.Clone(cfg[config.IdentityOpenIDSubSys][config.Default])
	kvs.Set("config_url", srv.URL+"/.well-known/openid-configuration")
	kvs.Set("client_id", "fork-note-110")
	kvs.Set("role_policy", "readwrite")
	cfg[config.IdentityOpenIDSubSys][config.Default] = kvs

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	sys := &IAMSys{}
	if sys.loadOpenID(ctx, cfg) {
		t.Fatal("OpenID initialized while its provider is down")
	}
	sys.openIDPending.Store(true)
	empty := map[arn.ARN]string{}
	sys.roles.Store(&empty)

	if !sys.OpenIDPending() {
		t.Fatal("OpenID not pending while its provider is down")
	}
	if sys.OpenIDConfig().Enabled {
		t.Fatal("OpenID enabled before it is initialized")
	}

	// The role ARN this configuration gets once OpenID is initialized:
	// the resource ID is a hash of the client ID (openid.LookupConfig).
	clientIDHash := sha1.Sum([]byte("fork-note-110"))
	roleArn, err := arn.NewIAMRoleARN(base64.RawURLEncoding.EncodeToString(clientIDHash[:]), globalSite.Region())
	if err != nil {
		t.Fatal(err)
	}
	args := policy.Args{
		Action:     policy.GetObjectAction,
		BucketName: "bucket",
		ObjectName: "object",
		Claims:     map[string]any{roleArnClaim: roleArn.String()},
	}
	if sys.IsAllowedSTS(args, "openid-parent") {
		t.Fatal("a role ARN credential is allowed before OpenID is initialized")
	}

	// Readers of the configuration and the roles while the background
	// initialization replaces them (run with -race).
	var readers sync.WaitGroup
	stop := make(chan struct{})
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = sys.OpenIDConfig().GetIAMPolicyClaimName()
				_ = maps.Clone(sys.roleMap())
				_ = sys.HasRolePolicy()
			}
		})
	}

	go sys.initOpenIDInBackground(ctx, cfg)
	time.Sleep(500 * time.Millisecond)
	if !sys.OpenIDPending() {
		t.Fatal("OpenID initialized while its provider is still down")
	}
	providerUp.Store(true)

	deadline := time.Now().Add(15 * time.Second)
	for sys.OpenIDPending() {
		if time.Now().After(deadline) {
			t.Fatal("OpenID not initialized 15 s after its provider came up")
		}
		time.Sleep(50 * time.Millisecond)
	}
	close(stop)
	readers.Wait()

	if !sys.OpenIDConfig().Enabled {
		t.Fatal("OpenID initialized but not enabled")
	}
	if got := sys.roleMap()[roleArn]; got != "readwrite" {
		t.Fatalf("role %s: policy %q, want %q", roleArn, got, "readwrite")
	}
	if !sys.HasRolePolicy() {
		t.Fatal("no role policy after OpenID is initialized")
	}

	if v := config.DefaultKVS[config.IdentityOpenIDSubSys].Get("config_url"); v != "" {
		t.Fatalf("the default OpenID configuration was changed: config_url %q", v)
	}
}

// IAMSys.Init with an OpenID provider that never answers (fork note 114).
// OpenID is retried in the background while the server serves: the retries
// must not write the server configuration that admin requests read and
// copy (run with -race), and an STS request with a role ARN must be asked
// to retry, as one without is, not refused for a role ARN not known yet.
func TestIAMInitWithOpenIDProviderDown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "provider down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	objLayer, fsDir, err := prepareFS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(fsDir)
	if err = newTestConfig(globalMinioDefaultRegion, objLayer); err != nil {
		t.Fatal(err)
	}
	initAllSubsystems(ctx)
	initConfigSubsystem(ctx, objLayer)

	// config.New shares the package's default KVS slices: copy before
	// changing, and put the previous slice back for the later tests.
	globalServerConfigMu.Lock()
	previous := globalServerConfig[config.IdentityOpenIDSubSys][config.Default]
	kvs := slices.Clone(previous)
	kvs.Set("config_url", srv.URL+"/.well-known/openid-configuration")
	kvs.Set("client_id", "fork-note-114")
	kvs.Set("role_policy", "readwrite")
	globalServerConfig[config.IdentityOpenIDSubSys][config.Default] = kvs
	globalServerConfigMu.Unlock()
	defer func() {
		globalServerConfigMu.Lock()
		globalServerConfig[config.IdentityOpenIDSubSys][config.Default] = previous
		globalServerConfigMu.Unlock()
	}()

	// Readers of the server configuration, as `mc admin idp openid ls`
	// and every other caller of globalServerConfig.Clone.
	var readers sync.WaitGroup
	stop := make(chan struct{})
	for range 2 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				globalServerConfigMu.RLock()
				_ = globalServerConfig.Clone()
				globalServerConfigMu.RUnlock()
			}
		})
	}

	globalIAMSys.Init(ctx, objLayer, globalEtcdClient, 2*time.Second)
	if !globalIAMSys.OpenIDPending() {
		t.Fatal("OpenID not pending while its provider is down")
	}
	// Two background retries at least: each waits up to 3 s.
	time.Sleep(6500 * time.Millisecond)
	close(stop)
	readers.Wait()

	for _, c := range []struct {
		name    string
		roleArn string
	}{
		{"without a role ARN", ""},
		{"with a role ARN", "arn:minio:iam:::role/fork-note-114"},
	} {
		form := url.Values{
			"Action":           {webIdentity},
			"Version":          {stsAPIVersion},
			"WebIdentityToken": {"not-a-token"},
		}
		if c.roleArn != "" {
			form.Set(stsRoleArn, c.roleArn)
		}
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		(&stsAPIHandlers{}).AssumeRoleWithSSO(rec, req)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "STSIAMNotInitialized") {
			t.Errorf("STS %s while OpenID is pending: got %d %s, want 503 STSIAMNotInitialized", c.name, rec.Code, rec.Body.String())
		}
	}
}

// Credentials issued through OpenID before a restart are authorized while
// the provider is down: the role ARNs (fork note 115) and the policy claim
// name (note 120) are read from the configuration alone. New logins still
// wait.
func TestIAMInitOpenIDDownIssuedCredentials(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "provider down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	objLayer, fsDir, err := prepareFS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(fsDir)
	if err = newTestConfig(globalMinioDefaultRegion, objLayer); err != nil {
		t.Fatal(err)
	}
	initAllSubsystems(ctx)
	initConfigSubsystem(ctx, objLayer)

	// Two providers: one with a role policy, one (the default target) that
	// takes the policy from the "groups" claim. config.New shares the
	// package's default KVS slices: copy before changing, and put the
	// configuration back for the later tests.
	configURL := srv.URL + "/.well-known/openid-configuration"
	globalServerConfigMu.Lock()
	previous := globalServerConfig[config.IdentityOpenIDSubSys]
	claimKVS := slices.Clone(previous[config.Default])
	claimKVS.Set("config_url", configURL)
	claimKVS.Set("client_id", "fork-note-115-claim")
	claimKVS.Set("claim_name", "groups")
	roleKVS := slices.Clone(previous[config.Default])
	roleKVS.Set("config_url", configURL)
	roleKVS.Set("client_id", "fork-note-115")
	roleKVS.Set("role_policy", "readwrite")
	globalServerConfig[config.IdentityOpenIDSubSys] = map[string]config.KVS{
		config.Default: claimKVS,
		"rw":           roleKVS,
	}
	globalServerConfigMu.Unlock()
	defer func() {
		globalServerConfigMu.Lock()
		globalServerConfig[config.IdentityOpenIDSubSys] = previous
		globalServerConfigMu.Unlock()
	}()

	globalIAMSys.Init(ctx, objLayer, globalEtcdClient, 2*time.Second)
	if !globalIAMSys.OpenIDPending() {
		t.Fatal("OpenID not pending while its provider is down")
	}

	clientIDHash := sha1.Sum([]byte("fork-note-115"))
	roleArn, err := arn.NewIAMRoleARN(base64.RawURLEncoding.EncodeToString(clientIDHash[:]), globalSite.Region())
	if err != nil {
		t.Fatal(err)
	}
	args := func(claims map[string]any) policy.Args {
		return policy.Args{
			Action:     policy.GetObjectAction,
			BucketName: "bucket",
			ObjectName: "object",
			Claims:     claims,
		}
	}
	for _, c := range []struct {
		name    string
		allowed bool
		check   func() bool
	}{
		{"STS credential with the role ARN", true, func() bool {
			return globalIAMSys.IsAllowedSTS(args(map[string]any{roleArnClaim: roleArn.String()}), "openid-role-user")
		}},
		{"service account of a role ARN parent", true, func() bool {
			return globalIAMSys.IsAllowedServiceAccount(args(map[string]any{
				parentClaim:            "openid-role-user",
				roleArnClaim:           roleArn.String(),
				iamPolicyClaimNameSA(): inheritedPolicyType,
			}), "openid-role-user")
		}},
		// A claim-based parent without a policy mapping: on the etcd IAM
		// store the mapping expires with the STS session that stored it,
		// and its service accounts fall back to the claim (fork note 120).
		{"STS credential with the policy claim, parent without a mapping", true, func() bool {
			return globalIAMSys.IsAllowedSTS(args(map[string]any{"groups": "readwrite"}), "openid-claim-user")
		}},
		{"service account of a claim parent without a mapping", true, func() bool {
			return globalIAMSys.IsAllowedServiceAccount(args(map[string]any{
				parentClaim:            "openid-claim-user",
				"groups":               "readwrite",
				iamPolicyClaimNameSA(): inheritedPolicyType,
			}), "openid-claim-user")
		}},
		{"STS credential with another claim", false, func() bool {
			return globalIAMSys.IsAllowedSTS(args(map[string]any{"policy": "readwrite"}), "openid-claim-user")
		}},
		{"STS credential with an unknown role ARN", false, func() bool {
			return globalIAMSys.IsAllowedSTS(args(map[string]any{roleArnClaim: "arn:minio:iam:::role/unknown"}), "openid-role-user")
		}},
	} {
		if got := c.check(); got != c.allowed {
			t.Errorf("%s while OpenID is pending: allowed %v, want %v", c.name, got, c.allowed)
		}
	}

	// A new login still waits for the provider.
	form := url.Values{
		"Action":           {webIdentity},
		"Version":          {stsAPIVersion},
		"WebIdentityToken": {"not-a-token"},
		stsRoleArn:         {roleArn.String()},
	}
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	(&stsAPIHandlers{}).AssumeRoleWithSSO(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "STSIAMNotInitialized") {
		t.Errorf("STS login while OpenID is pending: got %d %s, want 503 STSIAMNotInitialized", rec.Code, rec.Body.String())
	}
}

// OpenID configured by environment variables, provider down: a config
// validation switches the environment off for the whole process
// (validateConfig, env.SetEnvOff). A background retry inside that window
// must not take the empty environment for an OpenID without providers and
// stop; once the provider answers, OpenID has its provider (fork note 121).
func TestIAMInitOpenIDEnvOffWhilePending(t *testing.T) {
	var providerUp atomic.Bool
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !providerUp.Load() {
			http.Error(w, "provider down", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":"%s/auth","token_endpoint":"%s/token",`+
				`"userinfo_endpoint":"%s/userinfo","jwks_uri":"%s/jwks","scopes_supported":["openid"]}`,
				srv.URL, srv.URL, srv.URL, srv.URL, srv.URL)
		case "/jwks":
			fmt.Fprint(w, `{"keys":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("MINIO_IDENTITY_OPENID_CONFIG_URL", srv.URL+"/.well-known/openid-configuration")
	t.Setenv("MINIO_IDENTITY_OPENID_CLIENT_ID", "fork-note-121")
	t.Setenv("MINIO_IDENTITY_OPENID_ROLE_POLICY", "readwrite")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	objLayer, fsDir, err := prepareFS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(fsDir)
	if err = newTestConfig(globalMinioDefaultRegion, objLayer); err != nil {
		t.Fatal(err)
	}
	initAllSubsystems(ctx)
	initConfigSubsystem(ctx, objLayer)

	globalIAMSys.Init(ctx, objLayer, globalEtcdClient, 2*time.Second)
	if !globalIAMSys.OpenIDPending() {
		t.Fatal("OpenID not pending while its provider is down")
	}

	// A validation's window, longer than one retry period (up to 3 s).
	unlock := env.LockSetEnv()
	env.SetEnvOff()
	time.Sleep(3500 * time.Millisecond)
	env.SetEnvOn()
	unlock()

	if !globalIAMSys.OpenIDPending() {
		t.Fatalf("OpenID no longer pending after the environment was off, with %d providers", len(globalIAMSys.OpenIDConfig().ProviderCfgs))
	}

	providerUp.Store(true)
	deadline := time.Now().Add(15 * time.Second)
	for globalIAMSys.OpenIDPending() {
		if time.Now().After(deadline) {
			t.Fatal("OpenID not initialized 15 s after its provider came up")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if n := len(globalIAMSys.OpenIDConfig().ProviderCfgs); n != 1 {
		t.Fatalf("OpenID initialized with %d providers, want 1", n)
	}
}
