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

package openid

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/minio/minio/internal/config"
)

// lookupRolesTestConfig returns an OpenID configuration of the given targets,
// each a client ID and settings on top of the defaults, all with configURL.
func lookupRolesTestConfig(configURL string, targets map[string]map[string]string) config.Config {
	cfg := config.New()
	cfg[config.IdentityOpenIDSubSys] = map[string]config.KVS{}
	for name, settings := range targets {
		kvs := slices.Clone(DefaultKVS)
		kvs.Set(ConfigURL, configURL)
		for k, v := range settings {
			kvs.Set(k, v)
		}
		cfg[config.IdentityOpenIDSubSys][name] = kvs
	}
	return cfg
}

// LookupRoles reads from the configuration alone the role ARNs and policies
// and the policy claim name LookupConfig makes with the provider (fork notes
// 115, 120), and still when the provider is down.
func TestLookupRoles(t *testing.T) {
	config.RegisterDefaultKVS(map[string]config.KVS{config.IdentityOpenIDSubSys: DefaultKVS})

	jwks := initJWKSServer()
	defer jwks.Close()
	discovery := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"issuer":"http://issuer.test","jwks_uri":%q,"scopes_supported":["openid"]}`, jwks.URL)
	}))
	configURL := discovery.URL + "/.well-known/openid-configuration"

	cfg := lookupRolesTestConfig(configURL, map[string]map[string]string{
		config.Default: {ClientID: "claim-client", ClaimName: "groups", ClaimPrefix: "minio-"},
		"ro":           {ClientID: "ro-client", RolePolicy: "readonly"},
		"rw":           {ClientID: "rw-client", RolePolicy: "readwrite"},
		"off":          {ClientID: "off-client", RolePolicy: "consoleAdmin", config.Enable: config.EnableOff},
	})
	before := cfg.Clone()

	full, err := LookupConfig(cfg.Clone(), http.DefaultTransport, func(rc io.ReadCloser) { rc.Close() }, "us-east-1")
	if err != nil {
		t.Fatalf("LookupConfig with the provider up: %v", err)
	}
	wantRoles, wantClaim := full.GetRoleInfo(), full.GetIAMPolicyClaimName()
	if len(wantRoles) != 2 || wantClaim != "minio-groups" {
		t.Fatalf("LookupConfig: roles %v, claim name %q; want 2 roles and minio-groups", wantRoles, wantClaim)
	}

	roles, claim, err := LookupRoles(cfg, "us-east-1")
	if err != nil || !maps.Equal(roles, wantRoles) || claim != wantClaim {
		t.Fatalf("provider up: LookupRoles = %v, %q, %v; want %v, %q", roles, claim, err, wantRoles, wantClaim)
	}

	discovery.Close()
	jwks.Close()
	if _, err = LookupConfig(cfg.Clone(), http.DefaultTransport, func(rc io.ReadCloser) { rc.Close() }, "us-east-1"); err == nil {
		t.Fatal("LookupConfig succeeded with the provider down")
	}
	roles, claim, err = LookupRoles(cfg, "us-east-1")
	if err != nil || !maps.Equal(roles, wantRoles) || claim != wantClaim {
		t.Fatalf("provider down: LookupRoles = %v, %q, %v; want %v, %q", roles, claim, err, wantRoles, wantClaim)
	}
	if !reflect.DeepEqual(cfg, before) {
		t.Fatal("LookupRoles changed the configuration")
	}

	// A target that still holds the removed jwks_url key: LookupConfig
	// deletes it before its key check, and so does LookupRoles, on a copy
	// (fork note 122).
	legacy := lookupRolesTestConfig(configURL, map[string]map[string]string{
		"rw": {ClientID: "rw-client", RolePolicy: "readwrite"},
	})
	legacy[config.IdentityOpenIDSubSys]["rw"] = append(legacy[config.IdentityOpenIDSubSys]["rw"],
		config.KV{Key: JwksURL, Value: "https://legacy.example/jwks"})
	legacyBefore := legacy.Clone()
	if roles, _, err := LookupRoles(legacy, "us-east-1"); err != nil || len(roles) != 1 {
		t.Errorf("with jwks_url: LookupRoles = %v, %v; want 1 role", roles, err)
	}
	if !reflect.DeepEqual(legacy, legacyBefore) {
		t.Error("with jwks_url: LookupRoles changed the configuration")
	}

	// The configuration errors LookupConfig refuses without asking the
	// provider are refused here too.
	for name, targets := range map[string]map[string]map[string]string{
		"client ID twice": {
			"a": {ClientID: "same", RolePolicy: "readonly"},
			"b": {ClientID: "same", RolePolicy: "readwrite"},
		},
		"role policy and claim name": {
			"a": {ClientID: "a", RolePolicy: "readonly", ClaimName: "groups"},
		},
		"two claim providers": {
			"a": {ClientID: "a"},
			"b": {ClientID: "b"},
		},
		"no client ID with a role policy": {
			"a": {RolePolicy: "readonly"},
		},
	} {
		if roles, claim, err := LookupRoles(lookupRolesTestConfig(configURL, targets), "us-east-1"); err == nil {
			t.Errorf("%s: LookupRoles = %v, %q, no error", name, roles, claim)
		}
	}
}

// An unknown vendor is named in the error, not keycloak (fork note 122).
func TestUnsupportedVendorMessage(t *testing.T) {
	kvs := config.KVS{}
	kvs.Set(Vendor, "okta")
	p := providerCfg{}
	err := p.initializeProvider(func(param string) string { return kvs.Get(param) }, http.DefaultTransport)
	if err == nil || err.Error() != "Unsupported vendor okta" {
		t.Fatalf("got %v, want Unsupported vendor okta", err)
	}
}
