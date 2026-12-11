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

package config

import "testing"

// TestMergeFillsFromBuiltInDefaults checks that a key missing from a named
// target is filled with the built-in default, never with the value of the
// stored default target. Targets are visited in map order, so the merge
// runs many times.
func TestMergeFillsFromBuiltInDefaults(t *testing.T) {
	saved, had := DefaultKVS[IdentityOpenIDSubSys]
	defer func() {
		if had {
			DefaultKVS[IdentityOpenIDSubSys] = saved
		} else {
			delete(DefaultKVS, IdentityOpenIDSubSys)
		}
	}()
	DefaultKVS[IdentityOpenIDSubSys] = KVS{
		KV{Key: "config_url", Value: ""},
		KV{Key: "issuer", Value: "", HiddenIfEmpty: true},
	}

	for i := range 200 {
		stored := Config{
			IdentityOpenIDSubSys: {
				Default: KVS{
					KV{Key: "config_url", Value: "https://a.example/.well-known/openid-configuration"},
					KV{Key: "issuer", Value: "https://a.example"},
				},
				"second": KVS{
					KV{Key: "config_url", Value: "https://b.example/.well-known/openid-configuration"},
				},
				"third": KVS{
					KV{Key: "config_url", Value: "https://c.example/.well-known/openid-configuration"},
				},
			},
		}
		merged := stored.Merge()
		for _, tgt := range []string{"second", "third"} {
			v, ok := merged[IdentityOpenIDSubSys][tgt].Lookup("issuer")
			if !ok || v != "" {
				t.Fatalf("run %d: target %q issuer = %q (present %v), want the empty built-in default", i, tgt, v, ok)
			}
		}
		if got := merged[IdentityOpenIDSubSys][Default].Get("issuer"); got != "https://a.example" {
			t.Fatalf("run %d: default target issuer = %q", i, got)
		}
	}
}
