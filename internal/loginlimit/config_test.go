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

package loginlimit

import (
	"strings"
	"testing"
	"time"
)

// values returns a value function over the defaults, with overrides.
func values(overrides map[string]string) func(string) string {
	return func(key string) string {
		if v, ok := overrides[key]; ok {
			return v
		}
		return DefaultKVS.Get(key)
	}
}

func TestParseDefaults(t *testing.T) {
	got, err := Parse(values(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := Limits{
		Backoff: time.Second, BackoffFactor: 2, MaxFailures: 10, Lockout: 15 * time.Minute,
		MaxAccountsPerAddress: 10, AddressLockout: 15 * time.Minute,
		MaxFailuresPerAccount: 100, AccountWindow: 15 * time.Minute,
	}
	if got != want {
		t.Fatalf("defaults parse to %+v, want %+v", got, want)
	}
}

func TestParseOff(t *testing.T) {
	got, err := Parse(values(map[string]string{
		KeyMaxFailures: "0", KeyMaxAccountsPerAddress: "0", KeyMaxFailuresPerAccount: "0",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if New(got).anyLimit() {
		t.Fatalf("limits %+v are not off", got)
	}
}

func TestParseInvalid(t *testing.T) {
	for key, value := range map[string]string{
		KeyBackoff:               "-1s",
		KeyBackoffFactor:         "0.5",
		KeyMaxFailures:           "-1",
		KeyLockout:               "ten minutes",
		KeyMaxAccountsPerAddress: "1.5",
		KeyAddressLockout:        "",
		KeyMaxFailuresPerAccount: "x",
		KeyAccountWindow:         "-15m",
	} {
		_, err := Parse(values(map[string]string{key: value}))
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s=%q: error %v, want one naming the key", key, value, err)
		}
	}
	// strconv.ParseFloat accepts these without an error.
	for _, value := range []string{"+Inf", "-Inf", "NaN", "nan"} {
		if _, err := Parse(values(map[string]string{KeyBackoffFactor: value})); err == nil {
			t.Errorf("%s=%s accepted", KeyBackoffFactor, value)
		}
	}
}

// Every key has a default and help, in the same order.
func TestKeysDefaultsAndHelp(t *testing.T) {
	if len(DefaultKVS) != len(Help) {
		t.Fatalf("%d defaults, %d help entries", len(DefaultKVS), len(Help))
	}
	for i, kv := range DefaultKVS {
		if Help[i].Key != kv.Key {
			t.Errorf("entry %d: default %s, help %s", i, kv.Key, Help[i].Key)
		}
		if !strings.Contains(Help[i].Description, "(default: '"+kv.Value+"')") {
			t.Errorf("help for %s does not show its default %q", kv.Key, kv.Value)
		}
	}
}
