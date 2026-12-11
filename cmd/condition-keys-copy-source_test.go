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
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"github.com/minio/minio/internal/auth"
	xhttp "github.com/minio/minio/internal/http"
)

// TestConditionValuesTagKeys: request tags come from X-Amz-Tagging,
// existing tags only from the stored tags a handler passes; a tag key stays
// inside its prefix (fork note 132).
func TestConditionValuesTagKeys(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/bucket/object", nil)
	r.Header.Set(xhttp.AmzObjectTagging, url.Values{
		"../username": {"victim"},
		"../userid":   {"victim"},
		"dept":        {"eng"},
	}.Encode())
	args := getConditionValues(r, "", auth.Credentials{AccessKey: "alice"})

	for _, key := range []string{"username", "userid"} {
		if got := args[key]; !reflect.DeepEqual(got, []string{"alice"}) {
			t.Errorf("args[%q] = %q, want [alice]", key, got)
		}
	}
	for key, want := range map[string][]string{
		"RequestObjectTag/../username":  {"victim"},
		"RequestObjectTag/dept":         {"eng"},
		"ExistingObjectTag/../username": nil,
		"ExistingObjectTag/dept":        nil,
	} {
		if got := args[key]; !reflect.DeepEqual(got, want) {
			t.Errorf("args[%q] = %q, want %q", key, got, want)
		}
	}

	setStoredObjectTags(r, url.Values{"dept": {"ops"}, "team/sub": {"core"}, "../userid": {"victim"}}.Encode())
	args = getConditionValues(r, "", auth.Credentials{AccessKey: "alice"})
	for key, want := range map[string][]string{
		"ExistingObjectTag/dept":      {"ops"},
		"ExistingObjectTag/team/sub":  {"core"},
		"ExistingObjectTag/../userid": {"victim"},
		"RequestObjectTag/dept":       {"eng"},
		"userid":                      {"alice"},
	} {
		if got := args[key]; !reflect.DeepEqual(got, want) {
			t.Errorf("with stored tags: args[%q] = %q, want %q", key, got, want)
		}
	}
}

// TestConditionValuesServerKeys: no header or query parameter, in any
// spelling, supplies a value the server sets, and only x-amz-* headers and
// the listing's query parameters are condition values.
func TestConditionValuesServerKeys(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet,
		"/bucket?prefix=home%2Falice%2F&SourceIp=10.99.1.1&username=bob&groups=auditors&preferred_username=bob&ExistingObjectTag%2Fpublic=yes&RequestObjectTag%2Fdept=eng&x-amz-server-side-encryption=AES256", nil)
	r.RemoteAddr = "127.0.0.1:1234"
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"SourceIp": "10.99.1.1", "Username": "bob", "Userid": "bob", "Groups": "auditors",
		"Preferred_username": "bob", "Principaltype": "Account", "Authtype": "POST",
		"Signatureage": "1", "X-Amz-Signature-Age": "1", "Prefix": "home/bob/",
		"Existingobjecttag/public": "yes", "Currenttime": "2000-01-01T00:00:00Z",
		"X-Amz-Acl": "private",
	} {
		r.Header.Set(k, v)
	}
	args := getConditionValues(r, "", auth.Credentials{AccessKey: "alice"})

	for _, key := range []string{
		"Sourceip", "Username", "Userid", "Groups", "Preferred_username", "Principaltype",
		"Authtype", "Signatureage", "Prefix", "Existingobjecttag/public", "Currenttime",
		"groups", "preferred_username", "signatureAge",
		"ExistingObjectTag/public", "RequestObjectTag/dept", "x-amz-server-side-encryption",
	} {
		if got, ok := args[key]; ok {
			t.Errorf("args[%q] = %q, from the request", key, got)
		}
	}
	for key, want := range map[string][]string{
		"SourceIp":  {"127.0.0.1"},
		"username":  {"alice"},
		"prefix":    {"home/alice/"},
		"X-Amz-Acl": {"private"},
	} {
		if got := args[key]; !reflect.DeepEqual(got, want) {
			t.Errorf("args[%q] = %q, want %q", key, got, want)
		}
	}

	// A repeated header gives only its first value, the one the server acts
	// on.
	r2 := httptest.NewRequest(http.MethodPut, "/bucket/object", nil)
	r2.Header.Add("X-Amz-Storage-Class", "STANDARD")
	r2.Header.Add("X-Amz-Storage-Class", "REDUCED_REDUNDANCY")
	if got := getConditionValues(r2, "", auth.Credentials{AccessKey: "alice"})["X-Amz-Storage-Class"]; !reflect.DeepEqual(got, []string{"STANDARD"}) {
		t.Errorf("repeated header: %q, want [STANDARD]", got)
	}
}

