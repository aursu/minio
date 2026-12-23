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
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio/internal/auth"
	objectlock "github.com/minio/minio/internal/bucket/object/lock"
	"github.com/minio/minio/internal/crypto"
	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/minio/internal/kms"
)

// A key that ends in "/" has only the null version, so a second write
// replaces it in place. Under retention or legal hold that write is refused,
// except an empty marker over an empty marker without legal hold, when the
// retention of the new marker is not weaker than that of the existing one.
func TestDirObjectLock(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testDirObjectLock,
		makeBucketOptions: MakeBucketOptions{LockEnabled: true, VersioningEnabled: true},
	})
}

func testDirObjectLock(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	region := globalSite.Region()
	future := UTCNow().Add(24 * time.Hour).Format(time.RFC3339)
	past := UTCNow().Add(-24 * time.Hour).Format(time.RFC3339)
	locks := map[string]map[string]string{
		"COMPLIANCE": {"x-amz-object-lock-mode": "COMPLIANCE", "x-amz-object-lock-retain-until-date": future},
		"GOVERNANCE": {"x-amz-object-lock-mode": "GOVERNANCE", "x-amz-object-lock-retain-until-date": future},
		"legal hold": {"x-amz-object-lock-legal-hold": "ON"},
		"expired":    {"x-amz-object-lock-mode": "COMPLIANCE", "x-amz-object-lock-retain-until-date": past},
	}

	// A bucket with default retention and one without Object Lock.
	short := bucket[:min(len(bucket), 20)]
	retained, unlocked := "retained-"+short, "unlocked-"+short
	if err := obj.MakeBucket(ctx, retained, MakeBucketOptions{LockEnabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := globalBucketMetadataSys.Update(ctx, retained, objectLockConfig,
		[]byte(`<ObjectLockConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention><Mode>COMPLIANCE</Mode><Days>1</Days></DefaultRetention></Rule></ObjectLockConfiguration>`)); err != nil {
		t.Fatal(err)
	}
	if err := obj.MakeBucket(ctx, unlocked, MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}

	serve := func(req *http.Request, err error) *httptest.ResponseRecorder {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	signed := func(target string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		return serve(newTestSignedRequestV4(http.MethodPut, target, int64(len(body)), bytes.NewReader(body), cred.AccessKey, cred.SecretKey, headers))
	}
	// seed stores the object as putOpts would: a key ending in "/" gets
	// the null version.
	seed := func(b, key string, data []byte, lock map[string]string) {
		t.Helper()
		opts := ObjectOptions{Versioned: globalBucketVersioningSys.PrefixEnabled(b, key), UserDefined: map[string]string{}}
		for k, v := range lock {
			opts.UserDefined[k] = v
		}
		if isDirObject(key) {
			opts.VersionID = nullVersionID
		}
		if _, err := obj.PutObject(ctx, b, key, mustGetPutObjReader(t, bytes.NewReader(data), int64(len(data)), "", ""), opts); err != nil {
			t.Fatalf("%s: seeding %s/%s: %v", instance, b, key, err)
		}
	}
	type version struct{ id, etag, data, lock string }
	versions := func(b, key string) []version {
		t.Helper()
		key = decodeDirObject(key) // "x__XLDIR__" names the object "x/"
		res, err := obj.ListObjectVersions(ctx, b, key, "", "", "", 100)
		if err != nil {
			t.Fatal(err)
		}
		var out []version
		for _, oi := range res.Objects {
			if oi.Name != key {
				continue
			}
			var data bytes.Buffer
			if oi.Size > 0 {
				if err := GetObject(ctx, obj, b, key, 0, oi.Size, &data, "", ObjectOptions{VersionID: oi.VersionID}); err != nil {
					t.Fatal(err)
				}
			}
			var lock []string
			for k, v := range oi.UserDefined {
				if strings.Contains(strings.ToLower(k), "object-lock") {
					lock = append(lock, strings.ToLower(k)+"="+v)
				}
			}
			sort.Strings(lock)
			out = append(out, version{oi.VersionID, oi.ETag + " " + oi.ModTime.Format(time.RFC3339Nano), data.String(), strings.Join(lock, " ")})
		}
		return out
	}
	lockedErr := errorCodes.ToAPIErr(ErrObjectLocked)
	invalidNameErr := errorCodes.ToAPIErr(ErrInvalidObjectName)
	refused := func(rec *httptest.ResponseRecorder) bool {
		var apiErr APIErrorResponse
		_ = xml.Unmarshal(rec.Body.Bytes(), &apiErr)
		return rec.Code == lockedErr.HTTPStatusCode && apiErr.Message == lockedErr.Description
	}
	// base is key without what marks it as a directory object.
	base := func(key string) string {
		return strings.TrimSuffix(strings.TrimSuffix(key, "/"), globalDirSuffix)
	}
	postForm := func(b, key string, data []byte, fanOut bool) *httptest.ResponseRecorder {
		t.Helper()
		now := UTCNow()
		policyDoc := buildGenericPolicy(now, cred.AccessKey, region, b, "form", false)
		form := map[string]string{"key": key}
		if fanOut {
			policyDoc = fanOutPolicyDoc(policyDoc, "form")
			form = map[string]string{"x-minio-fanout-list": fanOutTestList(t, minio.PutObjectFanOutEntry{Key: key})}
		} else {
			policyDoc = bytes.Replace(policyDoc, []byte(`["eq", "$key", "form/upload.txt"]`), []byte(`["starts-with", "$key", ""]`), 1)
		}
		return serve(newPostRequestV4Generic("", b, "form", data, cred.AccessKey, cred.SecretKey, region, now, policyDoc, form, true, false, false))
	}

	type writer struct {
		name  string
		write func(b, key string, data []byte) *httptest.ResponseRecorder
		// An archive writes a key ending in "/" only as an empty directory entry.
		emptyDirOnly bool
		// A fan-out entry does not take the null version, so a key ending
		// in "/" is refused as a name (fork note 229); until then it added
		// a version beside the locked one.
		refusesDirKey bool
	}
	writers := []writer{
		{name: "PUT", write: func(b, key string, data []byte) *httptest.ResponseRecorder {
			return signed(getPutObjectURL("", b, key), data, nil)
		}},
		{name: "streaming PUT", write: func(b, key string, data []byte) *httptest.ResponseRecorder {
			return serve(newTestStreamingSignedRequest(http.MethodPut, getPutObjectURL("", b, key), int64(len(data)), 64*1024, bytes.NewReader(data), cred.AccessKey, cred.SecretKey))
		}},
		{name: "CopyObject", write: func(b, key string, data []byte) *httptest.ResponseRecorder {
			source := "source-of-" + base(key)
			seed(b, source, data, nil)
			return signed(getPutObjectURL("", b, key), nil, map[string]string{xhttp.AmzCopySource: "/" + b + "/" + source})
		}},
		{name: "POST form", write: func(b, key string, data []byte) *httptest.ResponseRecorder {
			return postForm(b, key, data, false)
		}},
		{name: "POST fan-out", refusesDirKey: true, write: func(b, key string, data []byte) *httptest.ResponseRecorder {
			return postForm(b, key, data, true)
		}},
		{name: "extract", emptyDirOnly: true, write: func(b, key string, data []byte) *httptest.ResponseRecorder {
			var archive bytes.Buffer
			tw := tar.NewWriter(&archive)
			hdr := &tar.Header{Name: key, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg}
			if strings.HasSuffix(key, "/") {
				hdr.Typeflag = tar.TypeDir
			}
			if err := tw.WriteHeader(hdr); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write(data); err != nil {
				t.Fatal(err)
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			return signed(getPutObjectURL("", b, "archive-of-"+base(key)+".tar"), archive.Bytes(), map[string]string{xhttp.AmzSnowballExtract: "true"})
		}},
	}

	cases := []struct {
		name     string
		bucket   string
		key      string // %s is the writer; a key ending in "/" is a directory object
		lock     string
		old, new string
		refused  bool
		// the key is refused as a name before any lock is read (fork note 215)
		invalidName bool
		// what the key holds after an allowed write
		wantVersions int
		wantLock     string
	}{
		{name: "data over COMPLIANCE data", bucket: bucket, key: "c-%s/", lock: "COMPLIANCE", old: "locked", new: "overwrite", refused: true},
		{name: "data over GOVERNANCE data", bucket: bucket, key: "g-%s/", lock: "GOVERNANCE", old: "locked", new: "overwrite", refused: true},
		{name: "data over legal hold data", bucket: bucket, key: "h-%s/", lock: "legal hold", old: "locked", new: "overwrite", refused: true},
		{name: "empty over COMPLIANCE data", bucket: bucket, key: "ce-%s/", lock: "COMPLIANCE", old: "locked", new: "", refused: true},
		{name: "empty over GOVERNANCE data", bucket: bucket, key: "ge-%s/", lock: "GOVERNANCE", old: "locked", new: "", refused: true},
		{name: "data over an empty COMPLIANCE marker", bucket: bucket, key: "ec-%s/", lock: "COMPLIANCE", old: "", new: "overwrite", refused: true},
		{name: "empty over an empty legal hold marker", bucket: bucket, key: "eh-%s/", lock: "legal hold", old: "", new: "", refused: true},
		// The new marker would have no lock: data could follow it.
		{name: "empty over an empty COMPLIANCE marker, no new lock", bucket: bucket, key: "ee-%s/", lock: "COMPLIANCE", old: "", new: "", refused: true},
		// isDirObject takes this literal name for the object "a-.../";
		// the S3 API refuses it as a key.
		{name: "data over COMPLIANCE data, by the stored name", bucket: bucket, key: "a-%s" + globalDirSuffix, lock: "COMPLIANCE", old: "locked", new: "overwrite", invalidName: true},
		{name: "empty over an empty marker, default retention", bucket: retained, key: "er-%s/", lock: "COMPLIANCE", old: "", new: "", wantVersions: 1, wantLock: "x-amz-object-lock-mode=COMPLIANCE"},
		{name: "data over expired retention", bucket: bucket, key: "x-%s/", lock: "expired", old: "locked", new: "overwrite", wantVersions: 1},
		{name: "data over an unlocked directory object", bucket: bucket, key: "u-%s/", old: "first", new: "overwrite", wantVersions: 1},
		{name: "normal key under COMPLIANCE", bucket: bucket, key: "n-%s", lock: "COMPLIANCE", old: "locked", new: "overwrite", wantVersions: 2},
		{name: "bucket without Object Lock", bucket: unlocked, key: "p-%s/", old: "first", new: "overwrite", wantVersions: 1},
	}
	for _, w := range writers {
		for _, c := range cases {
			key := fmt.Sprintf(c.key, strings.ReplaceAll(strings.ToLower(w.name), " ", "-"))
			if w.emptyDirOnly && strings.HasSuffix(key, "/") && c.new != "" {
				continue
			}
			if w.refusesDirKey && strings.HasSuffix(key, "/") {
				c.invalidName = true
			}
			name := fmt.Sprintf("%s: %s: %s", instance, w.name, c.name)
			seed(c.bucket, key, []byte(c.old), locks[c.lock])
			before := versions(c.bucket, key)
			rec := w.write(c.bucket, key, []byte(c.new))
			after := versions(c.bucket, key)
			t.Logf("%s: HTTP %d, %d version(s) after", name, rec.Code, len(after))

			if c.invalidName {
				if !strings.Contains(rec.Body.String(), "<Code>"+invalidNameErr.Code+"</Code>") {
					t.Errorf("%s: HTTP %d %s, want %d %s", name, rec.Code, rec.Body.String(), invalidNameErr.HTTPStatusCode, invalidNameErr.Code)
				}
				if fmt.Sprint(after) != fmt.Sprint(before) {
					t.Errorf("%s: the locked version changed:\n before %q\n after  %q", name, before, after)
				}
				continue
			}
			if c.refused {
				if !refused(rec) {
					t.Errorf("%s: HTTP %d %s, want %d %q", name, rec.Code, rec.Body.String(), lockedErr.HTTPStatusCode, lockedErr.Description)
				}
				if fmt.Sprint(after) != fmt.Sprint(before) {
					t.Errorf("%s: the locked version changed:\n before %q\n after  %q", name, before, after)
				}
				continue
			}
			if rec.Code >= http.StatusMultipleChoices {
				t.Errorf("%s: HTTP %d %s, want success", name, rec.Code, rec.Body.String())
				continue
			}
			if len(after) != c.wantVersions || after[0].data != c.new || !strings.Contains(after[0].lock, c.wantLock) {
				t.Errorf("%s: got %q, want %d version(s), the latest with data %q and lock %q", name, after, c.wantVersions, c.new, c.wantLock)
			}
			if c.wantVersions == 2 && fmt.Sprint(after[1]) != fmt.Sprint(before[0]) {
				t.Errorf("%s: the locked version changed:\n before %q\n after  %q", name, before[0], after[1])
			}
		}
	}

	// The governance bypass header does not open a write, for a caller
	// who holds s3:BypassGovernanceRetention too (the root user here).
	seed(bucket, "bypass/", []byte("locked"), locks["GOVERNANCE"])
	before := versions(bucket, "bypass/")
	if rec := signed(getPutObjectURL("", bucket, "bypass/"), []byte("overwrite"), map[string]string{xhttp.AmzObjectLockBypassGovernance: "true"}); !refused(rec) {
		t.Errorf("%s: PUT with the bypass header: HTTP %d %s, want %q", instance, rec.Code, rec.Body.String(), lockedErr.Description)
	}
	if after := versions(bucket, "bypass/"); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("%s: PUT with the bypass header changed the locked version: %q", instance, after)
	}

	// A copy onto itself that replaces the metadata takes the
	// metadata-only path: it would drop the lock of a version with data.
	seed(bucket, "self/", []byte("locked"), locks["COMPLIANCE"])
	before = versions(bucket, "self/")
	if rec := signed(getPutObjectURL("", bucket, "self/"), nil, map[string]string{
		xhttp.AmzCopySource: "/" + bucket + "/self/", xhttp.AmzMetadataDirective: "REPLACE",
	}); !refused(rec) {
		t.Errorf("%s: copy onto itself: HTTP %d %s, want %q", instance, rec.Code, rec.Body.String(), lockedErr.Description)
	}
	if after := versions(bucket, "self/"); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("%s: copy onto itself changed the locked version:\n before %q\n after  %q", instance, before, after)
	}

	// The exception keeps the lock: an empty marker replaces an empty
	// locked one only when its own lock is not weaker, so that no data
	// can follow it. The requests have s3:PutObject and, for the
	// headers, s3:PutObjectRetention (the root user).
	hour := func(h int) string { return UTCNow().Add(time.Duration(h) * time.Hour).Format(time.RFC3339) }
	retain := func(mode string, hours int) map[string]string {
		return map[string]string{xhttp.AmzObjectLockMode: mode, xhttp.AmzObjectLockRetainUntilDate: hour(hours)}
	}
	for _, c := range []struct {
		name, key, old string
		headers        map[string]string
		allowed        bool
	}{
		{"no lock", "keep-none/", "COMPLIANCE", nil, false},
		{"an earlier date", "keep-earlier/", "COMPLIANCE", retain("COMPLIANCE", 1), false},
		{"GOVERNANCE over COMPLIANCE", "keep-weaker/", "COMPLIANCE", retain("GOVERNANCE", 48), false},
		{"legal hold only", "keep-hold/", "COMPLIANCE", map[string]string{xhttp.AmzObjectLockLegalHold: "ON"}, false},
		{"a later date", "keep-later/", "COMPLIANCE", retain("COMPLIANCE", 48), true},
		// The stored date itself: not earlier, so allowed.
		{"the same date", "keep-equal/", "COMPLIANCE", map[string]string{xhttp.AmzObjectLockMode: "COMPLIANCE", xhttp.AmzObjectLockRetainUntilDate: future}, true},
		{"COMPLIANCE over GOVERNANCE", "keep-stronger/", "GOVERNANCE", retain("COMPLIANCE", 48), true},
	} {
		seed(bucket, c.key, nil, locks[c.old])
		before := versions(bucket, c.key)
		rec := signed(getPutObjectURL("", bucket, c.key), nil, c.headers)
		after := versions(bucket, c.key)
		switch {
		case c.allowed:
			// Written anew (ETag and time are one field), with the lock asked for.
			want, _ := time.Parse(time.RFC3339, c.headers[xhttp.AmzObjectLockRetainUntilDate])
			oi, err := obj.GetObjectInfo(ctx, bucket, c.key, ObjectOptions{VersionID: nullVersionID})
			got := objectlock.GetObjectRetentionMeta(oi.UserDefined)
			if err != nil || rec.Code != http.StatusOK || len(after) != 1 || after[0].etag == before[0].etag ||
				got.Mode != objectlock.RetCompliance || want.IsZero() || !got.RetainUntilDate.Equal(want) {
				t.Errorf("%s: empty marker with %s over a %s marker: HTTP %d %s (%v), want written and COMPLIANCE until %v:\n before %q\n after  %q", instance, c.name, c.old, rec.Code, rec.Body.String(), err, want, before, after)
			}
		case !c.allowed && (!refused(rec) || fmt.Sprint(after) != fmt.Sprint(before)):
			t.Errorf("%s: empty marker with %s over a %s marker: HTTP %d %s, want refused and unchanged:\n before %q\n after  %q", instance, c.name, c.old, rec.Code, rec.Body.String(), before, after)
		}
		// Whatever the first write did, data must not follow it.
		if rec = signed(getPutObjectURL("", bucket, c.key), []byte("overwrite"), nil); !refused(rec) {
			t.Errorf("%s: data after an empty marker with %s: HTTP %d %s, %q, want refused", instance, c.name, rec.Code, rec.Body.String(), versions(bucket, c.key))
		}
	}
	// The same first step as a copy of the marker onto itself.
	seed(bucket, "keep-self/", nil, locks["COMPLIANCE"])
	before = versions(bucket, "keep-self/")
	if rec := signed(getPutObjectURL("", bucket, "keep-self/"), nil, map[string]string{
		xhttp.AmzCopySource: "/" + bucket + "/keep-self/", xhttp.AmzMetadataDirective: "REPLACE",
	}); !refused(rec) {
		t.Errorf("%s: copy of an empty locked marker onto itself: HTTP %d %s, want %q", instance, rec.Code, rec.Body.String(), lockedErr.Description)
	}
	if after := versions(bucket, "keep-self/"); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("%s: copy of an empty locked marker onto itself changed it:\n before %q\n after  %q", instance, before, after)
	}

	// A copy marked as a replication request, without a retention
	// timestamp of the source, keeps the lock the marker has (fork note
	// 191): the empty copy is the empty-over-empty case and the lock stays.
	// The lock that counts is the one stored, not the one computed. The
	// header needs a replication right; a caller without one gets 403.
	seed(retained, "request/", nil, locks["COMPLIANCE"])
	seed(retained, "request-source", nil, nil)
	before = versions(retained, "request/")
	copier := fanOutTestUser(t, retained, "", `"s3:PutObject","s3:GetObject"`)
	lockOf := func(vs []version) string {
		if len(vs) != 1 {
			return fmt.Sprint(vs)
		}
		return strings.ReplaceAll(vs[0].lock, ".000Z", "Z")
	}
	for _, c := range []struct {
		who  string
		cred auth.Credentials
	}{{"a user with s3:PutObject", copier}, {"the root user", cred}} {
		rec := serve(newTestSignedRequestV4(http.MethodPut, getPutObjectURL("", retained, "request/"), 0, nil, c.cred.AccessKey, c.cred.SecretKey, map[string]string{
			xhttp.AmzCopySource: "/" + retained + "/request-source", xhttp.MinIOSourceReplicationRequest: "true",
		}))
		after := versions(retained, "request/")
		if c.cred.AccessKey == copier.AccessKey {
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "<Code>AccessDenied</Code>") || fmt.Sprint(after) != fmt.Sprint(before) {
				t.Errorf("%s: copy as a replication request by %s over an empty locked marker: HTTP %d %s, want 403 and unchanged:\n before %q\n after  %q", instance, c.who, rec.Code, rec.Body.String(), before, after)
			}
			continue
		}
		if rec.Code != http.StatusOK || len(after) != 1 || after[0].data != "" || lockOf(after) != lockOf(before) {
			t.Errorf("%s: copy as a replication request by %s over an empty locked marker: HTTP %d %s, want written empty with the lock kept:\n before %q\n after  %q", instance, c.who, rec.Code, rec.Body.String(), before, after)
		}
	}
	if rec := signed(getPutObjectURL("", retained, "request/"), []byte("overwrite"), nil); !refused(rec) {
		t.Errorf("%s: data after a copy as a replication request: HTTP %d %s, want refused", instance, rec.Code, rec.Body.String())
	}

	// A streaming PUT that declares a decoded length of 0 and sends data,
	// where an empty marker may be written again: the declared size
	// decides, and the upload fails on the data it did not declare.
	seed(retained, "declared-empty/", nil, locks["COMPLIANCE"])
	before = versions(retained, "declared-empty/")
	payload := []byte("overwrite")
	req, err := newTestStreamingRequest(http.MethodPut, getPutObjectURL("", retained, "declared-empty/"), int64(len(payload)), 64*1024, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(xhttp.AmzDecodedContentLength, "0")
	now := UTCNow()
	signature, err := signStreamingRequest(req, cred.AccessKey, cred.SecretKey, now)
	if err != nil {
		t.Fatal(err)
	}
	rec := serve(assembleStreamingChunks(req, bytes.NewReader(payload), 64*1024, cred.SecretKey, signature, now))
	after := versions(retained, "declared-empty/")
	t.Logf("%s: streaming PUT with a declared length of 0: HTTP %d %s; before %q after %q", instance, rec.Code, rec.Body.String(), before, after)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "<Code>ExcessData</Code>") || fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("%s: streaming PUT with a declared length of 0: HTTP %d %s, want 400 ExcessData and the marker unchanged:\n before %q\n after  %q", instance, rec.Code, rec.Body.String(), before, after)
	}

	// Fail closed: an error other than "not found" from reading the
	// existing version refuses the write.
	nullOpts := ObjectOptions{VersionID: nullVersionID}
	failing := errors.New("drive read failed")
	stub := func(err error) GetObjectInfoFn {
		return func(context.Context, string, string, ObjectOptions) (ObjectInfo, error) { return ObjectInfo{}, err }
	}
	if err := checkDirObjectLock(ctx, bucket, "stub/", nullOpts, 0, objectlock.ObjectRetention{}, false, stub(failing)); !errors.Is(err, failing) {
		t.Errorf("%s: read error: got %v, want it returned", instance, err)
	}
	for _, notFound := range []error{ObjectNotFound{Bucket: bucket, Object: "stub/"}, VersionNotFound{Bucket: bucket, Object: "stub/"}} {
		if err := checkDirObjectLock(ctx, bucket, "stub/", nullOpts, 9, objectlock.ObjectRetention{}, false, stub(notFound)); err != nil {
			t.Errorf("%s: %T: got %v, want nil", instance, notFound, err)
		}
	}

	// The size of the new object decides over an empty locked marker: an
	// unknown size counts as not empty.
	marker := func(lock string) GetObjectInfoFn {
		return func(context.Context, string, string, ObjectOptions) (ObjectInfo, error) {
			return ObjectInfo{UserDefined: locks[lock]}, nil
		}
	}
	for _, c := range []struct {
		lock   string
		size   int64
		locked bool
	}{
		{"COMPLIANCE", -1, true},
		{"COMPLIANCE", 1, true},
		{"COMPLIANCE", 0, false},
		{"legal hold", 0, true},
		{"expired", -1, false},
	} {
		// The new object gets the lock the marker has.
		err := checkDirObjectLock(ctx, bucket, "stub/", nullOpts, c.size, objectlock.GetObjectRetentionMeta(locks[c.lock]), false, marker(c.lock))
		if _, locked := err.(ObjectLocked); locked != c.locked || (err != nil && !locked) {
			t.Errorf("%s: size %d over an empty %s marker: got %v, want locked %t", instance, c.size, c.lock, err, c.locked)
		}
	}

	// Writes marked as replicas: COMPLIANCE and legal hold refuse them, even
	// from the root user; GOVERNANCE is the source's (fork note 191).
	seed(bucket, "replica/", []byte("locked"), locks["COMPLIANCE"])
	before = versions(bucket, "replica/")
	user := fanOutTestUser(t, bucket, "", `"s3:PutObject"`)
	replicaPut := func(cred auth.Credentials, key string) *httptest.ResponseRecorder {
		body := []byte("overwrite")
		return serve(newTestSignedRequestV4(http.MethodPut, getPutObjectURL("", bucket, key), int64(len(body)), bytes.NewReader(body),
			cred.AccessKey, cred.SecretKey, map[string]string{xhttp.AmzBucketReplicationStatus: "REPLICA"}))
	}
	if rec := replicaPut(user, "replica/"); rec.Code != http.StatusForbidden {
		t.Errorf("%s: replica PUT without s3:ReplicateObject: HTTP %d, want 403", instance, rec.Code)
	}
	if after := versions(bucket, "replica/"); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("%s: replica PUT without s3:ReplicateObject changed the locked version: %q", instance, after)
	}
	if rec, after := replicaPut(cred, "replica/"), versions(bucket, "replica/"); !strings.Contains(rec.Body.String(), "<Code>InvalidRequest</Code>") || fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("%s: replica PUT by the root user over COMPLIANCE: HTTP %d %s, %q, want refused and unchanged", instance, rec.Code, rec.Body.String(), after)
	}
	seed(bucket, "replica-hold/", []byte("locked"), locks["legal hold"])
	before = versions(bucket, "replica-hold/")
	if rec, after := replicaPut(cred, "replica-hold/"), versions(bucket, "replica-hold/"); !strings.Contains(rec.Body.String(), "<Code>InvalidRequest</Code>") || fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("%s: replica PUT by the root user over legal hold: HTTP %d %s, %q, want refused and unchanged", instance, rec.Code, rec.Body.String(), after)
	}
	seed(bucket, "replica-gov/", []byte("locked"), locks["GOVERNANCE"])
	if rec, after := replicaPut(cred, "replica-gov/"), versions(bucket, "replica-gov/"); rec.Code != http.StatusOK || len(after) != 1 || after[0].data != "overwrite" {
		t.Errorf("%s: replica PUT by the root user over GOVERNANCE: HTTP %d %s, %q, want written", instance, rec.Code, rec.Body.String(), after)
	}
}

