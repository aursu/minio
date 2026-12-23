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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/bucket/replication"
	xhttp "github.com/minio/minio/internal/http"
)

// A write that replaces a version in place reads that version for its lock.
// No such version, or a delete marker, holds no lock; any other read error
// leaves the lock unknown, and the write is refused (fork note 217).
func TestPutObjectLockReadError(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testPutObjectLockReadError,
		makeBucketOptions: MakeBucketOptions{LockEnabled: true, VersioningEnabled: true},
	})
}

func testPutObjectLockReadError(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	object, versionID := "locked", uuid.New().String()
	for _, c := range []struct {
		name    string
		err     error
		oi      ObjectInfo
		refused bool
	}{
		{name: "read quorum lost", err: InsufficientReadQuorum{Bucket: bucket, Object: object}, refused: true},
		{name: "a disk error", err: errDiskNotFound, refused: true},
		{name: "context canceled", err: context.Canceled, refused: true},
		{name: "not a delete marker", err: MethodNotAllowed{Bucket: bucket, Object: object}, refused: true},
		{name: "no such object", err: ObjectNotFound{Bucket: bucket, Object: object}},
		{name: "no such version", err: VersionNotFound{Bucket: bucket, Object: object, VersionID: versionID}},
		{name: "a delete marker", err: MethodNotAllowed{Bucket: bucket, Object: object}, oi: ObjectInfo{DeleteMarker: true}},
		{name: "read (control)"},
	} {
		getObjectInfo := func(context.Context, string, string, ObjectOptions) (ObjectInfo, error) {
			return c.oi, c.err
		}
		for _, replica := range []bool{false, true} {
			r := httptest.NewRequest(http.MethodPut, "/"+bucket+"/"+object, nil)
			if replica {
				r.Header.Set(xhttp.AmzBucketReplicationStatus, replication.Replica.String())
			}
			_, _, _, code := checkPutObjectLockAllowed(t.Context(), r, bucket, object, versionID, false, getObjectInfo, ErrNone, ErrNone, ErrNone)
			if (code != ErrNone) != c.refused {
				t.Errorf("%s: %s, replica %t: got %v, want refused %t", instance, c.name, replica, code, c.refused)
			}
		}
	}
}
