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
	"bytes"
	"crypto/md5"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio/internal/auth"
	objectlock "github.com/minio/minio/internal/bucket/object/lock"
)

// TestPostPolicyDefaultRetention sends PostPolicy uploads, plain and
// fan-out, to a bucket with Object Lock and a default retention (fork notes
// 118, 125): every object written gets the bucket's retention, as a PUT
// does, and, as for a PUT, a signer needs no s3:PutObjectRetention for it.
// Lock fields in the form are refused unless the policy names them, and
// are then ignored (fork note 128). A bucket without Object Lock, or with
// Object Lock and no default retention, gives no retention.
func TestPostPolicyDefaultRetention(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testPostPolicyDefaultRetention})
}

func testPostPolicyDefaultRetention(obj ObjectLayer, instanceType, plainBucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	lockBucket := "locked-" + plainBucket[:min(len(plainBucket), 20)]
	if err := obj.MakeBucket(t.Context(), lockBucket, MakeBucketOptions{LockEnabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := globalBucketMetadataSys.Update(t.Context(), lockBucket, objectLockConfig,
		[]byte(`<ObjectLockConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention><Mode>GOVERNANCE</Mode><Days>1</Days></DefaultRetention></Rule></ObjectLockConfiguration>`)); err != nil {
		t.Fatal(err)
	}

	post := func(bucket, prefix string, cred auth.Credentials, list string) *httptest.ResponseRecorder {
		t.Helper()
		now := UTCNow()
		region := globalSite.Region()
		var form map[string]string
		policyDoc := buildGenericPolicy(now, cred.AccessKey, region, bucket, prefix, false)
		if list != "" {
			form = map[string]string{"x-minio-fanout-list": list}
			policyDoc = fanOutPolicyDoc(policyDoc, prefix)
		}
		req, err := newPostRequestV4Generic("", bucket, prefix, []byte("hello"),
			cred.AccessKey, cred.SecretKey, region, now, policyDoc, form, false, false, false)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	// postFields sends a plain POST with extra form fields; named puts them
	// in the policy's conditions as well.
	postFields := func(bucket, prefix string, cred auth.Credentials, fields map[string]string, named bool) *httptest.ResponseRecorder {
		t.Helper()
		now := UTCNow()
		region := globalSite.Region()
		policyDoc := buildGenericPolicy(now, cred.AccessKey, region, bucket, prefix, false)
		if named {
			conditions := make([]string, 0, len(fields))
			for k, v := range fields {
				conditions = append(conditions, fmt.Sprintf(`["eq", "$%s", %q]`, k, v))
			}
			policyDoc = bytes.Replace(policyDoc, []byte(`"conditions":[`), []byte(`"conditions":[`+strings.Join(conditions, ", ")+", "), 1)
		}
		req, err := newPostRequestV4Generic("", bucket, prefix, []byte("hello"),
			cred.AccessKey, cred.SecretKey, region, now, policyDoc, fields, false, false, false)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	// retention returns the retention of key's latest version, or ok false
	// if no such object was written.
	retention := func(bucket, key string) (objectlock.ObjectRetention, bool) {
		oi, err := obj.GetObjectInfo(t.Context(), bucket, key, ObjectOptions{})
		if err != nil {
			return objectlock.ObjectRetention{}, false
		}
		return objectlock.GetObjectRetentionMeta(oi.UserDefined), true
	}
	wantLocked := func(name, bucket, key string) {
		t.Helper()
		r, ok := retention(bucket, key)
		if !ok {
			t.Errorf("%s: %s: %s not written", instanceType, name, key)
			return
		}
		until := time.Until(r.RetainUntilDate.Time)
		if r.Mode != objectlock.RetGovernance || until < 23*time.Hour || until > 25*time.Hour {
			t.Errorf("%s: %s: %s retention %q until %v, want GOVERNANCE for about a day", instanceType, name, key, r.Mode, r.RetainUntilDate.Time)
		}
	}

	// Root: the bucket's retention on the plain object and on every entry.
	if rec := post(lockBucket, "plain", root, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("%s: plain POST, locked bucket: got %d %.300s, want 204", instanceType, rec.Code, rec.Body.String())
	}
	wantLocked("plain POST", lockBucket, "plain/upload.txt")
	entries := []minio.PutObjectFanOutEntry{{Key: "fanout/1"}, {Key: "fanout/2"}}
	if rec := post(lockBucket, "fanout", root, fanOutTestList(t, entries...)); rec.Code != http.StatusOK {
		t.Fatalf("%s: fan-out, locked bucket: got %d %.300s, want 200", instanceType, rec.Code, rec.Body.String())
	}
	for _, e := range entries {
		wantLocked("fan-out", lockBucket, e.Key)
	}

	// A signer without s3:PutObjectRetention: a PUT gets the bucket's
	// retention (isPutActionAllowed does not check the permission without
	// retention headers), and so do a plain POST and a fan-out.
	noRet := fanOutTestUser(t, lockBucket, "noret/", `"s3:PutObject","s3:PutObjectFanOut"`)
	sum := md5.Sum([]byte("hello")) // a PUT to an Object Lock bucket needs Content-MD5
	putReq, err := newTestSignedRequestV4(http.MethodPut, getPutObjectURL("", lockBucket, "noret/put.txt"),
		int64(len("hello")), bytes.NewReader([]byte("hello")), noRet.AccessKey, noRet.SecretKey,
		map[string]string{"Content-Md5": base64.StdEncoding.EncodeToString(sum[:])})
	if err != nil {
		t.Fatal(err)
	}
	putRec := httptest.NewRecorder()
	router.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("%s: PUT without s3:PutObjectRetention: got %d %.300s, want 200", instanceType, putRec.Code, putRec.Body.String())
	}
	wantLocked("PUT without s3:PutObjectRetention", lockBucket, "noret/put.txt")
	if rec := post(lockBucket, "noret/plain", noRet, ""); rec.Code != http.StatusNoContent {
		t.Errorf("%s: plain POST without s3:PutObjectRetention: got %d %.300s, want 204", instanceType, rec.Code, rec.Body.String())
	}
	wantLocked("plain POST without s3:PutObjectRetention", lockBucket, "noret/plain/upload.txt")
	noRetEntries := []minio.PutObjectFanOutEntry{{Key: "noret/fan/1"}, {Key: "noret/fan/2"}}
	if rec := post(lockBucket, "noret/form", noRet, fanOutTestList(t, noRetEntries...)); rec.Code != http.StatusOK {
		t.Errorf("%s: fan-out without s3:PutObjectRetention: got %d %.300s, want 200", instanceType, rec.Code, rec.Body.String())
	}
	for _, e := range noRetEntries {
		wantLocked("fan-out without s3:PutObjectRetention", lockBucket, e.Key)
	}

	// Lock fields in the form. Not named by the policy, they are refused as
	// any such field is; named, they are accepted and not taken: the object
	// gets the bucket's retention and no legal hold.
	lockFields := map[string]string{
		"x-amz-object-lock-mode":              "COMPLIANCE",
		"x-amz-object-lock-retain-until-date": UTCNow().AddDate(10, 0, 0).Format(time.RFC3339),
		"x-amz-object-lock-legal-hold":        "ON",
	}
	if rec := postFields(lockBucket, "noret/unnamed", noRet, lockFields, false); rec.Code != http.StatusForbidden {
		t.Errorf("%s: POST with lock fields the policy does not name: got %d %.300s, want 403", instanceType, rec.Code, rec.Body.String())
	}
	if rec := postFields(lockBucket, "noret/named", noRet, lockFields, true); rec.Code != http.StatusNoContent {
		t.Errorf("%s: POST with lock fields the policy names: got %d %.300s, want 204", instanceType, rec.Code, rec.Body.String())
	}
	wantLocked("POST with lock fields", lockBucket, "noret/named/upload.txt")
	if oi, err := obj.GetObjectInfo(t.Context(), lockBucket, "noret/named/upload.txt", ObjectOptions{}); err == nil {
		if lh := objectlock.GetObjectLegalHoldMeta(oi.UserDefined); lh.Status != "" {
			t.Errorf("%s: POST with lock fields: legal hold %q, want none", instanceType, lh.Status)
		}
	}

	// A bucket with Object Lock and no default retention: written, no
	// retention.
	noRuleBucket := "norule-" + plainBucket[:min(len(plainBucket), 20)]
	if err := obj.MakeBucket(t.Context(), noRuleBucket, MakeBucketOptions{LockEnabled: true}); err != nil {
		t.Fatal(err)
	}
	if rec := post(noRuleBucket, "plain", root, ""); rec.Code != http.StatusNoContent {
		t.Errorf("%s: plain POST, lock without a default: got %d %.300s, want 204", instanceType, rec.Code, rec.Body.String())
	}
	if r, ok := retention(noRuleBucket, "plain/upload.txt"); !ok || r.Mode != "" {
		t.Errorf("%s: plain POST, lock without a default: written %v, retention %q; want written, none", instanceType, ok, r.Mode)
	}
	noRuleEntries := []minio.PutObjectFanOutEntry{{Key: "fanout/1"}}
	if rec := post(noRuleBucket, "fanout", root, fanOutTestList(t, noRuleEntries...)); rec.Code != http.StatusOK {
		t.Errorf("%s: fan-out, lock without a default: got %d %.300s, want 200", instanceType, rec.Code, rec.Body.String())
	}
	if r, ok := retention(noRuleBucket, "fanout/1"); !ok || r.Mode != "" {
		t.Errorf("%s: fan-out, lock without a default: written %v, retention %q; want written, none", instanceType, ok, r.Mode)
	}

	// A bucket without Object Lock: no retention, no extra permission.
	plainUser := fanOutTestUser(t, plainBucket, "nolock/", `"s3:PutObject"`)
	if rec := post(plainBucket, "nolock/plain", plainUser, ""); rec.Code != http.StatusNoContent {
		t.Errorf("%s: plain POST, bucket without lock: got %d %.300s, want 204", instanceType, rec.Code, rec.Body.String())
	}
	if r, ok := retention(plainBucket, "nolock/plain/upload.txt"); !ok || r.Mode != "" {
		t.Errorf("%s: plain POST, bucket without lock: written %v, retention %q; want written, none", instanceType, ok, r.Mode)
	}
}
