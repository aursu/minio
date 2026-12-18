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
	"archive/tar"
	"bytes"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio/internal/auth"
	xhttp "github.com/minio/minio/internal/http"
)

// A write that names an existing version (the versionId query, or the
// minio.versionId record of an archive entry) replaces that version in
// place, so its lock applies as to a delete: COMPLIANCE and legal hold
// refuse it, GOVERNANCE needs the bypass header and
// s3:BypassGovernanceRetention.
func TestObjectLockVersionedWrite(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testObjectLockVersionedWrite,
		makeBucketOptions: MakeBucketOptions{LockEnabled: true, VersioningEnabled: true},
	})
}

func testObjectLockVersionedWrite(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	future := UTCNow().Add(24 * time.Hour).Format(time.RFC3339)
	past := UTCNow().Add(-24 * time.Hour).Format(time.RFC3339)
	locks := map[string]map[string]string{
		"COMPLIANCE": {"x-amz-object-lock-mode": "COMPLIANCE", "x-amz-object-lock-retain-until-date": future},
		"GOVERNANCE": {"x-amz-object-lock-mode": "GOVERNANCE", "x-amz-object-lock-retain-until-date": future},
		"legal hold": {"x-amz-object-lock-legal-hold": "ON"},
		"expired":    {"x-amz-object-lock-mode": "GOVERNANCE", "x-amz-object-lock-retain-until-date": past},
	}
	bypass := map[string]string{xhttp.AmzObjectLockBypassGovernance: "true"}

	serve := func(req *http.Request, err error) *httptest.ResponseRecorder {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	// seed stores a version and returns its id.
	seed := func(key, data string, lock map[string]string) string {
		t.Helper()
		opts := ObjectOptions{Versioned: true, UserDefined: map[string]string{}}
		for k, v := range lock {
			opts.UserDefined[k] = v
		}
		oi, err := obj.PutObject(ctx, bucket, key, mustGetPutObjReader(t, strings.NewReader(data), int64(len(data)), "", ""), opts)
		if err != nil {
			t.Fatalf("%s: seeding %s: %v", instance, key, err)
		}
		return oi.VersionID
	}
	// state lists every version of key with its data and lock.
	state := func(key string) string {
		t.Helper()
		res, err := obj.ListObjectVersions(ctx, bucket, key, "", "", "", 100)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, oi := range res.Objects {
			if oi.Name != key {
				continue
			}
			var data bytes.Buffer
			if err := GetObject(ctx, obj, bucket, key, 0, oi.Size, &data, "", ObjectOptions{VersionID: oi.VersionID}); err != nil {
				t.Fatal(err)
			}
			var lock []string
			for k, v := range oi.UserDefined {
				if strings.Contains(strings.ToLower(k), "object-lock") {
					lock = append(lock, strings.ToLower(k)+"="+v)
				}
			}
			sort.Strings(lock)
			out = append(out, fmt.Sprintf("%s %q %s", oi.VersionID, data.String(), strings.Join(lock, " ")))
		}
		return strings.Join(out, "; ")
	}
	lockedErr := errorCodes.ToAPIErr(ErrObjectLocked)
	refused := func(rec *httptest.ResponseRecorder) bool {
		var apiErr APIErrorResponse
		_ = xml.Unmarshal(rec.Body.Bytes(), &apiErr)
		return rec.Code == lockedErr.HTTPStatusCode && apiErr.Message == lockedErr.Description
	}
	denied := func(rec *httptest.ResponseRecorder) bool {
		return rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), "<Code>AccessDenied</Code>")
	}
	withVersion := func(target, vid string) string {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		return target + sep + "versionId=" + url.QueryEscape(vid)
	}

	type writer struct {
		name  string
		write func(c auth.Credentials, key, vid, data string, headers map[string]string) *httptest.ResponseRecorder
		// The writer only starts an upload: a success writes nothing yet.
		startsOnly bool
	}
	signed := func(c auth.Credentials, method, target string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
		return serve(newTestSignedRequestV4(method, target, int64(len(body)), bytes.NewReader(body), c.AccessKey, c.SecretKey, headers))
	}
	writers := []writer{
		{name: "PUT", write: func(c auth.Credentials, key, vid, data string, headers map[string]string) *httptest.ResponseRecorder {
			return signed(c, http.MethodPut, withVersion(getPutObjectURL("", bucket, key), vid), []byte(data), headers)
		}},
		{name: "CopyObject", write: func(c auth.Credentials, key, vid, data string, headers map[string]string) *httptest.ResponseRecorder {
			source := "source-of-" + key
			seed(source, data, nil)
			h := map[string]string{xhttp.AmzCopySource: "/" + bucket + "/" + source}
			for k, v := range headers {
				h[k] = v
			}
			return signed(c, http.MethodPut, withVersion(getPutObjectURL("", bucket, key), vid), nil, h)
		}},
		{name: "CreateMultipartUpload", startsOnly: true, write: func(c auth.Credentials, key, vid, _ string, headers map[string]string) *httptest.ResponseRecorder {
			return signed(c, http.MethodPost, withVersion(getNewMultipartURL("", bucket, key), vid), nil, headers)
		}},
		{name: "extract", write: func(c auth.Credentials, key, vid, data string, headers map[string]string) *httptest.ResponseRecorder {
			var archive bytes.Buffer
			tw := tar.NewWriter(&archive)
			hdr := &tar.Header{
				Name: key, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg,
				Format: tar.FormatPAX, PAXRecords: map[string]string{"minio.versionId": vid},
			}
			if err := tw.WriteHeader(hdr); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write([]byte(data)); err != nil {
				t.Fatal(err)
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			h := map[string]string{xhttp.AmzSnowballExtract: "true"}
			for k, v := range headers {
				h[k] = v
			}
			return signed(c, http.MethodPut, getPutObjectURL("", bucket, "archive-of-"+key+".tar"), archive.Bytes(), h)
		}},
	}

	writer1 := fanOutTestUser(t, bucket, "", `"s3:PutObject","s3:GetObject"`)
	bypasser := fanOutTestUser(t, bucket, "", `"s3:PutObject","s3:GetObject","s3:BypassGovernanceRetention"`)

	cases := []struct {
		name    string
		lock    string
		who     auth.Credentials
		headers map[string]string
		want    string // refused, denied or written
	}{
		{name: "over COMPLIANCE", lock: "COMPLIANCE", who: cred, want: "refused"},
		{name: "over COMPLIANCE with the bypass header", lock: "COMPLIANCE", who: cred, headers: bypass, want: "refused"},
		{name: "over legal hold", lock: "legal hold", who: cred, want: "refused"},
		{name: "over GOVERNANCE", lock: "GOVERNANCE", who: cred, want: "refused"},
		{name: "over GOVERNANCE, a writer without the bypass header", lock: "GOVERNANCE", who: writer1, want: "refused"},
		{name: "over GOVERNANCE, a writer without s3:BypassGovernanceRetention", lock: "GOVERNANCE", who: writer1, headers: bypass, want: "denied"},
		{name: "over GOVERNANCE, a writer with s3:BypassGovernanceRetention", lock: "GOVERNANCE", who: bypasser, headers: bypass, want: "written"},
		{name: "over GOVERNANCE, the root user with the bypass header", lock: "GOVERNANCE", who: cred, headers: bypass, want: "written"},
		{name: "over expired GOVERNANCE", lock: "expired", who: writer1, want: "written"},
		{name: "over an unlocked version", lock: "", who: writer1, want: "written"},
	}
	for _, w := range writers {
		for i, c := range cases {
			name := fmt.Sprintf("%s: %s: %s", instance, w.name, c.name)
			key := fmt.Sprintf("v-%s-%d", strings.ToLower(w.name), i)
			vid := seed(key, "locked", locks[c.lock])
			seed(key, "latest", nil) // the named version is not the latest
			before := state(key)
			rec := w.write(c.who, key, vid, "overwrite", c.headers)
			after := state(key)
			t.Logf("%s: HTTP %d", name, rec.Code)

			switch c.want {
			case "refused", "denied":
				ok := refused(rec)
				if c.want == "denied" {
					ok = denied(rec)
				}
				if !ok || after != before {
					t.Errorf("%s: HTTP %d %s, want %s and unchanged:\n before %s\n after  %s", name, rec.Code, rec.Body.String(), c.want, before, after)
				}
			case "written":
				if rec.Code != http.StatusOK {
					t.Errorf("%s: HTTP %d %s, want 200", name, rec.Code, rec.Body.String())
					continue
				}
				if w.startsOnly {
					continue
				}
				// The same version id, now with the new data; the lock it had stays.
				wantHead := fmt.Sprintf("%s %q", vid, "overwrite")
				if !strings.Contains(after, wantHead) || strings.Count(after, ";") != strings.Count(before, ";") {
					t.Errorf("%s: want version %s replaced in place:\n before %s\n after  %s", name, vid, before, after)
				}
				if c.lock == "GOVERNANCE" && !strings.Contains(after, wantHead+" x-amz-object-lock-mode=GOVERNANCE") {
					t.Errorf("%s: the replaced version lost its lock:\n after %s", name, after)
				}
			}
		}
	}
}
