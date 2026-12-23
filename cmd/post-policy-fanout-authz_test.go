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

	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio/internal/auth"
	"github.com/minio/pkg/v3/policy"
)

// fanOutTestUserPolicy makes a user whose only policy is config.
func fanOutTestUserPolicy(t *testing.T, config string) auth.Credentials {
	t.Helper()
	cred, err := auth.GetNewCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = globalIAMSys.CreateUser(t.Context(), cred.AccessKey, madmin.AddOrUpdateUserReq{
		SecretKey: cred.SecretKey, Status: madmin.AccountEnabled,
	}); err != nil {
		t.Fatal(err)
	}
	p, err := policy.ParseConfig(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	name := "fan-out-authz-" + strings.ToLower(cred.AccessKey)
	if _, err = globalIAMSys.SetPolicy(t.Context(), name, *p); err != nil {
		t.Fatal(err)
	}
	if _, err = globalIAMSys.PolicyDBSet(t.Context(), cred.AccessKey, name, regUser, false); err != nil {
		t.Fatal(err)
	}
	return cred
}

// fanOutTestPostForm sends a PostPolicy upload signed by cred: the form's key
// is prefix/upload.txt, form holds the extra fields (a fan-out list among
// them, or none for a plain POST), and the signed policy is fanOutPolicyDoc's
// with conds added.
func fanOutTestPostForm(t *testing.T, router http.Handler, bucket, prefix string, cred auth.Credentials, form map[string]string, conds ...string) *httptest.ResponseRecorder {
	t.Helper()
	now := UTCNow()
	region := globalSite.Region()
	doc := fanOutPolicyDoc(buildGenericPolicy(now, cred.AccessKey, region, bucket, prefix, false), prefix)
	for _, c := range conds {
		doc = bytes.Replace(doc, []byte(`"conditions":[`), []byte(`"conditions":[`+c+", "), 1)
	}
	req, err := newPostRequestV4Generic("", bucket, prefix, []byte("hello"),
		cred.AccessKey, cred.SecretKey, region, now, doc, form, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func fanOutTestTagging(key, value string) string {
	return fmt.Sprintf("<Tagging><TagSet><Tag><Key>%s</Key><Value>%s</Value></Tag></TagSet></Tagging>", key, value)
}

// TestPostPolicyFanOutPutObject: a fan-out entry is a PUT of its own key with
// its own tags, so it needs s3:PutObject there, checked with those tags, in
// addition to s3:PutObjectFanOut (CVE-2026-55801, fork note 184). A denied
// entry refuses the whole form before any entry is written. The form's own
// key is not written and needs the fan-out permission only.
func TestPostPolicyFanOutPutObject(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testPostPolicyFanOutPutObject})
}

func testPostPolicyFanOutPutObject(obj ObjectLayer, instanceType, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	app := fanOutTestUserPolicy(t, fmt.Sprintf(`{"Version":"2012-10-17","Statement":[
		{"Effect":"Allow","Action":["s3:*"],"Resource":["arn:aws:s3:::%[1]s","arn:aws:s3:::%[1]s/*"]},
		{"Effect":"Deny","Action":["s3:PutObject"],"Resource":["arn:aws:s3:::%[1]s/secret/*"]},
		{"Effect":"Deny","Action":["s3:PutObject"],"Resource":["arn:aws:s3:::%[1]s/*"],
		 "Condition":{"StringEquals":{"s3:RequestObjectTag/class":"public"}}}]}`, bucket))
	putOnly := fanOutTestUserPolicy(t, fmt.Sprintf(`{"Version":"2012-10-17","Statement":[
		{"Effect":"Allow","Action":["s3:PutObject"],"Resource":["arn:aws:s3:::%s/*"]}]}`, bucket))
	written := func(key string) bool {
		_, err := obj.GetObjectInfo(t.Context(), bucket, key, ObjectOptions{})
		return err == nil
	}
	publicTags := fanOutTestTagging("class", "public")
	tagCond := fmt.Sprintf(`["eq", "$tagging", "%s"]`, publicTags)
	// An entry's tags need a condition on $tagging, which they must meet
	// (fork note 216); the form sends the same tags to meet it too.
	privateTags := fanOutTestTagging("class", "private")
	privateCond := fmt.Sprintf(`["eq", "$tagging", "%s"]`, privateTags)
	private := map[string]string{"class": "private"}

	for _, c := range []struct {
		name    string
		cred    auth.Credentials
		prefix  string
		form    map[string]string
		conds   []string
		entries []minio.PutObjectFanOutEntry // nil: a plain POST
		want    int
	}{
		{name: "entries allowed", cred: app, prefix: "form1", entries: []minio.PutObjectFanOutEntry{
			{Key: "ok/a", UserTags: private}, {Key: "ok/b", UserTags: private},
		}, form: map[string]string{"tagging": privateTags}, conds: []string{privateCond}, want: http.StatusOK},
		{name: "an entry under a denied prefix", cred: app, prefix: "form2", entries: []minio.PutObjectFanOutEntry{
			{Key: "ok/c"}, {Key: "secret/d"},
		}, want: http.StatusForbidden},
		{name: "an entry with denied tags", cred: app, prefix: "form3", entries: []minio.PutObjectFanOutEntry{
			{Key: "ok/e"}, {Key: "ok/f", UserTags: map[string]string{"class": "public"}},
		}, want: http.StatusForbidden},
		{name: "the form's key under a denied prefix", cred: app, prefix: "secret/form4", entries: []minio.PutObjectFanOutEntry{
			{Key: "ok/g"},
		}, want: http.StatusOK},
		{
			name: "plain POST with denied form tags (control)", cred: app, prefix: "ok/plain-tag",
			form: map[string]string{"tagging": publicTags}, conds: []string{tagCond}, want: http.StatusForbidden,
		},
		{name: "s3:PutObject without s3:PutObjectFanOut", cred: putOnly, prefix: "form6", entries: []minio.PutObjectFanOutEntry{
			{Key: "ok/i"},
		}, want: http.StatusForbidden},
	} {
		form := map[string]string{}
		for k, v := range c.form {
			form[k] = v
		}
		if c.entries != nil {
			form["x-minio-fanout-list"] = fanOutTestList(t, c.entries...)
		}
		rec := fanOutTestPostForm(t, router, bucket, c.prefix, c.cred, form, c.conds...)
		if rec.Code != c.want {
			t.Errorf("%s: %s: got %d, want %d: %s", instanceType, c.name, rec.Code, c.want, rec.Body.String())
		}
		for _, e := range c.entries {
			if written(e.Key) != (c.want == http.StatusOK) {
				t.Errorf("%s: %s: entry %s written: %v", instanceType, c.name, e.Key, written(e.Key))
			}
		}
		if c.entries != nil && written(c.prefix+"/upload.txt") {
			t.Errorf("%s: %s: the form's own key was written", instanceType, c.name)
		}
		if c.entries == nil && written(c.prefix+"/upload.txt") != (c.want == http.StatusNoContent) {
			t.Errorf("%s: %s: plain POST written: %v", instanceType, c.name, written(c.prefix+"/upload.txt"))
		}
	}
}

// TestPostPolicyFanOutEntryConditions: an entry's metadata and tags stand in
// for the form's fields of the same names, so the signed policy's
// conditions on those fields hold for each entry too; an entry that does
// not set such a field is checked as a form without it (fork note 184).
func TestPostPolicyFanOutEntryConditions(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testPostPolicyFanOutEntryConditions})
}

