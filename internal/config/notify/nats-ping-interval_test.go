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

package notify

import "testing"

// TestParseNATSPingInterval: ping_interval takes a duration or, as before,
// a number of seconds (fork note 254).
func TestParseNATSPingInterval(t *testing.T) {
	for _, c := range []struct {
		value   string
		seconds int64
		ok      bool
	}{
		{"", 0, true},
		{"0", 0, true},
		{"60", 60, true},
		{"60s", 60, true},
		{"2m", 120, true},
		{"1h30m", 5400, true},
		{"0s", 0, true},
		{"500ms", 0, false},
		{"-5", 0, false},
		{"-1s", 0, false},
		{"1d", 0, false},
		{"abc", 0, false},
	} {
		got, err := parseNATSPingInterval(c.value)
		if (err == nil) != c.ok || got != c.seconds {
			t.Errorf("parseNATSPingInterval(%q) = %d, %v; want %d, ok %v", c.value, got, err, c.seconds, c.ok)
		}
	}
}
