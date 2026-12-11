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
	"encoding/json"
	"testing"

	"github.com/minio/minio/internal/config"
	"github.com/minio/minio/internal/config/identity/openid"
)

// TestStoredConfigOmitsEmptyOpenIDIssuer checks that the configuration
// written to disk carries no empty issuer key, so that a server of an
// earlier release, which does not know the key, still accepts it.
func TestStoredConfigOmitsEmptyOpenIDIssuer(t *testing.T) {
	// The key set of a server that predates the issuer setting.
	var oldKeys config.KVS
	for _, kv := range openid.DefaultKVS {
		if kv.Key != openid.Issuer {
			oldKeys = append(oldKeys, kv)
		}
	}

	live := newServerConfig()
	if _, err := live.SetKVS("identity_openid:second config_url=http://idp.example/.well-known/openid-configuration client_id=c client_secret=s", config.DefaultKVS); err != nil {
		t.Fatal(err)
	}
	if _, err := live.SetKVS("identity_openid:third config_url=http://idp.example/.well-known/openid-configuration client_id=c client_secret=s issuer=https://idp.example", config.DefaultKVS); err != nil {
		t.Fatal(err)
	}
	if _, ok := live[config.IdentityOpenIDSubSys][config.Default].Lookup(openid.Issuer); !ok {
		t.Fatal("test premise: the default target should carry an empty issuer in memory")
	}

	data, err := json.Marshal(withoutEmptyOpenIDIssuer(live))
	if err != nil {
		t.Fatal(err)
	}
	var stored config.Config
	if err = json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}

	for _, tgt := range []string{config.Default, "second"} {
		kvs := stored[config.IdentityOpenIDSubSys][tgt]
		if _, ok := kvs.Lookup(openid.Issuer); ok {
			t.Errorf("target %q: empty issuer stored", tgt)
		}
		if err = config.CheckValidKeys(config.IdentityOpenIDSubSys, kvs, oldKeys); err != nil {
			t.Errorf("target %q: refused by an earlier release: %v", tgt, err)
		}
	}
	if got := stored[config.IdentityOpenIDSubSys]["third"].Get(openid.Issuer); got != "https://idp.example" {
		t.Errorf("configured issuer stored as %q", got)
	}
	if _, ok := live[config.IdentityOpenIDSubSys][config.Default].Lookup(openid.Issuer); !ok {
		t.Error("the live configuration was changed")
	}
}

// TestClearedOpenIDIssuerIsNotStored checks the step before a rollback to
// a release without the issuer setting: setting issuer to an empty value
// leaves no issuer key in the stored configuration.
func TestClearedOpenIDIssuerIsNotStored(t *testing.T) {
	var oldKeys config.KVS
	for _, kv := range openid.DefaultKVS {
		if kv.Key != openid.Issuer {
			oldKeys = append(oldKeys, kv)
		}
	}

	cfg := newServerConfig()
	if _, err := cfg.SetKVS("identity_openid config_url=http://idp.example/.well-known/openid-configuration client_id=c client_secret=s issuer=https://idp.example", config.DefaultKVS); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.SetKVS("identity_openid issuer=", config.DefaultKVS); err != nil {
		t.Fatal(err)
	}

	stored := withoutEmptyOpenIDIssuer(cfg)
	kvs := stored[config.IdentityOpenIDSubSys][config.Default]
	if _, ok := kvs.Lookup(openid.Issuer); ok {
		t.Fatal("cleared issuer still stored")
	}
	if err := config.CheckValidKeys(config.IdentityOpenIDSubSys, kvs, oldKeys); err != nil {
		t.Fatalf("refused by an earlier release: %v", err)
	}
}
