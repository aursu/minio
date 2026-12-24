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

import (
	"slices"
	"testing"
)

// TestKVFieldsWholeKeys: a key is found only as a whole key, so "speed=" is
// not found inside "idle_speed=" nor "auth_token=" inside a value (note 255).
func TestKVFieldsWholeKeys(t *testing.T) {
	for _, c := range []struct {
		name  string
		input string
		keys  []string
		want  []string
	}{
		{"long key alone", "idle_speed=off", []string{"speed", "idle_speed"}, []string{"idle_speed=off"}},
		{"short key first", "speed=slow idle_speed=off", []string{"speed", "idle_speed"}, []string{"speed=slow", "idle_speed=off"}},
		{"long key first", "idle_speed=off speed=slow", []string{"speed", "idle_speed"}, []string{"idle_speed=off", "speed=slow"}},
		{"odirect pair", "disable_odirect=on odirect=off", []string{"odirect", "disable_odirect"}, []string{"disable_odirect=on", "odirect=off"}},
		{"key inside a value", "endpoint=http://h/?auth_token=x", []string{"endpoint", "auth_token"}, []string{"endpoint=http://h/?auth_token=x"}},
		{"after a tab", "endpoint=http://h\tauth_token=x", []string{"endpoint", "auth_token"}, []string{"endpoint=http://h", "auth_token=x"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := kvFields(c.input, c.keys); !slices.Equal(got, c.want) {
				t.Errorf("kvFields(%q) = %q, want %q", c.input, got, c.want)
			}
		})
	}
}

// TestSetKVSWholeKeys: "scanner idle_speed=off" sets idle_speed and leaves
// speed alone (note 255).
func TestSetKVSWholeKeys(t *testing.T) {
	defaults := map[string]KVS{
		ScannerSubSys: {
			KV{Key: "speed", Value: "default"},
			KV{Key: "idle_speed", Value: ""},
		},
	}
	c := Config{ScannerSubSys: {}}
	if _, err := c.SetKVS("scanner idle_speed=off", defaults); err != nil {
		t.Fatal(err)
	}
	kvs := c[ScannerSubSys][Default]
	if got := kvs.Get("idle_speed"); got != "off" {
		t.Errorf("idle_speed = %q, want off", got)
	}
	if got := kvs.Get("speed"); got != "default" {
		t.Errorf("speed = %q, want default", got)
	}
}
