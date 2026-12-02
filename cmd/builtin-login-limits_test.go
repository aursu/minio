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
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/config"
	"github.com/minio/minio/internal/config/identity/builtin"
	"github.com/minio/minio/internal/loginlimit"
)

func TestBuiltinLoginLimiterSet(t *testing.T) {
	b := newBuiltinLoginLimiter()
	defaults, err := loginlimit.Parse(builtin.DefaultKVS.Get)
	if err != nil {
		t.Fatal(err)
	}
	if b.limits != defaults || b.get() == nil {
		t.Fatalf("starts with %+v, want the defaults %+v", b.limits, defaults)
	}

	first := b.get()
	b.set(defaults)
	if b.get() != first {
		t.Fatal("the same limits replaced the limiter and forgot its state")
	}

	changed := defaults
	changed.MaxFailures = 3
	b.set(changed)
	if b.get() == first || b.limits != changed {
		t.Fatal("changed limits did not replace the limiter")
	}
}

func TestCheckBuiltinSecret(t *testing.T) {
	saved := globalBuiltinLoginLimiter
	defer func() { globalBuiltinLoginLimiter = saved }()
	globalBuiltinLoginLimiter = newBuiltinLoginLimiter()
	globalBuiltinLoginLimiter.set(loginlimit.Limits{BackoffFactor: 1, MaxFailures: 3, Lockout: time.Hour})

	cred := auth.Credentials{AccessKey: "sftpuser", SecretKey: "right-secret"}
	const a, b = "192.0.2.1", "192.0.2.2"
	ctx := t.Context()

	if !checkBuiltinSecret(ctx, "SFTP", cred, []byte("right-secret"), a) {
		t.Fatal("the right secret was refused")
	}
	for i := range 3 {
		if checkBuiltinSecret(ctx, "SFTP", cred, []byte("wrong"), a) {
			t.Fatalf("wrong secret %d accepted", i+1)
		}
	}
	if checkBuiltinSecret(ctx, "SFTP", cred, []byte("right-secret"), a) {
		t.Fatal("the right secret was accepted during the lockout")
	}
	if !checkBuiltinSecret(ctx, "SFTP", cred, []byte("right-secret"), b) {
		t.Fatal("the right secret from another address was refused")
	}
	other := auth.Credentials{AccessKey: "otheruser", SecretKey: "other-secret"}
	if !checkBuiltinSecret(ctx, "SFTP", other, []byte("other-secret"), a) {
		t.Fatal("another account from the locked address was refused")
	}
}

// An invalid MINIO_IDENTITY_BUILTIN_* value is an error the caller sees (the
// startup log, mc admin config set, a peer's reload), and the limits in force
// stay; applyDynamicConfig still applies every other dynamic subsystem: it
// walks them in map order, and stopping at the first error left a random
// choice of them, api among them, unapplied at startup.
func TestApplyBuiltinLoginLimitsInvalidEnv(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	objLayer, fsDir, err := prepareFS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(fsDir)
	if err = newTestConfig(globalMinioDefaultRegion, objLayer); err != nil {
		t.Fatalf("Init Test config failed: %v", err)
	}

	saved := globalBuiltinLoginLimiter
	defer func() { globalBuiltinLoginLimiter = saved }()
	globalBuiltinLoginLimiter = newBuiltinLoginLimiter()
	before := globalBuiltinLoginLimiter.get()

	t.Setenv("MINIO_IDENTITY_BUILTIN_LOGIN_LOCKOUT", "soon")
	err = applyDynamicConfigForSubSys(ctx, objLayer, globalServerConfig, config.IdentityBuiltinSubSys)
	if err == nil || !strings.Contains(err.Error(), "login_lockout") {
		t.Fatalf("an invalid identity_builtin value: error %v, want one naming login_lockout", err)
	}
	if globalBuiltinLoginLimiter.get() != before {
		t.Fatal("an invalid identity_builtin value replaced the limits in force")
	}

	// The whole walk applies api whatever the map order puts first.
	t.Setenv("MINIO_API_CLUSTER_DEADLINE", "17s")
	for range 20 {
		globalAPIConfig.mu.Lock()
		globalAPIConfig.clusterDeadline = 0
		globalAPIConfig.mu.Unlock()
		err := applyDynamicConfig(ctx, objLayer, globalServerConfig)
		if err == nil || !strings.Contains(err.Error(), "identity_builtin") {
			t.Fatalf("applyDynamicConfig: error %v, want the identity_builtin one", err)
		}
		if got := globalAPIConfig.getClusterDeadline(); got != 17*time.Second {
			t.Fatalf("api was not applied after the identity_builtin error: cluster deadline %v", got)
		}
	}
}