// TestSetStoredObjectTags: the stored tags travel in a header a client
// cannot send, and the request's own X-Amz-Tagging is left as it came.
func TestSetStoredObjectTags(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/bucket/object", nil)
	r.Header.Set(xhttp.AmzObjectTagging, "owner=client")
	setStoredObjectTags(r, "owner=stored")
	if got := r.Header.Get(storedObjectTagsHeader); got != "owner=stored" {
		t.Errorf("stored tags header %q, want owner=stored", got)
	}
	if got := r.Header.Get(xhttp.AmzObjectTagging); got != "owner=client" {
		t.Errorf("X-Amz-Tagging %q, want it unchanged", got)
	}
	for _, header := range []string{storedObjectTagsHeader, signatureAgeHeader, listPrefixHeader, listDelimiterHeader} {
		if !containsReservedMetadata(http.Header{http.CanonicalHeaderKey(header): {"x"}}) {
			t.Errorf("a client could send the server-only header %s", header)
		}
	}
}

// TestCopyFromReservedBuckets: CopyObject and UploadPartCopy refuse the
// meta and the reserved bucket as their source, even for the root user, as
// a request naming them in its URL is refused.
func TestCopyFromReservedBuckets(t *testing.T) {
	defer DetectTestLeak(t)()
	// CopyObjectPart first: the router tries routes in this order, and the
	// CopyObject route would also take a request carrying uploadId.
	ExecExtendedObjectLayerAPITest(t, testCopyFromReservedBuckets, []string{"CopyObjectPart", "CopyObject"})
}

