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

package builtin

import (
	"strings"
	"testing"
	"time"

	"github.com/minio/minio/internal/config"
	"github.com/minio/minio/internal/loginlimit"
)

func init() {
	config.RegisterDefaultKVS(map[string]config.KVS{config.IdentityBuiltinSubSys: DefaultKVS})
}

// withKVS returns a server config whose identity_builtin holds kvs.
func withKVS(kvs ...config.KV) config.Config {
	s := config.New()
	s[config.IdentityBuiltinSubSys][config.Default] = config.KVS(kvs)
	return s
}

func lookup(t *testing.T, s config.Config) loginlimit.Limits {
	t.Helper()
	limits, err := Lookup(s)
	if err != nil {
		t.Fatal(err)
	}
	return limits
}

func TestLookupDefaults(t *testing.T) {
	want, err := loginlimit.Parse(loginlimit.DefaultKVS.Get)
	if err != nil {
		t.Fatal(err)
	}
	if got := lookup(t, config.New()); got != want {
		t.Fatalf("defaults: %+v, want %+v", got, want)
	}
	// An empty value has the default too.
	if got := lookup(t, withKVS(config.KV{Key: loginlimit.KeyMaxFailures, Value: ""})); got != want {
		t.Fatalf("empty value: %+v, want %+v", got, want)
	}
}

func TestLookupConfiguredAndEnv(t *testing.T) {
	s := withKVS(
		config.KV{Key: loginlimit.KeyMaxFailures, Value: "3"},
		config.KV{Key: loginlimit.KeyLockout, Value: "1h"},
		config.KV{Key: config.Comment, Value: "SOC policy"}, // valid in every subsystem
	)
	got := lookup(t, s)
	if got.MaxFailures != 3 || got.Lockout != time.Hour || got.Backoff != time.Second {
		t.Fatalf("configured: %+v", got)
	}

	// The environment wins over the config store.
	t.Setenv("MINIO_IDENTITY_BUILTIN_LOGIN_MAX_FAILURES", "5")
	if got = lookup(t, s); got.MaxFailures != 5 || got.Lockout != time.Hour {
		t.Fatalf("with the environment: %+v", got)
	}
}

func TestLookupInvalid(t *testing.T) {
	if _, err := Lookup(withKVS(config.KV{Key: "login_max_failure", Value: "3"})); err == nil {
		t.Error("an unknown key was accepted")
	}
	if _, err := Lookup(withKVS(config.KV{Key: loginlimit.KeyBackoff, Value: "soon"})); err == nil {
		t.Error("an invalid value was accepted")
	}
}

// An environment variable that overrides a key hides an unparsable stored
// value from Lookup; CheckStored still refuses it, so that it is never
// saved.
func TestCheckStoredUnderEnv(t *testing.T) {
	t.Setenv("MINIO_IDENTITY_BUILTIN_LOGIN_LOCKOUT", "15m")
	s := withKVS(config.KV{Key: loginlimit.KeyLockout, Value: "soon"})
	if _, err := Lookup(s); err != nil {
		t.Fatalf("Lookup with the environment: %v", err)
	}
	err := CheckStored(s[config.IdentityBuiltinSubSys][config.Default])
	if err == nil || !strings.Contains(err.Error(), loginlimit.KeyLockout) {
		t.Fatalf("CheckStored: error %v, want one naming %s", err, loginlimit.KeyLockout)
	}
	if err := CheckStored(config.New()[config.IdentityBuiltinSubSys][config.Default]); err != nil {
		t.Fatalf("CheckStored of the defaults: %v", err)
	}
}
