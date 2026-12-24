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

package scanner

import (
	"slices"
	"testing"
	"time"
)

// TestLookupConfigIgnoresDeprecated: delay, max_wait and cycle neither
// change the scanner's pace nor fail its configuration (note 257).
func TestLookupConfigIgnoresDeprecated(t *testing.T) {
	for _, name := range []string{EnvSpeed, EnvDelay, EnvDelayLegacy, EnvMaxWait, EnvMaxWaitLegacy, EnvCycle} {
		t.Setenv(name, "")
	}
	kvs := slices.Clone(DefaultKVS)
	kvs.Set(Delay, "5")
	kvs.Set(MaxWait, "3s")
	kvs.Set(Cycle, "10m")
	for _, c := range []struct{ name, env, value string }{
		{name: "stored values"},
		{name: "invalid variable", env: EnvDelay, value: "abc"},
		{name: "invalid legacy variable", env: EnvMaxWaitLegacy, value: "abc"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.env != "" {
				t.Setenv(c.env, c.value)
			}
			cfg, err := LookupConfig(kvs)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Delay != 2 || cfg.MaxWait != time.Second || cfg.Cycle != time.Minute {
				t.Errorf("delay %v, max wait %v, cycle %v; want speed default's 2, 1s, 1m", cfg.Delay, cfg.MaxWait, cfg.Cycle)
			}
		})
	}
}
