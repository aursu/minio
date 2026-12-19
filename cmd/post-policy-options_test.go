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
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/crypto"
	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/minio/internal/kms"
	"github.com/minio/pkg/v3/policy"
)

// A POST policy covers the form only. The URL query and the HTTP headers of
// the POST must not choose the version written, its time or its ETag: a
// versionId in the query replaced that version, a locked one too.
func TestPostPolicyIgnoresQueryAndHeaders(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testPostPolicyIgnoresQueryAndHeaders,
		makeBucketOptions: MakeBucketOptions{LockEnabled: true, VersioningEnabled: true},
	})
}

func testPostPolicyIgnoresQueryAndHeaders(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	const object = "locked/upload.txt" // newPostRequestV4Generic adds the file name
	original, posted := []byte("locked original"), []byte("posted")
	locked, err := obj.PutObject(ctx, bucket, object, mustGetPutObjReader(t, bytes.NewReader(original), int64(len(original)), "", ""), ObjectOptions{
		Versioned: true,
		UserDefined: map[string]string{
			"x-amz-object-lock-mode":              "COMPLIANCE",
			"x-amz-object-lock-retain-until-date": UTCNow().Add(24 * time.Hour).Format(time.RFC3339),
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	now := UTCNow()
	policy := buildGenericPolicy(now, cred.AccessKey, globalSite.Region(), bucket, "locked", false)
	post := func(headers map[string]string) *httptest.ResponseRecorder {
		req, err := newPostRequestV4Generic("", bucket, "locked", posted, cred.AccessKey, cred.SecretKey, globalSite.Region(), now, policy, nil, false, false, false)
		if err != nil {
			t.Fatal(err)
		}
		req.URL.RawQuery = url.Values{xhttp.VersionID: {locked.VersionID}}.Encode()
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	// A POST form has no replication principal: the replication source
	// headers are refused (fork note 190).
	if rec := post(map[string]string{xhttp.MinIOSourceMTime: "2001-01-01T00:00:00Z", xhttp.MinIOSourceETag: "forged"}); rec.Code != http.StatusForbidden {
		t.Fatalf("%s: with replication source headers: HTTP %d %s, want 403", instance, rec.Code, rec.Body.String())
	}
	if rec := post(nil); rec.Code != http.StatusNoContent {
		t.Fatalf("%s: HTTP %d %s, want 204", instance, rec.Code, rec.Body.String())
	}

	var got bytes.Buffer
	if err = GetObject(ctx, obj, bucket, object, 0, int64(len(original)), &got, "", ObjectOptions{VersionID: locked.VersionID}); err != nil {
		t.Fatal(err)
	}
	old, err := obj.GetObjectInfo(ctx, bucket, object, ObjectOptions{VersionID: locked.VersionID})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), original) || old.UserDefined["x-amz-object-lock-mode"] != "COMPLIANCE" {
		t.Errorf("%s: the locked version holds %q with lock mode %q", instance, got.Bytes(), old.UserDefined["x-amz-object-lock-mode"])
	}

	latest, err := obj.GetObjectInfo(ctx, bucket, object, ObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if latest.VersionID == locked.VersionID || latest.Size != int64(len(posted)) {
		t.Errorf("%s: latest version %s of %d bytes, want a new one of %d", instance, latest.VersionID, latest.Size, len(posted))
	}
	if latest.ModTime.Before(now.Add(-time.Minute)) || latest.ETag == "forged" {
		t.Errorf("%s: the POST stored time %s and ETag %q from its headers", instance, latest.ModTime, latest.ETag)
	}
}

// A condition of the signer's policy must not see a value the form does not
// carry and the upload does not act on.
func TestPostPolicyConditionsIgnoreQuery(t *testing.T) {
	const query = "versionId=v1&prefix=public/&delimiter=/&max-keys=1"
	keys := []string{"versionid", "prefix", "delimiter", "max-keys"}
	for _, post := range []bool{false, true} {
		r := httptest.NewRequest(http.MethodPost, "http://localhost/bucket?"+query, nil)
		r.Form = r.URL.Query()
		if post {
			r = r.WithContext(context.WithValue(r.Context(), postFormFieldsKey{}, http.Header{}))
		}
		args := getConditionValues(r, "", auth.AnonymousCredentials)
		for _, key := range keys {
			set := len(args[key]) > 0 && args[key][0] != ""
			if set == post {
				t.Errorf("POST upload %t: condition %s is %q", post, key, args[key])
			}
		}
	}
}

// Two kinds of encryption in one form are refused, as for a PUT.
func TestPostPolicyRefusesTwoEncryptions(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: func(_ ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
		// SSE-C with SSE-S3, then SSE-C with SSE-KMS.
		for _, sse := range []string{xhttp.AmzEncryptionAES, xhttp.AmzEncryptionKMS} {
			now := UTCNow()
			policy := buildGenericPolicy(now, cred.AccessKey, globalSite.Region(), bucket, "sse", false)
			policy = bytes.Replace(policy, []byte(`"conditions":[`),
				[]byte(`"conditions":[["starts-with", "$x-amz-server-side-encryption", ""], ["starts-with", "$x-amz-server-side-encryption-customer-algorithm", ""], `), 1)
			req, err := newPostRequestV4Generic("", bucket, "sse", []byte("x"), cred.AccessKey, cred.SecretKey, globalSite.Region(), now, policy, map[string]string{
				xhttp.AmzServerSideEncryption:                  sse,
				xhttp.AmzServerSideEncryptionCustomerAlgorithm: xhttp.AmzEncryptionAES,
			}, false, false, false)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			want := toAPIError(t.Context(), crypto.ErrIncompatibleEncryptionMethod)
			if rec.Code != want.HTTPStatusCode || !strings.Contains(rec.Body.String(), want.Description) {
				t.Errorf("%s: SSE-C with %s: HTTP %d %s, want %d %s", instance, sse, rec.Code, rec.Body.String(), want.HTTPStatusCode, want.Description)
			}
		}
	}})
}

// A condition on s3:versionid in the signer's IAM policy must not be met by
// the query of a POST upload: the form does not cover it, and the upload
// writes a new version.
func TestPostPolicyVersionIDCondition(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testPostPolicyVersionIDCondition,
		makeBucketOptions: MakeBucketOptions{VersioningEnabled: true},
	})
}