func testPostPolicyFanOutEntryConditions(obj ObjectLayer, instanceType, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	written := func(key string) bool {
		_, err := obj.GetObjectInfo(t.Context(), bucket, key, ObjectOptions{})
		return err == nil
	}
	tagsA := fanOutTestTagging("class", "a")
	for i, c := range []struct {
		name  string
		form  map[string]string
		cond  string
		entry minio.PutObjectFanOutEntry
		want  int
	}{
		{
			"Content-Type outside the condition",
			map[string]string{"Content-Type": "image/png"},
			`["starts-with", "$Content-Type", "image/"]`,
			minio.PutObjectFanOutEntry{Key: "ct/a", UserMetadata: map[string]string{"Content-Type": "text/html"}},
			http.StatusForbidden,
		},
		{
			"no Content-Type, type taken from the key",
			map[string]string{"Content-Type": "image/png"},
			`["starts-with", "$Content-Type", "image/"]`,
			minio.PutObjectFanOutEntry{Key: "ct/b.html"},
			http.StatusForbidden,
		},
		{
			"Content-Type inside the condition",
			map[string]string{"Content-Type": "image/png"},
			`["starts-with", "$Content-Type", "image/"]`,
			minio.PutObjectFanOutEntry{Key: "ct/c", UserMetadata: map[string]string{"content-type": "image/jpeg"}},
			http.StatusOK,
		},
		{
			"user metadata outside the condition",
			map[string]string{"x-amz-meta-level": "low"},
			`["eq", "$x-amz-meta-level", "low"]`,
			minio.PutObjectFanOutEntry{Key: "meta/a", UserMetadata: map[string]string{"X-Amz-Meta-Level": "high"}},
			http.StatusForbidden,
		},
		{
			"user metadata missing",
			map[string]string{"x-amz-meta-level": "low"},
			`["eq", "$x-amz-meta-level", "low"]`,
			minio.PutObjectFanOutEntry{Key: "meta/b"},
			http.StatusForbidden,
		},
		{
			"user metadata inside the condition",
			map[string]string{"x-amz-meta-level": "low"},
			`["eq", "$x-amz-meta-level", "low"]`,
			minio.PutObjectFanOutEntry{Key: "meta/c", UserMetadata: map[string]string{"x-amz-meta-level": "low"}},
			http.StatusOK,
		},
		{
			"tags other than the condition's",
			map[string]string{"tagging": tagsA},
			fmt.Sprintf(`["eq", "$tagging", "%s"]`, tagsA),
			minio.PutObjectFanOutEntry{Key: "tag/a", UserTags: map[string]string{"class": "b"}},
			http.StatusForbidden,
		},
		{
			"no tags",
			map[string]string{"tagging": tagsA},
			fmt.Sprintf(`["eq", "$tagging", "%s"]`, tagsA),
			minio.PutObjectFanOutEntry{Key: "tag/b"},
			http.StatusForbidden,
		},
		{
			"the condition's tags",
			map[string]string{"tagging": tagsA},
			fmt.Sprintf(`["eq", "$tagging", "%s"]`, tagsA),
			minio.PutObjectFanOutEntry{Key: "tag/c", UserTags: map[string]string{"class": "a"}},
			http.StatusOK,
		},
	} {
		form := map[string]string{"x-minio-fanout-list": fanOutTestList(t, c.entry)}
		for k, v := range c.form {
			form[k] = v
		}
		rec := fanOutTestPostForm(t, router, bucket, fmt.Sprintf("cond%d", i), root, form, c.cond)
		if rec.Code != c.want {
			t.Errorf("%s: %s: got %d, want %d: %s", instanceType, c.name, rec.Code, c.want, rec.Body.String())
		}
		if written(c.entry.Key) != (c.want == http.StatusOK) {
			t.Errorf("%s: %s: entry written: %v", instanceType, c.name, written(c.entry.Key))
		}
	}
}

