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
	"sync"
	"testing"

	"github.com/minio/minio/internal/config"
)

// The admin paths that copy the server configuration do so under its read
// lock (fork note 119): getOpenIDCfgNameFromClaims, one of them, runs while
// dynamic configuration is applied, as `mc admin config set` or a peer's
// reload does. Run with -race; without the lock the copy races with the
// apply and can end the process.
func TestServerConfigCloneWhileApplying(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	objLayer, fsDir, err := prepareFS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(fsDir)
	if err = newTestConfig(globalMinioDefaultRegion, objLayer); err != nil {
		t.Fatal(err)
	}
	initAllSubsystems(ctx)
	initConfigSubsystem(ctx, objLayer)

	cfg := cloneServerConfig()

	var readers sync.WaitGroup
	stop := make(chan struct{})
	readers.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			_, _ = getOpenIDCfgNameFromClaims(map[string]any{})
		}
	})
	for range 200 {
		if err := applyDynamicConfigForSubSys(ctx, objLayer, cfg, config.ScannerSubSys); err != nil {
			t.Error(err)
			break
		}
	}
	close(stop)
	readers.Wait()
}
