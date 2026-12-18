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
	"os"
	"testing"

	"github.com/minio/minio/internal/auth"
	"github.com/minio/pkg/v3/env"
)

// TestConsoleKeys: the console's session-cookie key and OpenID state key
// come from the root secret key, not from the deployment ID that clients
// can read (CVE-2026-113466, fork note 178). Every node with the same root
// credentials derives the same keys; other root credentials, other keys.
func TestConsoleKeys(t *testing.T) {
	savedCred := globalActiveCred
	savedID := globalDeploymentIDPtr.Load()
	savedIAM := globalIAMSys
	t.Cleanup(func() {
		globalActiveCred = savedCred
		globalDeploymentIDPtr.Store(savedID)
		globalIAMSys = savedIAM
	})
	if globalIAMSys == nil {
		globalIAMSys = &IAMSys{} // minioConfigToConsoleFeatures reads its LDAP setting
	}
	deploymentID := "3f6a2c1e-7d4b-4a0e-9c55-1b2d3e4f5a6b"
	globalDeploymentIDPtr.Store(&deploymentID)

	purposes := []string{"pbkdf-salt", "pbkdf-passphrase", "openid-state-salt"}
	derive := func(secret string) map[string]string {
		globalActiveCred = auth.Credentials{AccessKey: "rootuser", SecretKey: secret}
		keys := make(map[string]string, len(purposes))
		for _, p := range purposes {
			keys[p] = consoleKey(p)
		}
		return keys
	}

	one := derive("root-secret-one")
	seen := map[string]string{}
	for p, k := range one {
		if k == "" || k == deploymentID {
			t.Errorf("consoleKey(%q) = %q: empty or the deployment ID", p, k)
		}
		if other, dup := seen[k]; dup {
			t.Errorf("consoleKey(%q) = consoleKey(%q)", p, other)
		}
		seen[k] = p
	}
	again := derive("root-secret-one")
	two := derive("root-secret-two")
	for _, p := range purposes {
		if again[p] != one[p] {
			t.Errorf("consoleKey(%q) differs for the same root secret", p)
		}
		if two[p] == one[p] {
			t.Errorf("consoleKey(%q) is the same for another root secret", p)
		}
	}

	// The environment the console reads its cookie key from. The CONSOLE_
	// variables are restored afterwards.
	globalActiveCred = auth.Credentials{AccessKey: "rootuser", SecretKey: "root-secret-one"}
	before := map[string]bool{}
	for _, name := range env.List(consolePrefix) {
		before[name] = true
		t.Setenv(name, os.Getenv(name)) // restored at the end
	}
	t.Cleanup(func() {
		for _, name := range env.List(consolePrefix) {
			if !before[name] {
				os.Unsetenv(name)
			}
		}
	})
	minioConfigToConsoleFeatures()
	for name, want := range map[string]string{
		"CONSOLE_PBKDF_SALT":       one["pbkdf-salt"],
		"CONSOLE_PBKDF_PASSPHRASE": one["pbkdf-passphrase"],
	} {
		if got := os.Getenv(name); got != want || got == deploymentID {
			t.Errorf("%s = %q, want the key derived from the root secret", name, got)
		}
	}
}