func testPostPolicyVersionIDCondition(obj ObjectLayer, instance, bucket string, router http.Handler, _ auth.Credentials, t *testing.T) {
	ctx := t.Context()
	const versionID = "0b7d6b3c-4f0e-4c57-9f0b-6f2f1e4f6a11"
	plain := fanOutTestUser(t, bucket, "plain/", `"s3:PutObject"`)
	conditional := fanOutTestUser(t, bucket, "conditional/", `"s3:PutObject"`)
	// Replaces the policy fanOutTestUser gave the user, under its name.
	p, err := policy.ParseConfig(strings.NewReader(fmt.Sprintf(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:PutObject"],
"Resource":["arn:aws:s3:::%s/conditional/*"],"Condition":{"StringEquals":{"s3:versionid":%q}}}]}`, bucket, versionID)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = globalIAMSys.SetPolicy(ctx, "fan-out-test-"+strings.ToLower(conditional.AccessKey), *p); err != nil {
		t.Fatal(err)
	}

	query := url.Values{xhttp.VersionID: {versionID}}.Encode()
	for _, tc := range []struct {
		name, prefix, query string
		cred                auth.Credentials
		want                int
	}{
		{"no condition", "plain", query, plain, http.StatusNoContent},
		{"condition, versionId in the query", "conditional", query, conditional, http.StatusForbidden},
		{"condition, no query", "conditional", "", conditional, http.StatusForbidden},
	} {
		now := UTCNow()
		req, err := newPostRequestV4Generic("", bucket, tc.prefix, []byte("posted"), tc.cred.AccessKey, tc.cred.SecretKey, globalSite.Region(), now,
			buildGenericPolicy(now, tc.cred.AccessKey, globalSite.Region(), bucket, tc.prefix, false), nil, false, false, false)
		if err != nil {
			t.Fatal(err)
		}
		req.URL.RawQuery = tc.query
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		oi, err := obj.GetObjectInfo(ctx, bucket, tc.prefix+"/upload.txt", ObjectOptions{})
		ok := rec.Code == tc.want && err == nil && oi.VersionID != versionID
		if tc.want != http.StatusNoContent {
			ok = rec.Code == tc.want && isErrObjectNotFound(err)
		}
		if !ok {
			t.Errorf("%s: %s: HTTP %d %s, want %d; stored version %q (%v)", instance, tc.name, rec.Code, rec.Body.String(), tc.want, oi.VersionID, err)
		}
	}
}

// With no option taken from the headers, a POST still gets the default
// encryption of the bucket, and the checksum of the form is verified and stored.
func TestPostPolicyEncryptionAndChecksum(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testPostPolicyEncryptionAndChecksum})
}

func testPostPolicyEncryptionAndChecksum(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	KMS, err := kms.ParseSecretKey("post-test-key:" + base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	GlobalKMS = KMS
	defer func() { GlobalKMS = nil }()
	if _, err = globalBucketMetadataSys.Update(ctx, bucket, bucketSSEConfig,
		[]byte(`<ServerSideEncryptionConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Rule><ApplyServerSideEncryptionByDefault><SSEAlgorithm>AES256</SSEAlgorithm></ApplyServerSideEncryptionByDefault></Rule></ServerSideEncryptionConfiguration>`)); err != nil {
		t.Fatal(err)
	}

	posted := []byte("posted")
	const checksumField = "x-amz-checksum-crc32"
	for _, tc := range []struct {
		name, checksum string
		want           int
	}{
		{"encrypted", "", http.StatusNoContent},
		{"checksum", unsignedTrailerCRC(posted), http.StatusNoContent},
		{"wrong-checksum", unsignedTrailerCRC([]byte("other")), http.StatusBadRequest},
	} {
		now := UTCNow()
		policy := buildGenericPolicy(now, cred.AccessKey, globalSite.Region(), bucket, tc.name, false)
		var fields map[string]string
		if tc.checksum != "" {
			fields = map[string]string{checksumField: tc.checksum}
			policy = bytes.Replace(policy, []byte(`"conditions":[`), fmt.Appendf(nil, `"conditions":[["eq", "$%s", %q], `, checksumField, tc.checksum), 1)
		}
		req, err := newPostRequestV4Generic("", bucket, tc.name, posted, cred.AccessKey, cred.SecretKey, globalSite.Region(), now, policy, fields, false, false, false)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		object := tc.name + "/upload.txt"
		oi, err := obj.GetObjectInfo(ctx, bucket, object, ObjectOptions{})
		if tc.want != http.StatusNoContent {
			if rec.Code != tc.want || !isErrObjectNotFound(err) {
				t.Errorf("%s: %s: HTTP %d %s, want %d and no object (%v)", instance, tc.name, rec.Code, rec.Body.String(), tc.want, err)
			}
			continue
		}
		if rec.Code != tc.want || err != nil {
			t.Fatalf("%s: %s: HTTP %d %s (%v), want %d", instance, tc.name, rec.Code, rec.Body.String(), err, tc.want)
		}
		if !crypto.S3.IsEncrypted(oi.UserDefined) {
			t.Errorf("%s: %s: the object is not encrypted: %v", instance, tc.name, oi.UserDefined)
		}
		if tc.checksum != "" && (rec.Header().Get(checksumField) != tc.checksum || len(oi.Checksum) == 0) {
			t.Errorf("%s: %s: answer has checksum %q, %d bytes stored, want %s", instance, tc.name, rec.Header().Get(checksumField), len(oi.Checksum), tc.checksum)
		}
		get, err := newTestSignedRequestV4(http.MethodGet, getGetObjectURL("", bucket, object), 0, nil, cred.AccessKey, cred.SecretKey, nil)
		if err != nil {
			t.Fatal(err)
		}
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, get)
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), posted) {
			t.Errorf("%s: %s: GET: HTTP %d %q, want %q", instance, tc.name, rec.Code, rec.Body.String(), posted)
		}
	}
}
