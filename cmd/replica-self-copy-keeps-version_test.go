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
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio/internal/auth"
	xhttp "github.com/minio/minio/internal/http"
)

// Replication sends a change of a version's retention, legal hold or tags as
// a copy of that version onto itself, marked as a replica. Such a copy keeps
// the version's content type, user metadata and time: it replaced them, and a
// newer time made an older version the latest (fork note 219, D32 (a)).
func TestReplicaSelfCopyKeepsVersion(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testReplicaSelfCopyKeepsVersion,
		makeBucketOptions: MakeBucketOptions{LockEnabled: true, VersioningEnabled: true},
	})
}

func testReplicaSelfCopyKeepsVersion(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	signed := func(method, target string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		req, err := newTestSignedRequestV4(method, target, int64(len(body)), bytes.NewReader(body), cred.AccessKey, cred.SecretKey, headers)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	put := func(key string, headers map[string]string) string {
		t.Helper()
		rec := signed(http.MethodPut, getPutObjectURL("", bucket, key), []byte("data of "+key), headers)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: PUT %s: HTTP %d %s", instance, key, rec.Code, rec.Body.String())
		}
		return strings.Join(rec.Header()[xhttp.AmzVersionID], "")
	}
	later := UTCNow().Add(48 * time.Hour).UTC().Truncate(time.Second)

	for _, c := range []struct {
		name string
		lock map[string]string
	}{
		{name: "locked", lock: map[string]string{
			"x-amz-object-lock-mode":              "COMPLIANCE",
			"x-amz-object-lock-retain-until-date": UTCNow().Add(24 * time.Hour).Format(time.RFC3339),
		}},
		{name: "unlocked"},
	} {
		key := "keep-" + c.name
		first := map[string]string{xhttp.ContentType: "text/plain", "X-Amz-Meta-Color": "red"}
		for k, v := range c.lock {
			first[k] = v
		}
		vid := put(key, first)
		latest := put(key, map[string]string{xhttp.ContentType: "application/octet-stream"})
		before, err := obj.GetObjectInfo(ctx, bucket, key, ObjectOptions{VersionID: vid})
		if err != nil {
			t.Fatal(err)
		}

		// What a replica copy of the version may carry, with a newer
		// source time, another content type and other user metadata.
		h := map[string]string{
			xhttp.AmzCopySource:                 "/" + bucket + "/" + key + "?versionId=" + url.QueryEscape(vid),
			xhttp.AmzMetadataDirective:          "REPLACE",
			xhttp.AmzTagDirective:               "REPLACE",
			xhttp.AmzObjectTagging:              "k=v",
			xhttp.ContentType:                   "text/html",
			"X-Amz-Meta-Color":                  "blue",
			"X-Amz-Meta-Added":                  "yes",
			xhttp.AmzBucketReplicationStatus:    "REPLICA",
			xhttp.MinIOSourceReplicationRequest: "true",
			xhttp.MinIOSourceETag:               before.ETag,
			xhttp.MinIOSourceMTime:              UTCNow().Format(time.RFC3339Nano),
			xhttp.MinIOSourceTaggingTimestamp:   UTCNow().Format(time.RFC3339Nano),
		}
		if c.lock != nil {
			h["x-amz-object-lock-mode"] = "COMPLIANCE"
			h["x-amz-object-lock-retain-until-date"] = later.Format(time.RFC3339)
			h[xhttp.MinIOSourceObjectRetentionTimestamp] = UTCNow().Format(time.RFC3339Nano)
		}
		rec := signed(http.MethodPut, getPutObjectURL("", bucket, key)+"?versionId="+url.QueryEscape(vid), nil, h)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %s: replica copy: HTTP %d %s", instance, c.name, rec.Code, rec.Body.String())
			continue
		}

		after, err := obj.GetObjectInfo(ctx, bucket, key, ObjectOptions{VersionID: vid})
		if err != nil {
			t.Fatal(err)
		}
		if after.ContentType != "text/plain" || after.UserDefined["X-Amz-Meta-Color"] != "red" || after.UserDefined["X-Amz-Meta-Added"] != "" {
			t.Errorf("%s: %s: metadata after the copy: content type %q, color %q, added %q; want text/plain, red, none",
				instance, c.name, after.ContentType, after.UserDefined["X-Amz-Meta-Color"], after.UserDefined["X-Amz-Meta-Added"])
		}
		if !after.ModTime.Equal(before.ModTime) {
			t.Errorf("%s: %s: time %s after the copy, want %s", instance, c.name, after.ModTime, before.ModTime)
		}
		if cur, err := obj.GetObjectInfo(ctx, bucket, key, ObjectOptions{}); err != nil || cur.VersionID != latest {
			t.Errorf("%s: %s: latest version %q (%v), want %q", instance, c.name, cur.VersionID, err, latest)
		}
		// What the copy is for still applies.
		if after.UserTags != "k=v" {
			t.Errorf("%s: %s: tags %q after the copy, want k=v", instance, c.name, after.UserTags)
		}
		until, _ := time.Parse(time.RFC3339, after.UserDefined["x-amz-object-lock-retain-until-date"])
		if c.lock != nil && !until.Equal(later) {
			t.Errorf("%s: %s: retain until %q after the copy, want %s", instance, c.name, after.UserDefined["x-amz-object-lock-retain-until-date"], later.Format(time.RFC3339))
		}
	}
}
