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

import "testing"

// TestMRFBacklogReadKeepsRetries: reading the replication backlog (mc
// replicate backlog) leaves this node's MRF file, so the retries it holds
// still run; the retry routine takes the file (fork note 245).
func TestMRFBacklogReadKeepsRetries(t *testing.T) {
	ctx := t.Context()
	obj, fsDirs, err := prepareErasure(ctx, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Shutdown(t.Context())
	defer removeRoots(fsDirs)

	globalLocalDrivesMu.RLock()
	drives := len(globalLocalDrivesMap)
	globalLocalDrivesMu.RUnlock()
	if drives == 0 {
		t.Fatal("no local drives to keep the MRF file")
	}

	p := &ReplicationPool{ctx: ctx, objLayer: obj}
	p.persistToDrive(ctx, MRFReplicateEntries{
		Entries: map[string]MRFReplicateEntry{
			"v1": {Bucket: "bucket", Object: "o1", RetryCount: 1},
			"v2": {Bucket: "bucket", Object: "o2", RetryCount: 2},
		},
		Version: mrfMetaVersion,
	})

	backlog := func() int {
		t.Helper()
		ch, err := p.getMRF(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for range ch {
			n++
		}
		return n
	}
	for i := 1; i <= 2; i++ {
		if n := backlog(); n != 2 {
			t.Fatalf("backlog read %d: %d entries, want 2", i, n)
		}
	}

	// The retry routine takes the entries: the file is gone after it.
	if err := p.queueMRFHeal(); err != nil {
		t.Fatal(err)
	}
	if n := backlog(); n != 0 {
		t.Fatalf("backlog after the retries took the file: %d entries, want 0", n)
	}
}
