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

// Requests marked as replicas that name an existing version (fork note 191).
// Under COMPLIANCE retention and legal hold the version keeps its data and
// is not deleted, for every caller including the root user; a copy of the
// version onto itself is written, keeps the lock it does not change and
// cannot weaken COMPLIANCE. GOVERNANCE is left to the source.
func TestObjectLockReplica(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testObjectLockReplica,
		makeBucketOptions: MakeBucketOptions{LockEnabled: true, VersioningEnabled: true},
	})
}

func testObjectLockReplica(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	future := UTCNow().Add(24 * time.Hour).Format(time.RFC3339)
	later := UTCNow().Add(48 * time.Hour).Format(time.RFC3339)
	sooner := UTCNow().Add(2 * time.Minute).Format(time.RFC3339)
	past := UTCNow().Add(-24 * time.Hour).Format(time.RFC3339)
	locks := map[string]map[string]string{
		"COMPLIANCE": {"x-amz-object-lock-mode": "COMPLIANCE", "x-amz-object-lock-retain-until-date": future},
		"GOVERNANCE": {"x-amz-object-lock-mode": "GOVERNANCE", "x-amz-object-lock-retain-until-date": future},
		"legal hold": {"x-amz-object-lock-legal-hold": "ON"},
		"expired":    {"x-amz-object-lock-mode": "COMPLIANCE", "x-amz-object-lock-retain-until-date": past},
		"":           nil,
	}
	replica := map[string]string{xhttp.AmzBucketReplicationStatus: "REPLICA", xhttp.MinIOSourceReplicationRequest: "true"}
	with := func(extra map[string]string) map[string]string {
		h := map[string]string{}
		for k, v := range replica {
			h[k] = v
		}
		for k, v := range extra {
			h[k] = v
		}
		return h
	}
	newer := UTCNow().Format(time.RFC3339Nano)
	older := UTCNow().Add(-time.Hour).Format(time.RFC3339Nano)

	serve := func(req *http.Request, err error) *httptest.ResponseRecorder {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	signed := func(c auth.Credentials, method, target string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
		return serve(newTestSignedRequestV4(method, target, int64(len(body)), bytes.NewReader(body), c.AccessKey, c.SecretKey, headers))
	}
	withVersion := func(target, vid string) string {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		return target + sep + "versionId=" + url.QueryEscape(vid)
	}
	// seed stores a version that is not the latest and returns its id.
	seed := func(key string, lock map[string]string) string {
		t.Helper()
		put := func(data string, lock map[string]string) string {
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
		vid := put("locked", lock)
		put("latest", nil)
		return vid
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
			if !oi.DeleteMarker {
				if err := GetObject(ctx, obj, bucket, key, 0, oi.Size, &data, "", ObjectOptions{VersionID: oi.VersionID}); err != nil {
					t.Fatal(err)
				}
			}
			var lock []string
			for k, v := range oi.UserDefined {
				if strings.HasPrefix(strings.ToLower(k), "x-amz-object-lock") {
					// A date the server writes has milliseconds.
					lock = append(lock, strings.ToLower(k)+"="+strings.Replace(v, ".000Z", "Z", 1))
				}
			}
			sort.Strings(lock)
			out = append(out, fmt.Sprintf("%s %q %s", oi.VersionID, data.String(), strings.Join(lock, " ")))
		}
		return strings.Join(out, "; ")
	}
	version := func(key, vid string) string {
		for v := range strings.SplitSeq(state(key), "; ") {
			if strings.HasPrefix(v, vid+" ") {
				return v
			}
		}
		return ""
	}
	lockedErr := errorCodes.ToAPIErr(ErrObjectLocked)
	refused := func(rec *httptest.ResponseRecorder) bool {
		var apiErr APIErrorResponse
		_ = xml.Unmarshal(rec.Body.Bytes(), &apiErr)
		return rec.Code == lockedErr.HTTPStatusCode && apiErr.Message == lockedErr.Description
	}

	// The target user of docs/bucket/replication/README.md, without lock
	// rights, and the one of the docs site, with them.
	replActions := `"s3:GetObject","s3:GetObjectVersion","s3:PutObject","s3:DeleteObject","s3:ReplicateObject","s3:ReplicateDelete"`
	repl := fanOutTestUser(t, bucket, "", replActions)
	replDoc := fanOutTestUser(t, bucket, "", replActions+`,"s3:PutObjectRetention","s3:PutObjectLegalHold"`)

	type op struct {
		name string
		// kind: "data" writes other data into the version, "self" copies the
		// version onto itself, "delete" deletes it.
		kind       string
		startsOnly bool
		do         func(c auth.Credentials, key, vid string, headers map[string]string) *httptest.ResponseRecorder
	}
	// selfCopy copies a version onto itself as replication does: the tagging
	// directive REPLACE, the metadata directive COPY (minio-go Core.CopyObject).
	selfCopy := func(c auth.Credentials, key, vid string, headers map[string]string) *httptest.ResponseRecorder {
		h := map[string]string{
			xhttp.AmzCopySource:   "/" + bucket + "/" + key + "?versionId=" + url.QueryEscape(vid),
			xhttp.AmzTagDirective: "REPLACE",
		}
		for k, v := range headers {
			h[k] = v
		}
		return signed(c, http.MethodPut, withVersion(getPutObjectURL("", bucket, key), vid), nil, h)
	}
	ops := []op{
		{name: "PUT", kind: "data", do: func(c auth.Credentials, key, vid string, h map[string]string) *httptest.ResponseRecorder {
			return signed(c, http.MethodPut, withVersion(getPutObjectURL("", bucket, key), vid), []byte("overwrite"), h)
		}},
		{name: "CopyObject from another object", kind: "data", do: func(c auth.Credentials, key, vid string, h map[string]string) *httptest.ResponseRecorder {
			source := "source-of-" + key
			if _, err := obj.PutObject(ctx, bucket, source, mustGetPutObjReader(t, strings.NewReader("overwrite"), 9, "", ""), ObjectOptions{Versioned: true}); err != nil {
				t.Fatal(err)
			}
			hh := map[string]string{xhttp.AmzCopySource: "/" + bucket + "/" + source}
			for k, v := range h {
				hh[k] = v
			}
			return signed(c, http.MethodPut, withVersion(getPutObjectURL("", bucket, key), vid), nil, hh)
		}},
		{name: "CreateMultipartUpload", kind: "data", startsOnly: true, do: func(c auth.Credentials, key, vid string, h map[string]string) *httptest.ResponseRecorder {
			return signed(c, http.MethodPost, withVersion(getNewMultipartURL("", bucket, key), vid), nil, h)
		}},
		{name: "extract", kind: "data", do: func(c auth.Credentials, key, vid string, h map[string]string) *httptest.ResponseRecorder {
			var archive bytes.Buffer
			tw := tar.NewWriter(&archive)
			hdr := &tar.Header{
				Name: key, Mode: 0o600, Size: 9, Typeflag: tar.TypeReg,
				Format: tar.FormatPAX, PAXRecords: map[string]string{"minio.versionId": vid},
			}
			if err := tw.WriteHeader(hdr); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write([]byte("overwrite")); err != nil {
				t.Fatal(err)
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			hh := map[string]string{xhttp.AmzSnowballExtract: "true"}
			for k, v := range h {
				hh[k] = v
			}
			return signed(c, http.MethodPut, getPutObjectURL("", bucket, "archive-of-"+key+".tar"), archive.Bytes(), hh)
		}},
		{name: "CopyObject of the version onto itself", kind: "self", do: selfCopy},
		{name: "CopyObject of the version onto itself, metadata REPLACE", kind: "self", do: func(c auth.Credentials, key, vid string, h map[string]string) *httptest.ResponseRecorder {
			hh := map[string]string{xhttp.AmzMetadataDirective: "REPLACE"}
			for k, v := range h {
				hh[k] = v
			}
			return selfCopy(c, key, vid, hh)
		}},
		{name: "DELETE", kind: "delete", do: func(c auth.Credentials, key, vid string, h map[string]string) *httptest.ResponseRecorder {
			return signed(c, http.MethodDelete, withVersion(getDeleteObjectURL("", bucket, key), vid), nil, h)
		}},
		{name: "DELETE as a delete marker", kind: "delete", do: func(c auth.Credentials, key, vid string, h map[string]string) *httptest.ResponseRecorder {
			hh := map[string]string{xhttp.MinIOSourceDeleteMarker: "true"}
			for k, v := range h {
				hh[k] = v
			}
			return signed(c, http.MethodDelete, withVersion(getDeleteObjectURL("", bucket, key), vid), nil, hh)
		}},
	}

	n := 0
	for _, who := range []struct {
		name string
		cred auth.Credentials
	}{{"root", cred}, {"replication user", repl}} {
		for _, o := range ops {
			for _, lock := range []string{"COMPLIANCE", "legal hold", "GOVERNANCE", "expired", ""} {
				n++
				name := fmt.Sprintf("%s: %s: %s over %q", instance, who.name, o.name, lock)
				key := fmt.Sprintf("r-%d", n)
				vid := seed(key, locks[lock])
				before, beforeVersion := state(key), version(key, vid)
				rec := o.do(who.cred, key, vid, replica)
				after, afterVersion := state(key), version(key, vid)
				t.Logf("%s: HTTP %d", name, rec.Code)
				locked := lock == "COMPLIANCE" || lock == "legal hold"
				switch {
				case o.kind == "self":
					if rec.Code != http.StatusOK || afterVersion != beforeVersion {
						t.Errorf("%s: HTTP %d %s, want 200 and the version as it was:\n before %s\n after  %s", name, rec.Code, rec.Body.String(), beforeVersion, afterVersion)
					}
				case locked:
					if !refused(rec) || after != before {
						t.Errorf("%s: HTTP %d %s, want refused and unchanged:\n before %s\n after  %s", name, rec.Code, rec.Body.String(), before, after)
					}
				case o.kind == "delete":
					if (rec.Code != http.StatusOK && rec.Code != http.StatusNoContent) || afterVersion != "" {
						t.Errorf("%s: HTTP %d %s, want the version deleted:\n after %s", name, rec.Code, rec.Body.String(), after)
					}
				default:
					if rec.Code != http.StatusOK {
						t.Errorf("%s: HTTP %d %s, want 200", name, rec.Code, rec.Body.String())
						continue
					}
					if o.startsOnly {
						continue
					}
					if !strings.HasPrefix(afterVersion, fmt.Sprintf("%s %q", vid, "overwrite")) {
						t.Errorf("%s: want version %s written in place:\n after %s", name, vid, after)
					}
					// A replica keeps the lock it does not set.
					if lock == "GOVERNANCE" && !strings.Contains(afterVersion, "x-amz-object-lock-mode=GOVERNANCE") {
						t.Errorf("%s: the version lost its lock:\n after %s", name, afterVersion)
					}
				}
			}
		}
	}

	// A delete marker a replica creates over a locked latest version.
	lockedLatest := map[string]string{}
	for k, v := range locks["COMPLIANCE"] {
		lockedLatest[k] = v
	}
	oi, err := obj.PutObject(ctx, bucket, "marker-over-locked", mustGetPutObjReader(t, strings.NewReader("locked"), 6, "", ""), ObjectOptions{Versioned: true, UserDefined: lockedLatest})
	if err != nil {
		t.Fatal(err)
	}
	latest := oi.VersionID
	marker := mustGetUUID()
	rec := signed(repl, http.MethodDelete, withVersion(getDeleteObjectURL("", bucket, "marker-over-locked"), marker), nil, with(map[string]string{xhttp.MinIOSourceDeleteMarker: "true"}))
	if rec.Code != http.StatusNoContent && rec.Code != http.StatusOK || !strings.Contains(state("marker-over-locked"), latest+` "locked"`) {
		t.Errorf("%s: replica delete marker over a locked version: HTTP %d %s, want written and the version kept:\n %s", instance, rec.Code, rec.Body.String(), state("marker-over-locked"))
	}

	// Lock changes carried by a copy of a COMPLIANCE version onto itself.
	stamped := func(lock map[string]string) map[string]string {
		l := map[string]string{ReservedMetadataPrefixLower + ObjectLockRetentionTimestamp: UTCNow().Add(-30 * time.Minute).Format(time.RFC3339Nano)}
		for k, v := range lock {
			l[k] = v
		}
		return l
	}
	lockChanges := []struct {
		name    string
		who     auth.Credentials
		lock    map[string]string
		headers map[string]string
		want    string // refused, denied, or the lock the version has after
	}{
		{
			name: "COMPLIANCE changed to GOVERNANCE", who: cred, lock: locks["COMPLIANCE"], want: "refused",
			headers: map[string]string{xhttp.AmzObjectLockMode: "GOVERNANCE", xhttp.AmzObjectLockRetainUntilDate: future, xhttp.MinIOSourceObjectRetentionTimestamp: newer},
		},
		{
			name: "COMPLIANCE shortened", who: cred, lock: locks["COMPLIANCE"], want: "refused",
			headers: map[string]string{xhttp.AmzObjectLockMode: "COMPLIANCE", xhttp.AmzObjectLockRetainUntilDate: sooner, xhttp.MinIOSourceObjectRetentionTimestamp: newer},
		},
		{
			name: "COMPLIANCE shortened, the docs-site user", who: replDoc, lock: locks["COMPLIANCE"], want: "refused",
			headers: map[string]string{xhttp.AmzObjectLockMode: "COMPLIANCE", xhttp.AmzObjectLockRetainUntilDate: sooner, xhttp.MinIOSourceObjectRetentionTimestamp: newer},
		},
		{
			name: "COMPLIANCE extended", who: replDoc, lock: stamped(locks["COMPLIANCE"]), want: "x-amz-object-lock-mode=COMPLIANCE x-amz-object-lock-retain-until-date=" + later,
			headers: map[string]string{xhttp.AmzObjectLockMode: "COMPLIANCE", xhttp.AmzObjectLockRetainUntilDate: later, xhttp.MinIOSourceObjectRetentionTimestamp: newer},
		},
		{
			name: "COMPLIANCE extended, an older source time", who: replDoc, lock: stamped(locks["COMPLIANCE"]), want: "x-amz-object-lock-mode=COMPLIANCE x-amz-object-lock-retain-until-date=" + future,
			headers: map[string]string{xhttp.AmzObjectLockMode: "COMPLIANCE", xhttp.AmzObjectLockRetainUntilDate: later, xhttp.MinIOSourceObjectRetentionTimestamp: older},
		},
		{
			name: "COMPLIANCE extended, no source time", who: replDoc, lock: locks["COMPLIANCE"], want: "x-amz-object-lock-mode=COMPLIANCE x-amz-object-lock-retain-until-date=" + future,
			headers: map[string]string{xhttp.AmzObjectLockMode: "COMPLIANCE", xhttp.AmzObjectLockRetainUntilDate: later},
		},
		{
			name: "legal hold released, the README user", who: repl, lock: locks["legal hold"], want: "denied",
			headers: map[string]string{xhttp.AmzObjectLockLegalHold: "OFF", xhttp.MinIOSourceObjectLegalHoldTimestamp: newer},
		},
		{
			name: "legal hold released, the docs-site user", who: replDoc, lock: locks["legal hold"], want: "x-amz-object-lock-legal-hold=OFF",
			headers: map[string]string{xhttp.AmzObjectLockLegalHold: "OFF", xhttp.MinIOSourceObjectLegalHoldTimestamp: newer},
		},
		{
			name: "GOVERNANCE shortened, the docs-site user", who: replDoc, lock: locks["GOVERNANCE"], want: "x-amz-object-lock-mode=GOVERNANCE x-amz-object-lock-retain-until-date=" + sooner,
			headers: map[string]string{xhttp.AmzObjectLockMode: "GOVERNANCE", xhttp.AmzObjectLockRetainUntilDate: sooner, xhttp.MinIOSourceObjectRetentionTimestamp: newer},
		},
	}
	for i, c := range lockChanges {
		name := fmt.Sprintf("%s: copy onto itself: %s", instance, c.name)
		key := fmt.Sprintf("lock-%d", i)
		vid := seed(key, c.lock)
		before := version(key, vid)
		rec := selfCopy(c.who, key, vid, with(c.headers))
		after := version(key, vid)
		t.Logf("%s: HTTP %d", name, rec.Code)
		switch c.want {
		case "refused":
			if !refused(rec) || after != before {
				t.Errorf("%s: HTTP %d %s, want refused and unchanged:\n before %s\n after  %s", name, rec.Code, rec.Body.String(), before, after)
			}
		case "denied":
			if rec.Code != http.StatusForbidden || after != before {
				t.Errorf("%s: HTTP %d %s, want 403 and unchanged:\n before %s\n after  %s", name, rec.Code, rec.Body.String(), before, after)
			}
		default:
			if rec.Code != http.StatusOK || !strings.HasSuffix(after, fmt.Sprintf("%q %s", "locked", c.want)) {
				t.Errorf("%s: HTTP %d %s, want the data kept and the lock %q:\n before %s\n after  %s", name, rec.Code, rec.Body.String(), c.want, before, after)
			}
		}
	}
}
