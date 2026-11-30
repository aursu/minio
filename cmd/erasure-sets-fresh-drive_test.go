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

// formattedDrives formats 16 local drives into one set. The drives are closed
// before their directories are removed.
func formattedDrives(t *testing.T) (Endpoints, []StorageAPI, *formatErasureV3, []string) {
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
	// Registered after the removals, so it runs first.
	t.Cleanup(func() { closeStorageDisks(storageDisks...) })
	return endpoints, storageDisks, format, drivePaths
}

// formattedErasureSets returns erasure sets over 16 formatted local drives.
func formattedErasureSets(ctx context.Context, t *testing.T) (*erasureSets, []string) {
	t.Helper()
	endpoints, storageDisks, format, drivePaths := formattedDrives(t)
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

// setLocalDrives replaces the global registry of local drives for the test
// and restores it afterwards, under its lock.
func setLocalDrives(t *testing.T, distErasure bool, setDrives [][][]StorageAPI, drivesMap map[string]StorageAPI) {
	t.Helper()
	globalLocalDrivesMu.Lock()
	savedDist, savedSetDrives, savedMap := globalIsDistErasure, globalLocalSetDrives, globalLocalDrivesMap
	globalIsDistErasure, globalLocalSetDrives, globalLocalDrivesMap = distErasure, setDrives, drivesMap
	globalLocalDrivesMu.Unlock()
	t.Cleanup(func() {
		globalLocalDrivesMu.Lock()
		globalIsDistErasure, globalLocalSetDrives, globalLocalDrivesMap = savedDist, savedSetDrives, savedMap
		globalLocalDrivesMu.Unlock()
	})
}

// writeInFlight puts a file in a drive's .minio.sys/tmp, as a peer's shard
// being written there.
func writeInFlight(t *testing.T, drivePath string) string {
	t.Helper()
	inFlight := filepath.Join(drivePath, minioMetaTmpBucket, "in-flight-"+nextSuffix())
	if err := os.WriteFile(inFlight, []byte("shard"), 0o644); err != nil {
		t.Fatal(err)
	}
	return inFlight
}

func slotDrive(sets *erasureSets, setIdx, diskIdx int) StorageAPI {
	sets.erasureDisksMu.RLock()
	defer sets.erasureDisksMu.RUnlock()
	return sets.erasureDisks[setIdx][diskIdx]
}

func TestConnectDisksAdoptsFormattedLocalDrive(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sets, drivePaths := formattedErasureSets(ctx, t)
	// A rebuild registers the new drive in globalLocalDrivesMap; give it a map
	// to do so, so that a rebuild shows as a lost write, not as a panic.
	setLocalDrives(t, false, nil, map[string]StorageAPI{})

	drive := registeredWithoutID(t, sets.endpoints.Endpoints[0])
	sets.erasureDisksMu.Lock()
	sets.erasureDisks[0][0] = drive
	sets.erasureDisksMu.Unlock()
	inFlight := writeInFlight(t, drivePaths[0])

	sets.connectDisks(false)

	if slotDrive(sets, 0, 0) != StorageAPI(drive) {
		t.Errorf("connectDisks rebuilt the drive instead of adopting its ID")
	}
	if !drive.IsOnline() {
		t.Errorf("the adopted drive must be online")
	}
	if _, err := os.Stat(inFlight); err != nil {
		t.Errorf("the drive's .minio.sys/tmp lost a write in flight: %v", err)
	}
}

func TestConnectDisksAdoptsRegisteredDriveOfEmptySlot(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sets, drivePaths := formattedErasureSets(ctx, t)

	// The drive was unformatted when the sets were built, so its slot stayed
	// empty; a HealFormat on another node then formatted the registered drive
	// and peers write to it.
	drive := registeredWithoutID(t, sets.endpoints.Endpoints[0])
	registered := [][][]StorageAPI{{make([]StorageAPI, 16)}}
	registered[0][0][0] = drive
	setLocalDrives(t, true, registered, map[string]StorageAPI{drive.Endpoint().String(): drive})
	sets.erasureDisksMu.Lock()
	sets.erasureDisks[0][0] = nil
	sets.erasureDisksMu.Unlock()
	inFlight := writeInFlight(t, drivePaths[0])

	sets.connectDisks(false)

	if slotDrive(sets, 0, 0) != StorageAPI(drive) {
		t.Errorf("connectDisks did not put the registered drive in its slot")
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
	endpoints, storageDisks, format, _ := formattedDrives(t)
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
	setLocalDrives(t, true, [][][]StorageAPI{{registered}}, map[string]StorageAPI{})

	sets, err := newErasureSets(ctx, PoolEndpoints{Endpoints: endpoints}, storageDisks, format, parity, 0)
	if err != nil {
		t.Fatalf("erasure sets: %v", err)
	}
	for j := range registered {
		drive := slotDrive(sets, 0, j)
		if drive != registered[j] {
			t.Fatalf("slot %d: not the registered drive", j)
		}
		if !drive.IsOnline() {
			t.Errorf("slot %d: a registered drive placed without its ID counts as offline", j)
		}
	}
}
