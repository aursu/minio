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
	"path/filepath"
	"testing"
)

// Fresh drives: a local drive registered before it was formatted has an
// empty ID in its wrapper (registerStorageRESTHandlers). Such a drive must
// not be rebuilt by connectDisks, which would move its .minio.sys/tmp away
// under peers' writes in flight (fork/notes/67-fresh-drive-reconnect.md).

// formattedErasureSets formats 16 local drives into one set and returns the
// erasure sets over them with the drive paths.
func formattedErasureSets(ctx context.Context, t *testing.T) (*erasureSets, []string) {
	t.Helper()
	drivePaths := make([]string, 16)
	for i := range drivePaths {
		drivePaths[i] = filepath.Join(globalTestTmpDir, "minio-"+nextSuffix())
		t.Cleanup(func() { os.RemoveAll(drivePaths[i]) })
	}
	endpoints := mustGetNewEndpoints(0, 16, drivePaths...)
	storageDisks, format, err := waitForFormatErasure(true, endpoints, 1, 1, 16, "")
	if err != nil {
		t.Fatalf("format drives: %v", err)
	}
	parity, err := ecDrivesNoConfig(16)
	if err != nil {
		t.Fatalf("parity: %v", err)
	}
	sets, err := newErasureSets(ctx, PoolEndpoints{Endpoints: endpoints}, storageDisks, format, parity, 0)
	if err != nil {
		t.Fatalf("erasure sets: %v", err)
	}
	return sets, drivePaths
}

// registeredWithoutID wraps a formatted local drive the way
// registerStorageRESTHandlers does for a drive that had no format.json yet:
// with an empty ID.
func registeredWithoutID(t *testing.T, endpoint Endpoint) *xlStorageDiskIDCheck {
	t.Helper()
	xl, err := newXLStorage(endpoint, false)
	if err != nil {
		t.Fatalf("drive %s: %v", endpoint, err)
	}
	xl.diskID = ""
	drive := newXLStorageDiskIDCheck(xl, false)
	t.Cleanup(func() { drive.Close() })
	if drive.IsOnline() {
		t.Fatalf("a drive with an empty ID must count as offline")
	}
	return drive
}

func TestConnectDisksAdoptsFormattedLocalDrive(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sets, drivePaths := formattedErasureSets(ctx, t)

	// A rebuild registers the new drive here; give it a map to do so, so
	// that a rebuild shows as a lost write, not as a panic.
	savedDrivesMap := globalLocalDrivesMap
	globalLocalDrivesMap = map[string]StorageAPI{}
	t.Cleanup(func() { globalLocalDrivesMap = savedDrivesMap })

	endpoint := sets.endpoints.Endpoints[0]
	drive := registeredWithoutID(t, endpoint)
	sets.erasureDisksMu.Lock()
	sets.erasureDisks[0][0] = drive
	sets.erasureDisksMu.Unlock()

	// A peer's shard being written to this drive.
	inFlight := filepath.Join(drivePaths[0], minioMetaTmpBucket, "in-flight-"+nextSuffix())
	if err := os.WriteFile(inFlight, []byte("shard"), 0o644); err != nil {
		t.Fatal(err)
	}

	sets.connectDisks(false)

	sets.erasureDisksMu.RLock()
	placed := sets.erasureDisks[0][0]
	sets.erasureDisksMu.RUnlock()
	if placed != StorageAPI(drive) {
		t.Errorf("connectDisks rebuilt the drive instead of adopting its ID")
	}
	if !drive.IsOnline() {
		t.Errorf("the adopted drive must be online")
	}
	if _, err := os.Stat(inFlight); err != nil {
		t.Errorf("the drive's .minio.sys/tmp lost a write in flight: %v", err)
	}
}

func TestConnectDisksKeepsDriveOfAnotherPosition(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sets, _ := formattedErasureSets(ctx, t)

	// Drive 1 placed in slot 0: its format.json names position 1, so it is
	// not adopted there; connectDisks takes its usual path.
	drive := registeredWithoutID(t, sets.endpoints.Endpoints[1])
	sets.erasureDisksMu.Lock()
	sets.erasureDisks[0][0] = drive
	sets.erasureDisksMu.Unlock()
	if sets.adoptFormattedLocalDrive(sets.endpoints.Endpoints[0]) {
		t.Errorf("a drive was adopted into a position its format.json does not name")
	}
	if drive.IsOnline() {
		t.Errorf("a drive not adopted must keep its empty ID")
	}
}

func TestNewErasureSetsGivesRegisteredLocalDrivesTheirID(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	drivePaths := make([]string, 16)
	for i := range drivePaths {
		drivePaths[i] = filepath.Join(globalTestTmpDir, "minio-"+nextSuffix())
		t.Cleanup(func() { os.RemoveAll(drivePaths[i]) })
	}
	endpoints := mustGetNewEndpoints(0, 16, drivePaths...)
	storageDisks, format, err := waitForFormatErasure(true, endpoints, 1, 1, 16, "")
	if err != nil {
		t.Fatalf("format drives: %v", err)
	}
	parity, err := ecDrivesNoConfig(16)
	if err != nil {
		t.Fatalf("parity: %v", err)
	}

	// The distributed set-up takes local drives from globalLocalSetDrives,
	// where they were registered before the cluster was formatted.
	registered := make([]StorageAPI, len(endpoints))
	for i, endpoint := range endpoints {
		registered[i] = registeredWithoutID(t, endpoint)
	}
	savedDist, savedDrives := globalIsDistErasure, globalLocalSetDrives
	globalIsDistErasure = true
	globalLocalSetDrives = [][][]StorageAPI{{registered}}
	t.Cleanup(func() { globalIsDistErasure, globalLocalSetDrives = savedDist, savedDrives })

	sets, err := newErasureSets(ctx, PoolEndpoints{Endpoints: endpoints}, storageDisks, format, parity, 0)
	if err != nil {
		t.Fatalf("erasure sets: %v", err)
	}
	for j, drive := range sets.erasureDisks[0] {
		if drive != registered[j] {
			t.Fatalf("slot %d: not the registered drive", j)
		}
		if !drive.IsOnline() {
			t.Errorf("slot %d: a registered drive placed without its ID counts as offline", j)
		}
	}
}
