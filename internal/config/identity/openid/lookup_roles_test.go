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
// LookupConfig makes with the provider (fork note 115), and still when the
// provider is down.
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
	wantRoles := full.GetRoleInfo()
	if len(wantRoles) != 2 {
		t.Fatalf("LookupConfig: roles %v; want 2", wantRoles)
	}

	roles, err := LookupRoles(cfg, "us-east-1")
	if err != nil || !maps.Equal(roles, wantRoles) {
		t.Fatalf("provider up: LookupRoles = %v, %v; want %v", roles, err, wantRoles)
	}

	discovery.Close()
	jwks.Close()
	if _, err = LookupConfig(cfg.Clone(), http.DefaultTransport, func(rc io.ReadCloser) { rc.Close() }, "us-east-1"); err == nil {
		t.Fatal("LookupConfig succeeded with the provider down")
	}
	roles, err = LookupRoles(cfg, "us-east-1")
	if err != nil || !maps.Equal(roles, wantRoles) {
		t.Fatalf("provider down: LookupRoles = %v, %v; want %v", roles, err, wantRoles)
	}
	if !reflect.DeepEqual(cfg, before) {
		t.Fatal("LookupRoles changed the configuration")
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
		if roles, err := LookupRoles(lookupRolesTestConfig(configURL, targets), "us-east-1"); err == nil {
			t.Errorf("%s: LookupRoles = %v, no error", name, roles)
		}
	}
}
