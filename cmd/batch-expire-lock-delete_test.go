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
	"errors"
	"testing"
	"time"

	"github.com/minio/minio/internal/bucket/versioning"
)

// TestBatchExpireLockCheckedAtDelete: the lock is checked when the
// version is deleted, not only when the job walked past it, so a lock set
// in between holds; a version already gone is not an error. See
// fork/notes/206-batch-expire-object-lock.md.
func TestBatchExpireLockCheckedAtDelete(t *testing.T) {
	const bucket = "lockb"
	obj, dirs, err := prepareErasure16(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Shutdown(t.Context())
	defer removeRoots(dirs)
	setObjectLayer(obj)
	if err = obj.MakeBucket(t.Context(), bucket, MakeBucketOptions{LockEnabled: true, VersioningEnabled: true}); err != nil {
		t.Fatal(err)
	}
	setBatchExpireBuckets(t, bucket, bucket)

	now := time.Now()
	// v1 is locked now; the job saw it free (the walk is not run here).
	held := putLockCase(t, obj, bucket, "", lockCase{name: "held", lock: "hold"}, now)
	free := putLockCase(t, obj, bucket, "", lockCase{name: "free", lock: "none"}, now)
	r := &BatchJobExpire{Bucket: bucket}
	vc := &versioning.Versioning{Status: "Enabled"}
	errs := r.Expire(t.Context(), obj, vc, true, []ObjectToDelete{
		{ObjectV: ObjectV{ObjectName: "held", VersionID: held[0]}},
		{ObjectV: ObjectV{ObjectName: "free", VersionID: free[0]}},
		{ObjectV: ObjectV{ObjectName: "free", VersionID: free[0]}}, // gone by now
	})
	if !errors.As(errs[0], &ObjectLocked{}) {
		t.Errorf("locked version: error %v, want ObjectLocked", errs[0])
	}
	if got := versionsLeft(t, obj, bucket, "held", held); got != 2 {
		t.Errorf("locked key: %d of 2 versions left, want 2", got)
	}
	if errs[1] != nil || errs[2] != nil {
		t.Errorf("free version: errors %v, %v, want none", errs[1], errs[2])
	}
	if got := versionsLeft(t, obj, bucket, "free", free); got != 1 {
		t.Errorf("free key: %d of 2 versions left, want 1", got)
	}
}