// TestPostPolicyEncryptionKinds: a form that names SSE-C and another kind of
// encryption is refused, plain or fan-out, as a PUT naming both in its
// headers is: the upload takes one kind while conditions saw both (fork
// note 184).
func TestPostPolicyEncryptionKinds(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testPostPolicyEncryptionKinds})
}

func testPostPolicyEncryptionKinds(obj ObjectLayer, instanceType, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	sum := md5.Sum(key)
	for _, c := range []struct {
		name, kind, value string
		list              bool
	}{
		{"SSE-S3 and SSE-C, plain", "x-amz-server-side-encryption", "AES256", false},
		{"SSE-S3 and SSE-C, fan-out", "x-amz-server-side-encryption", "AES256", true},
		{"SSE-KMS and SSE-C, plain", "x-amz-server-side-encryption", "aws:kms", false},
	} {
		form := map[string]string{
			c.kind: c.value,
			"x-amz-server-side-encryption-customer-algorithm": "AES256",
			"x-amz-server-side-encryption-customer-key":       base64.StdEncoding.EncodeToString(key),
			"x-amz-server-side-encryption-customer-key-md5":   base64.StdEncoding.EncodeToString(sum[:]),
		}
		if c.list {
			form["x-minio-fanout-list"] = fanOutTestList(t, minio.PutObjectFanOutEntry{Key: "enc/fan"})
		}
		rec := fanOutTestPostForm(t, router, bucket, "enc", root, form, fmt.Sprintf(`["eq", "$%s", "%s"]`, c.kind, c.value),
			fmt.Sprintf(`["eq", "$x-amz-server-side-encryption-customer-key-md5", "%s"]`, form["x-amz-server-side-encryption-customer-key-md5"]))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "incompatible") {
			t.Errorf("%s: %s: got %d %s, want 400 InvalidArgument (incompatible)", instanceType, c.name, rec.Code, rec.Body.String())
		}
	}
}