// An empty marker stored encrypted is still empty for the exception: its
// actual size decides.
func TestDirObjectLockEncryptedMarker(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testDirObjectLockEncryptedMarker,
		makeBucketOptions: MakeBucketOptions{LockEnabled: true, VersioningEnabled: true},
	})
}

func testDirObjectLockEncryptedMarker(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	KMS, err := kms.ParseSecretKey("dir-lock-test-key:" + base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	GlobalKMS = KMS
	defer func() { GlobalKMS = nil }()
	for config, doc := range map[string]string{
		bucketSSEConfig:  `<ServerSideEncryptionConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Rule><ApplyServerSideEncryptionByDefault><SSEAlgorithm>AES256</SSEAlgorithm></ApplyServerSideEncryptionByDefault></Rule></ServerSideEncryptionConfiguration>`,
		objectLockConfig: `<ObjectLockConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention><Mode>COMPLIANCE</Mode><Days>1</Days></DefaultRetention></Rule></ObjectLockConfiguration>`,
	} {
		if _, err = globalBucketMetadataSys.Update(ctx, bucket, config, []byte(doc)); err != nil {
			t.Fatal(err)
		}
	}
	put := func(body []byte) *httptest.ResponseRecorder {
		req, err := newTestSignedRequestV4(http.MethodPut, getPutObjectURL("", bucket, "encrypted/"), int64(len(body)), bytes.NewReader(body), cred.AccessKey, cred.SecretKey, nil)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	for i := 1; i <= 2; i++ {
		code := put(nil).Code
		oi, err := obj.GetObjectInfo(ctx, bucket, "encrypted/", ObjectOptions{VersionID: nullVersionID})
		if err != nil {
			t.Fatal(err)
		}
		if code != http.StatusOK || !crypto.S3.IsEncrypted(oi.UserDefined) || oi.UserDefined["x-amz-object-lock-mode"] != "COMPLIANCE" {
			t.Errorf("%s: PUT %d of an empty marker: HTTP %d, %v, want an encrypted locked marker", instance, i, code, oi.UserDefined)
		}
	}
	before, err := obj.GetObjectInfo(ctx, bucket, "encrypted/", ObjectOptions{VersionID: nullVersionID})
	if err != nil {
		t.Fatal(err)
	}
	rec := put([]byte("overwrite"))
	var apiErr APIErrorResponse
	_ = xml.Unmarshal(rec.Body.Bytes(), &apiErr)
	after, err := obj.GetObjectInfo(ctx, bucket, "encrypted/", ObjectOptions{VersionID: nullVersionID})
	if err != nil {
		t.Fatal(err)
	}
	if want := errorCodes.ToAPIErr(ErrObjectLocked); rec.Code != want.HTTPStatusCode || apiErr.Message != want.Description {
		t.Errorf("%s: data over the encrypted locked marker: HTTP %d %s, want %q", instance, rec.Code, rec.Body.String(), want.Description)
	}
	if after.ETag != before.ETag || !after.ModTime.Equal(before.ModTime) || after.Size != before.Size || fmt.Sprint(after.UserDefined) != fmt.Sprint(before.UserDefined) {
		t.Errorf("%s: data over the encrypted locked marker changed it:\n before %v %v\n after  %v %v", instance, before.ModTime, before.UserDefined, after.ModTime, after.UserDefined)
	}
}

// DeleteObjects must read the null version of a key that ends in "/" before
// it decides on the lock, and must not decide with what it read for the
// entry before.
func TestDirObjectLockDeleteObjects(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testDirObjectLockDeleteObjects,
		makeBucketOptions: MakeBucketOptions{LockEnabled: true, VersioningEnabled: true},
	})
}

