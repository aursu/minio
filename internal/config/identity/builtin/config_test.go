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
