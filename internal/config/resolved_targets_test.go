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

package config_test

import (
	"slices"
	"testing"

	"github.com/minio/minio/internal/config"
	"github.com/minio/minio/internal/config/identity/openid"
	"github.com/minio/pkg/v3/env"
)

// ResolvedTargets gives the environment's values over the stored ones, for
// stored targets and for targets named only by the environment, and a
// configuration holding them resolves the same with the environment off
// (fork note 121).
func TestResolvedTargets(t *testing.T) {
	config.RegisterDefaultKVS(map[string]config.KVS{config.IdentityOpenIDSubSys: openid.DefaultKVS})

	stored := slices.Clone(openid.DefaultKVS)
	stored.Set(openid.ConfigURL, "https://stored.example/.well-known/openid-configuration")
	stored.Set(openid.ClientID, "stored-client")
	stored.Set(openid.RolePolicy, "consoleAdmin")
	cfg := config.New()
	cfg[config.IdentityOpenIDSubSys] = map[string]config.KVS{config.Default: stored}

	t.Setenv("MINIO_IDENTITY_OPENID_ROLE_POLICY", "readonly")
	t.Setenv("MINIO_IDENTITY_OPENID_CONFIG_URL_EXTRA", "https://extra.example/.well-known/openid-configuration")
	t.Setenv("MINIO_IDENTITY_OPENID_CLIENT_ID_EXTRA", "extra-client")

	resolved, err := cfg.ResolvedTargets(config.IdentityOpenIDSubSys)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]string{
		config.Default: {openid.RolePolicy: "readonly", openid.ClientID: "stored-client"},
		"EXTRA":        {openid.ClientID: "extra-client", openid.ConfigURL: "https://extra.example/.well-known/openid-configuration"},
	}
	check := func(when string, c config.Config) {
		t.Helper()
		for target, params := range want {
			for k, v := range params {
				if got, _, _ := c.ResolveConfigParam(config.IdentityOpenIDSubSys, target, k, false); got != v {
					t.Errorf("%s: %s %s = %q, want %q", when, target, k, got, v)
				}
			}
		}
	}

	withResolved := config.New()
	withResolved[config.IdentityOpenIDSubSys] = resolved
	check("environment on", withResolved)

	unlock := env.LockSetEnv()
	env.SetEnvOff()
	check("environment off", withResolved)
	// Without it the stored value shows through: another role policy.
	if got, _, _ := cfg.ResolveConfigParam(config.IdentityOpenIDSubSys, config.Default, openid.RolePolicy, false); got != "consoleAdmin" {
		t.Errorf("environment off, not resolved: role_policy = %q, want the stored consoleAdmin", got)
	}
	env.SetEnvOn()
	unlock()
}

// ResolvedTargets keeps a stored key that is not a parameter of the
// subsystem (a mistyped key, a comment), so that validation still refuses
// the first and the second is not lost, and refuses a subsystem whose
// parameters do not come from the environment (fork note 127).
func TestResolvedTargetsKeepsUnknownKeys(t *testing.T) {
	config.RegisterDefaultKVS(map[string]config.KVS{config.IdentityOpenIDSubSys: openid.DefaultKVS})

	stored := slices.Clone(openid.DefaultKVS)
	stored.Set(openid.ConfigURL, "https://stored.example/.well-known/openid-configuration")
	stored = append(stored, config.KV{Key: "unknown_key", Value: "readonly"}, config.KV{Key: config.Comment, Value: "the office IdP"})
	cfg := config.New()
	cfg[config.IdentityOpenIDSubSys] = map[string]config.KVS{config.Default: stored}

	resolved, err := cfg.ResolvedTargets(config.IdentityOpenIDSubSys)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := resolved[config.Default].Lookup("unknown_key"); !ok || v != "readonly" {
		t.Errorf("unknown_key = %q, %v; want the stored readonly", v, ok)
	}
	if v, ok := resolved[config.Default].Lookup(config.Comment); !ok || v != "the office IdP" {
		t.Errorf("comment = %q, %v; want the stored one", v, ok)
	}
	withResolved := config.New()
	withResolved[config.IdentityOpenIDSubSys] = resolved
	if err := withResolved.CheckValidKeys(config.IdentityOpenIDSubSys, nil); err == nil {
		t.Errorf("CheckValidKeys accepted the mistyped key unknown_key")
	}

	if _, err := cfg.ResolvedTargets(config.APISubSys); err == nil {
		t.Errorf("ResolvedTargets(%s): no error, want one (not resolvable)", config.APISubSys)
	}
}