func testDirObjectLockDeleteObjects(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	future := UTCNow().Add(24 * time.Hour).Format(time.RFC3339)
	seed := func(key, mode string) string {
		t.Helper()
		opts := ObjectOptions{Versioned: true, UserDefined: map[string]string{}}
		if mode != "" {
			opts.UserDefined = map[string]string{"x-amz-object-lock-mode": mode, "x-amz-object-lock-retain-until-date": future}
		}
		if isDirObject(key) {
			opts.VersionID = nullVersionID
		}
		oi, err := obj.PutObject(ctx, bucket, key, mustGetPutObjReader(t, strings.NewReader("locked"), 6, "", ""), opts)
		if err != nil {
			t.Fatal(err)
		}
		return oi.VersionID
	}
	there := func(key string) bool {
		t.Helper()
		_, err := obj.GetObjectInfo(ctx, bucket, key, ObjectOptions{VersionID: nullVersionID})
		if err != nil && !isErrObjectNotFound(err) && !isErrVersionNotFound(err) {
			t.Fatal(err)
		}
		return err == nil
	}
	deleteObjectsAs := func(cred auth.Credentials, headers map[string]string, objects ...ObjectToDelete) DeleteObjectsResponse {
		t.Helper()
		body := encodeResponse(DeleteObjectsRequest{Objects: objects})
		req, err := newTestSignedRequestV4(http.MethodPost, getDeleteMultipleObjectsURL("", bucket), int64(len(body)), bytes.NewReader(body), cred.AccessKey, cred.SecretKey, headers)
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
	deleteObjects := func(headers map[string]string, objects ...ObjectToDelete) DeleteObjectsResponse {
		t.Helper()
		return deleteObjectsAs(cred, headers, objects...)
	}
	entry := func(key, versionID string) ObjectToDelete {
		return ObjectToDelete{ObjectV: ObjectV{ObjectName: key, VersionID: versionID}}
	}
	locked := errorCodes.ToAPIErr(ErrObjectLocked).Description
	bypass := map[string]string{xhttp.AmzObjectLockBypassGovernance: "true"}

	seed("alone/", "COMPLIANCE")
	if res := deleteObjects(nil, entry("alone/", "")); !there("alone/") || len(res.Errors) != 1 || res.Errors[0].Message != locked {
		t.Errorf("%s: a locked directory object alone: there %t, %+v, want it kept and %q", instance, there("alone/"), res, locked)
	}

	// The entry before is an unlocked version, read for its lock.
	unlocked := seed("before", "")
	seed("after/", "COMPLIANCE")
	if res := deleteObjects(nil, entry("before", unlocked), entry("after/", "")); !there("after/") || len(res.Errors) != 1 || res.Errors[0].Key != "after/" || res.Errors[0].Message != locked {
		t.Errorf("%s: a locked directory object after an unlocked version: there %t, %+v, want it kept and %q", instance, there("after/"), res, locked)
	}

	seed("governed/", "GOVERNANCE")
	if res := deleteObjects(nil, entry("governed/", "")); !there("governed/") || len(res.Errors) != 1 || res.Errors[0].Message != locked {
		t.Errorf("%s: GOVERNANCE without the bypass header: there %t, %+v, want it kept and %q", instance, there("governed/"), res, locked)
	}
	user := fanOutTestUser(t, bucket, "", `"s3:DeleteObject"`)
	if res := deleteObjectsAs(user, bypass, entry("governed/", "")); !there("governed/") || len(res.Errors) != 1 || res.Errors[0].Code != "AccessDenied" {
		t.Errorf("%s: GOVERNANCE with the bypass header, without the right: there %t, %+v, want it kept and AccessDenied", instance, there("governed/"), res)
	}
	if res := deleteObjects(bypass, entry("governed/", "")); there("governed/") || len(res.Errors) != 0 {
		t.Errorf("%s: GOVERNANCE with the bypass header and the right: there %t, %+v, want it deleted", instance, there("governed/"), res)
	}

	seed("free/", "")
	if res := deleteObjects(nil, entry("free/", "")); there("free/") || len(res.Errors) != 0 {
		t.Errorf("%s: an unlocked directory object: there %t, %+v, want it deleted", instance, there("free/"), res)
	}
}

// "x__XLDIR__" is the stored name of the object "x/", and isDirObject is
// true for both. A multipart upload to it would take the null version.
func TestDirObjectLockMultipartStoredName(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testDirObjectLockMultipartStoredName,
		makeBucketOptions: MakeBucketOptions{LockEnabled: true, VersioningEnabled: true},
	})
}

