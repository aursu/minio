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
	"bytes"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/bucket/replication"
)

// The replication state of a DeleteObjects entry is the server's. A client's
// VersionPurgeStatus with VersionPurgeStatuses left the deleted version as a
// metadata stub waiting for a purge that never came; it is dropped, so the
// version is deleted as by a plain entry (fork note 218).
func TestDeleteObjectsClientReplicationState(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testDeleteObjectsClientReplicationState,
		makeBucketOptions: MakeBucketOptions{VersioningEnabled: true},
	})
}

func testDeleteObjectsClientReplicationState(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	seed := func(key string) string {
		t.Helper()
		oi, err := obj.PutObject(ctx, bucket, key, mustGetPutObjReader(t, strings.NewReader("data"), 4, "", ""), ObjectOptions{Versioned: true})
		if err != nil {
			t.Fatal(err)
		}
		return oi.VersionID
	}
	deleteObjects := func(objects ...ObjectToDelete) DeleteObjectsResponse {
		t.Helper()
		body := encodeResponse(DeleteObjectsRequest{Objects: objects})
		req, err := newTestSignedRequestV4(http.MethodPost, getDeleteMultipleObjectsURL("", bucket), int64(len(body)), bytes.NewReader(body), cred.AccessKey, cred.SecretKey, nil)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var res DeleteObjectsResponse
		if err = xml.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: DeleteObjects: HTTP %d %s (%v)", instance, rec.Code, rec.Body.String(), err)
		}
		return res
	}
	// gone reports whether nothing of the version is left: a stub answers
	// MethodNotAllowed, as for a delete marker.
	gone := func(key, versionID string) bool {
		t.Helper()
		_, err := obj.GetObjectInfo(ctx, bucket, key, ObjectOptions{VersionID: versionID})
		return isErrObjectNotFound(err) || isErrVersionNotFound(err)
	}
	const statuses = "arn:minio:replication::no-such-target:no-such-bucket=PENDING;"

	for _, c := range []struct {
		name  string
		entry ObjectToDelete
	}{
		{name: "purge status with a target", entry: ObjectToDelete{VersionPurgeStatus: replication.VersionPurgePending, VersionPurgeStatuses: statuses}},
		{name: "a target alone", entry: ObjectToDelete{VersionPurgeStatuses: statuses}},
		{name: "purge status alone", entry: ObjectToDelete{VersionPurgeStatus: replication.VersionPurgePending}},
		{name: "plain (control)"},
	} {
		key := "version/" + strings.ReplaceAll(c.name, " ", "-")
		c.entry.ObjectName, c.entry.VersionID = key, seed(key)
		res := deleteObjects(c.entry)
		if len(res.Errors) != 0 || len(res.DeletedObjects) != 1 {
			t.Errorf("%s: %s: %+v, want the version deleted", instance, c.name, res)
		}
		if !gone(key, c.entry.VersionID) {
			oi, err := obj.GetObjectInfo(ctx, bucket, key, ObjectOptions{VersionID: c.entry.VersionID})
			t.Errorf("%s: %s: the version is left behind: %v, purge status %q", instance, c.name, err, oi.VersionPurgeStatus)
		}
	}

	// A delete marker the client calls replicated.
	key := "marker/completed"
	seed(key)
	res := deleteObjects(ObjectToDelete{ObjectV: ObjectV{ObjectName: key}, DeleteMarkerReplicationStatus: "arn:minio:replication::no-such-target:no-such-bucket=COMPLETED;"})
	if len(res.Errors) != 0 || len(res.DeletedObjects) != 1 || !res.DeletedObjects[0].DeleteMarker {
		t.Fatalf("%s: delete marker: %+v, want one written", instance, res)
	}
	versions, err := obj.ListObjectVersions(ctx, bucket, key, "", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, oi := range versions.Objects {
		if oi.DeleteMarker && (oi.ReplicationStatus != "" || oi.ReplicationStatusInternal != "") {
			t.Errorf("%s: delete marker: replication status %q (%q), want none", instance, oi.ReplicationStatus, oi.ReplicationStatusInternal)
		}
	}
}
