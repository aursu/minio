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

package api

import "testing"

// TestLookupConfigODirect: odirect=off and disable_odirect=on each turn
// O_DIRECT off (note 256), in any spelling of a boolean; a value that
// spells none keeps it on (note 265).
func TestLookupConfigODirect(t *testing.T) {
	clearAPIEnv(t)
	t.Setenv(EnvAPIODirect, "")
	t.Setenv(EnvAPIDisableODirect, "")
	for _, c := range []struct {
		name      string
		kvs       map[string]string
		env, want string
	}{
		{name: "default", want: "on"},
		{name: "odirect not stored", kvs: map[string]string{apiODirect: "-"}, want: "on"},
		{name: "odirect off", kvs: map[string]string{apiODirect: "off"}, want: "off"},
		{name: "disable_odirect on", kvs: map[string]string{apiDisableODirect: "on"}, want: "off"},
		{name: "both", kvs: map[string]string{apiODirect: "off", apiDisableODirect: "on"}, want: "off"},
		{name: "variable off", env: "off", want: "off"},
		{name: "variable on over config off", kvs: map[string]string{apiODirect: "off"}, env: "on", want: "on"},
		// Other spellings of a boolean (note 265).
		{name: "variable true", env: "true", want: "on"},
		{name: "variable 1", env: "1", want: "on"},
		{name: "variable ON", env: "ON", want: "on"},
		{name: "variable enabled", env: "enabled", want: "on"},
		{name: "odirect true", kvs: map[string]string{apiODirect: "true"}, want: "on"},
		{name: "variable false", env: "false", want: "off"},
		{name: "variable 0", env: "0", want: "off"},
		{name: "odirect disabled", kvs: map[string]string{apiODirect: "disabled"}, want: "off"},
		{name: "disable_odirect true", kvs: map[string]string{apiDisableODirect: "true"}, want: "off"},
		// A value that spells no boolean keeps O_DIRECT on.
		{name: "variable yes", env: "yes", want: "on"},
		{name: "disable_odirect yes", kvs: map[string]string{apiDisableODirect: "yes"}, want: "on"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.env != "" {
				t.Setenv(EnvAPIODirect, c.env)
			}
			kvs := apiKVS(c.kvs)
			if kvs.Get(apiODirect) == "-" {
				kvs.Delete(apiODirect)
			}
			cfg, err := LookupConfig(kvs)
			if err != nil {
				t.Fatal(err)
			}
			if got := map[bool]string{true: "on", false: "off"}[cfg.EnableODirect]; got != c.want {
				t.Errorf("O_DIRECT %s, want %s", got, c.want)
			}
		})
	}
}