func testDirObjectLockMultipartStoredName(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	const stored = "upload" + globalDirSuffix
	send := func(method, target string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		req, err := newTestSignedRequestV4(method, target, int64(len(body)), bytes.NewReader(body), cred.AccessKey, cred.SecretKey, nil)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	before, err := obj.PutObject(ctx, bucket, "upload/", mustGetPutObjReader(t, strings.NewReader("locked"), 6, "", ""), ObjectOptions{
		Versioned: true, VersionID: nullVersionID,
		UserDefined: map[string]string{
			"x-amz-object-lock-mode":              "COMPLIANCE",
			"x-amz-object-lock-retain-until-date": UTCNow().Add(24 * time.Hour).Format(time.RFC3339),
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := send(http.MethodPost, getNewMultipartURL("", bucket, stored), nil)
	var initiated InitiateMultipartUploadResponse
	_ = xml.Unmarshal(rec.Body.Bytes(), &initiated)
	var apiErr APIErrorResponse
	_ = xml.Unmarshal(rec.Body.Bytes(), &apiErr)
	if want := errorCodes.ToAPIErr(ErrInvalidObjectName); rec.Code != want.HTTPStatusCode || apiErr.Code != want.Code || initiated.UploadID != "" {
		t.Errorf("%s: CreateMultipartUpload for %s: HTTP %d %s, want %d %s", instance, stored, rec.Code, rec.Body.String(), want.HTTPStatusCode, want.Code)
	}
	if initiated.UploadID != "" {
		rec = send(http.MethodPut, getPutObjectPartURL("", bucket, stored, initiated.UploadID, "1"), []byte("overwrite"))
		complete := []byte("<CompleteMultipartUpload><Part><PartNumber>1</PartNumber><ETag>" + strings.Join(rec.Header()[xhttp.ETag], "") + "</ETag></Part></CompleteMultipartUpload>")
		rec = send(http.MethodPost, getCompleteMultipartUploadURL("", bucket, stored, initiated.UploadID), complete)
		t.Logf("%s: CompleteMultipartUpload for %s: HTTP %d", instance, stored, rec.Code)
	}
	after, err := obj.GetObjectInfo(ctx, bucket, "upload/", ObjectOptions{VersionID: nullVersionID})
	if err != nil {
		t.Fatal(err)
	}
	if after.ETag != before.ETag || after.Size != before.Size || after.UserDefined["x-amz-object-lock-mode"] != "COMPLIANCE" {
		t.Errorf("%s: the locked version changed: size %d, ETag %s, %v", instance, after.Size, after.ETag, after.UserDefined)
	}

	// An upload begun before this check existed must not complete.
	uploadID := base64.RawURLEncoding.EncodeToString([]byte("upload"))
	for name, check := range map[string]func() error{
		"checkNewMultipartArgs":      func() error { return checkNewMultipartArgs(ctx, bucket, stored) },
		"checkCompleteMultipartArgs": func() error { return checkCompleteMultipartArgs(ctx, bucket, stored, uploadID) },
	} {
		if _, ok := check().(ObjectNameInvalid); !ok {
			t.Errorf("%s: %s(%s): %v, want ObjectNameInvalid", instance, name, stored, check())
		}
	}
	// The errors that came first for any name still come first.
	if _, ok := checkNewMultipartArgs(ctx, "a", stored).(BucketNameInvalid); !ok {
		t.Errorf("%s: checkNewMultipartArgs, bad bucket name: %v, want BucketNameInvalid", instance, checkNewMultipartArgs(ctx, "a", stored))
	}
	if _, ok := checkCompleteMultipartArgs(ctx, "a", stored, uploadID).(BucketNameInvalid); !ok {
		t.Errorf("%s: checkCompleteMultipartArgs, bad bucket name: %v, want BucketNameInvalid", instance, checkCompleteMultipartArgs(ctx, "a", stored, uploadID))
	}
	if _, ok := checkCompleteMultipartArgs(ctx, bucket, stored, "not base64!").(MalformedUploadID); !ok {
		t.Errorf("%s: checkCompleteMultipartArgs, bad upload ID: %v, want MalformedUploadID", instance, checkCompleteMultipartArgs(ctx, bucket, stored, "not base64!"))
	}
	if err := checkNewMultipartArgs(ctx, bucket, "upload"); err != nil {
		t.Errorf("%s: checkNewMultipartArgs for a normal key: %v", instance, err)
	}
}
