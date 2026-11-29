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
	"testing"

	"github.com/minio/madmin-go/v3"
)

// TestDrivePerfMeasures runs the drive speedtest's dperf configuration on a
// temporary directory in both modes: each must write and read something.
// Serial mode used to run no I/O at all and report zero throughput.
func TestDrivePerfMeasures(t *testing.T) {
	for _, serial := range []bool{false, true} {
		perf := newDrivePerf(madmin.DriveSpeedTestOpts{
			Serial:    serial,
			BlockSize: 64 << 10,
			FileSize:  1 << 20,
		})
		results, err := perf.Run(context.Background(), t.TempDir())
		if err != nil {
			t.Fatalf("serial=%v: Run: %v", serial, err)
		}
		if len(results) != 1 {
			t.Fatalf("serial=%v: %d results, want 1", serial, len(results))
		}
		r := results[0]
		if r.Error != nil {
			// The test directory's filesystem may not take O_DIRECT.
			t.Skipf("serial=%v: drive error: %v", serial, r.Error)
		}
		if r.WriteThroughput == 0 || r.ReadThroughput == 0 {
			t.Errorf("serial=%v: write %d B/s, read %d B/s; want both > 0", serial, r.WriteThroughput, r.ReadThroughput)
		}
	}
}
