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

// TestConditionValuesTagKeys: a tag key is part of the condition key
// as it is, so no tag key reaches another condition key (fork note 132).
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
	for key, want := range map[string]string{
		"ExistingObjectTag/../username": "victim",
		"RequestObjectTag/../username":  "victim",
		"ExistingObjectTag/dept":        "eng",
		"RequestObjectTag/dept":         "eng",
	} {
		if got := args[key]; !reflect.DeepEqual(got, []string{want}) {
			t.Errorf("args[%q] = %q, want [%s]", key, got, want)
		}
	}
}

// TestSetStoredObjectTags: the stored tags replace the request's header,
// and no stored tags remove it.
func TestSetStoredObjectTags(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/bucket/object", nil)
	r.Header.Set(xhttp.AmzObjectTagging, "owner=client")

	setStoredObjectTags(r, "owner=stored")
	if got := r.Header.Get(xhttp.AmzObjectTagging); got != "owner=stored" {
		t.Errorf("with stored tags: header %q, want owner=stored", got)
	}

	r.Header.Set(xhttp.AmzObjectTagging, "owner=client")
	setStoredObjectTags(r, "")
	if got, ok := r.Header[xhttp.AmzObjectTagging]; ok {
		t.Errorf("without stored tags: header still %q", got)
	}
	if args := getConditionValues(r, "", auth.Credentials{AccessKey: "alice"}); args["ExistingObjectTag/owner"] != nil {
		t.Errorf("without stored tags: ExistingObjectTag/owner = %q", args["ExistingObjectTag/owner"])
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