func testCopyFromReservedBuckets(obj ObjectLayer, instanceType, bucketName string, apiRouter http.Handler,
	credentials auth.Credentials, t *testing.T,
) {
	ctx := context.Background()
	const metaObject = "config/copy-source-test.json"
	content := []byte(`{"secretKey":"not-for-copying"}`)
	if _, err := obj.PutObject(ctx, minioMetaBucket, metaObject,
		mustGetPutObjReader(t, bytes.NewReader(content), int64(len(content)), "", ""), ObjectOptions{}); err != nil {
		t.Fatalf("%s: writing the meta object: %v", instanceType, err)
	}
	upload, err := obj.NewMultipartUpload(ctx, bucketName, "copied-part", ObjectOptions{})
	if err != nil {
		t.Fatalf("%s: %v", instanceType, err)
	}

	sources := []string{
		SlashSeparator + minioMetaBucket + SlashSeparator + metaObject,
		minioMetaBucket + SlashSeparator + metaObject,
		SlashSeparator + minioReservedBucket + SlashSeparator + "object",
	}
	for _, source := range sources {
		for _, target := range []struct{ name, url string }{
			{"CopyObject", getCopyObjectURL("", bucketName, "copied")},
			{"UploadPartCopy", getCopyObjectPartURL("", bucketName, "copied-part", upload.UploadID, "1")},
		} {
			req, err := newTestSignedRequestV4(http.MethodPut, target.url, 0, nil,
				credentials.AccessKey, credentials.SecretKey, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set(xhttp.AmzCopySource, url.QueryEscape(source))
			rec := httptest.NewRecorder()
			apiRouter.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden || !bytes.Contains(rec.Body.Bytes(), []byte("AllAccessDisabled")) {
				t.Errorf("%s: %s from %q: HTTP %d %s, want 403 AllAccessDisabled",
					instanceType, target.name, source, rec.Code, rec.Body.String())
			}
		}
	}
	if _, err := obj.GetObjectInfo(ctx, bucketName, "copied", ObjectOptions{}); err == nil {
		t.Errorf("%s: the copy was written", instanceType)
	}
	parts, err := obj.ListObjectParts(ctx, bucketName, "copied-part", upload.UploadID, 0, 10, ObjectOptions{})
	if err != nil || len(parts.Parts) != 0 {
		t.Errorf("%s: UploadPartCopy wrote parts %v (%v)", instanceType, parts.Parts, err)
	}

	// Control: the same UploadPartCopy from an ordinary bucket goes through
	// the part handler and succeeds, so the refusals above are its own.
	if _, err := obj.PutObject(ctx, bucketName, "plain", mustGetPutObjReader(t, bytes.NewReader(content),
		int64(len(content)), "", ""), ObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	req, err := newTestSignedRequestV4(http.MethodPut, getCopyObjectPartURL("", bucketName, "copied-part", upload.UploadID, "1"),
		0, nil, credentials.AccessKey, credentials.SecretKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(xhttp.AmzCopySource, url.QueryEscape(SlashSeparator+bucketName+SlashSeparator+"plain"))
	rec := httptest.NewRecorder()
	apiRouter.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("CopyPartResult")) {
		t.Errorf("%s: control UploadPartCopy: HTTP %d %s", instanceType, rec.Code, rec.Body.String())
	}
}

// TestConditionKeysThroughHandlers: anonymous GET and HEAD under a bucket
// policy with a ${aws:username} resource and an existing-tag condition. The
// request's own X-Amz-Tagging header neither changes the user name nor
// stands in for the object's stored tags.
func TestConditionKeysThroughHandlers(t *testing.T) {
	defer DetectTestLeak(t)()
	ExecExtendedObjectLayerAPITest(t, testConditionKeysThroughHandlers, []string{"GetObject", "HeadObject", "DeleteObjectTagging", "PutBucketPolicy"})
}

func testConditionKeysThroughHandlers(obj ObjectLayer, instanceType, bucketName string, apiRouter http.Handler,
	credentials auth.Credentials, t *testing.T,
) {
	ctx := context.Background()
	put := func(name, tags string) {
		opts := ObjectOptions{}
		if tags != "" {
			opts.UserDefined = map[string]string{xhttp.AmzObjectTagging: tags}
		}
		if _, err := obj.PutObject(ctx, bucketName, name,
			mustGetPutObjReader(t, bytes.NewReader([]byte("data")), 4, "", ""), opts); err != nil {
			t.Fatalf("%s: %v", instanceType, err)
		}
	}
	put("home/victim/secret.txt", "")
	put("tagged/untagged.txt", "")
	put("tagged/public.txt", "public=yes")

	policy := []byte(`{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + bucketName + `/home/${aws:username}/*"},
 {"Effect":"Allow","Principal":"*","Action":["s3:GetObject","s3:DeleteObjectTagging"],"Resource":"arn:aws:s3:::` + bucketName + `/tagged/*",
  "Condition":{"StringEquals":{"s3:ExistingObjectTag/public":"yes"}}}]}`)
	req, err := newTestSignedRequestV4(http.MethodPut, getPutPolicyURL("", bucketName), int64(len(policy)),
		bytes.NewReader(policy), credentials.AccessKey, credentials.SecretKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	apiRouter.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("%s: PutBucketPolicy: HTTP %d %s", instanceType, rec.Code, rec.Body.String())
	}

	for _, tc := range []struct {
		object, tagging string
		want            int
	}{
		{"home/victim/secret.txt", "", http.StatusForbidden},
		{"home/victim/secret.txt", url.Values{"../username": {"victim"}}.Encode(), http.StatusForbidden},
		{"tagged/untagged.txt", "", http.StatusForbidden},
		{"tagged/untagged.txt", "public=yes", http.StatusForbidden},
		{"tagged/public.txt", "", http.StatusOK},
		{"tagged/public.txt", "public=no", http.StatusOK},
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			target := getGetObjectURL("", bucketName, tc.object)
			if method == http.MethodHead {
				target = getHeadObjectURL("", bucketName, tc.object)
			}
			req, err := newTestRequest(method, target, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.tagging != "" {
				req.Header.Set(xhttp.AmzObjectTagging, tc.tagging)
			}
			rec := httptest.NewRecorder()
			apiRouter.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Errorf("%s: anonymous %s %s with X-Amz-Tagging %q: HTTP %d, want %d",
					instanceType, method, tc.object, tc.tagging, rec.Code, tc.want)
			}
		}
	}

	// DeleteObjectTagging on an untagged object, with the tag the condition
	// asks for in the request's header.
	req, err = newTestRequest(http.MethodDelete, getGetObjectURL("", bucketName, "tagged/untagged.txt")+"?tagging", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(xhttp.AmzObjectTagging, "public=yes")
	rec = httptest.NewRecorder()
	apiRouter.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("%s: anonymous DeleteObjectTagging with X-Amz-Tagging public=yes: HTTP %d, want 403", instanceType, rec.Code)
	}
}

// TestBatchJobsRefuseReservedBuckets: replicate, expire and key-rotate jobs
// refuse the meta and reserved buckets before they look at the object layer.
func TestBatchJobsRefuseReservedBuckets(t *testing.T) {
	ctx := context.Background()
	creds := BatchJobReplicateCredentials{AccessKey: "access", SecretKey: "secret-key"}
	for _, bucket := range []string{
		minioMetaBucket, minioReservedBucket,
		minioMetaBucket + "/", minioMetaBucket + "/config", minioMetaBucket + "/buckets",
		// Neither starts with the meta bucket's name nor equals a reserved
		// one: only the bucket name check refuses them.
		"./" + minioMetaBucket, minioReservedBucket + "/",
	} {
		replicate := &BatchJobReplicateV1{
			APIVersion: batchReplJobAPIVersion,
			Source:     BatchJobReplicateSource{Bucket: bucket},
			Target:     BatchJobReplicateTarget{Bucket: "target", Endpoint: "http://127.0.0.1:1", Creds: creds},
		}
		if err := replicate.Validate(ctx, BatchJobRequest{}, nil); err == nil {
			t.Errorf("replicate from %s: accepted", bucket)
		}
		pull := &BatchJobReplicateV1{
			APIVersion: batchReplJobAPIVersion,
			Source:     BatchJobReplicateSource{Bucket: "source", Endpoint: "http://127.0.0.1:1", Creds: creds},
			Target:     BatchJobReplicateTarget{Bucket: bucket},
		}
		if err := pull.Validate(ctx, BatchJobRequest{}, nil); err == nil {
			t.Errorf("replicate into %s: accepted", bucket)
		}
		expire := &BatchJobExpire{APIVersion: batchExpireAPIVersion, Bucket: bucket}
		if err := expire.Validate(ctx, BatchJobRequest{}, nil); err == nil {
			t.Errorf("expire on %s: accepted", bucket)
		}
		rotate := &BatchJobKeyRotateV1{APIVersion: batchKeyRotateAPIVersion, Bucket: bucket}
		if err := rotate.Validate(ctx, BatchJobRequest{}, nil); err == nil {
			t.Errorf("key rotation on %s: accepted", bucket)
		}
	}
}
