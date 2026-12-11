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
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	minio "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/signer"
)

// usReq is one request of TestUploadSettingsConditionValues. Headers are
// assigned as given, so an empty or a repeated header stays one.
type usReq struct {
	method, path, rawQuery string
	headers                map[string][]string
	body                   []byte
}

// TestUploadSettingsConditionValues: the tags and the storage class a policy
// condition reads are the ones the request stores, whichever place the
// client puts them in: header, query (any spelling), POST form,
// PutObjectTagging body, CopyObject, archive entries (fork note 132).
func TestUploadSettingsConditionValues(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	const b = "upset"
	if err := suite.client.MakeBucket(ctx, b, minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("make bucket: %v", err)
	}
	put := func(object string, opts minio.PutObjectOptions) {
		if _, err := suite.client.PutObject(ctx, b, object, bytes.NewReader([]byte("data")), 4, opts); err != nil {
			c.Fatalf("put %s: %v", object, err)
		}
	}
	put("src/y.txt", minio.PutObjectOptions{})
	put("src/rr.txt", minio.PutObjectOptions{StorageClass: "REDUCED_REDUNDANCY"})
	for _, o := range []string{"must/t1.txt", "must/t2.txt"} {
		put(o, minio.PutObjectOptions{UserTags: map[string]string{"dept": "eng"}})
	}

	// must/: only with request tag dept=eng. drop/: never with tag
	// public=yes or class REDUCED_REDUNDANCY. std/: only with class STANDARD.
	policy := `{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":"s3:PutObject","Resource":"arn:aws:s3:::` + b + `/drop/*"},
 {"Effect":"Deny","Action":"s3:PutObject","Resource":"arn:aws:s3:::` + b + `/drop/*","Condition":{"StringEquals":{"s3:RequestObjectTag/public":"yes"}}},
 {"Effect":"Deny","Action":"s3:PutObject","Resource":"arn:aws:s3:::` + b + `/drop/*","Condition":{"StringEquals":{"s3:x-amz-storage-class":"REDUCED_REDUNDANCY"}}},
 {"Effect":"Allow","Action":["s3:PutObject","s3:PutObjectTagging"],"Resource":"arn:aws:s3:::` + b + `/must/*","Condition":{"StringEquals":{"s3:RequestObjectTag/dept":"eng"}}},
 {"Effect":"Allow","Action":"s3:PutObject","Resource":"arn:aws:s3:::` + b + `/std/*","Condition":{"StringEquals":{"s3:x-amz-storage-class":"STANDARD"}}},
 {"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + b + `/src/*"}
]}`
	if err := suite.adm.AddCannedPolicy(ctx, "upset-quin", []byte(policy)); err != nil {
		c.Fatalf("policy: %v", err)
	}
	if err := suite.adm.SetUser(ctx, "quin", "quin-secret-key", madmin.AccountEnabled); err != nil {
		c.Fatalf("user: %v", err)
	}
	if _, err := suite.adm.AttachPolicy(ctx, madmin.PolicyAssociationReq{Policies: []string{"upset-quin"}, User: "quin"}); err != nil {
		c.Fatalf("attach: %v", err)
	}

	send := func(p usReq, accessKey, secretKey string) int {
		target := suite.endPoint + p.path
		if p.rawQuery != "" {
			target += "?" + p.rawQuery
		}
		req, err := http.NewRequest(p.method, target, bytes.NewReader(p.body))
		if err != nil {
			c.Fatalf("request %s: %v", target, err)
		}
		for k, vs := range p.headers {
			req.Header[k] = append([]string(nil), vs...)
		}
		sum := sha256.Sum256(p.body)
		req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(sum[:]))
		req = signer.SignV4(*req, accessKey, secretKey, "", "us-east-1")
		resp, err := suite.TestSuiteCommon.client.Do(req)
		if err != nil {
			c.Fatalf("do %s: %v", target, err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	stored := func(object string) (tags, class string, ok bool) {
		oi, err := newObjectLayerFn().GetObjectInfo(ctx, b, object, ObjectOptions{})
		if err != nil {
			return "", "", false
		}
		return oi.UserTags, oi.StorageClass, true
	}
	hdr := func(kv ...string) map[string][]string {
		m := map[string][]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = append(m[kv[i]], kv[i+1])
		}
		return m
	}
	cp := func(src string, kv ...string) map[string][]string {
		return hdr(append([]string{"X-Amz-Copy-Source", "/" + b + "/" + src}, kv...)...)
	}
	snow := func(kv ...string) map[string][]string {
		return hdr(append([]string{"X-Amz-Meta-Snowball-Auto-Extract", "true", "X-Amz-Meta-Minio-Snowball-Prefix", "drop"}, kv...)...)
	}
	mkTar := func(name string, pax map[string]string) []byte {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		h := &tar.Header{Name: name, Mode: 0o644, Size: 9, ModTime: time.Now(), Typeflag: tar.TypeReg}
		if pax != nil {
			h.Format, h.PAXRecords = tar.FormatPAX, pax
		}
		if err := tw.WriteHeader(h); err != nil {
			c.Fatalf("tar: %v", err)
		}
		tw.Write([]byte("extracted"))
		tw.Close()
		return buf.Bytes()
	}
	tagXML := func(kv ...string) []byte {
		s := `<Tagging><TagSet>`
		for i := 0; i+1 < len(kv); i += 2 {
			s += `<Tag><Key>` + kv[i] + `</Key><Value>` + kv[i+1] + `</Value></Tag>`
		}
		return []byte(s + `</TagSet></Tagging>`)
	}

	// want: the status class (2 = success, 4 = refused) or an exact code;
	// on success the object must be stored with tags and class as given
	// ("" = none / STANDARD).
	cases := []struct {
		id, what  string
		req       usReq
		want      int
		object    string
		tags, sc  string
		asRoot    bool
		storedNot bool // no object may be stored
	}{
		// Controls: allowed, stored as asked.
		{"C1", "PUT must/, header tags dept=eng", usReq{"PUT", "/" + b + "/must/c1.txt", "", hdr("X-Amz-Tagging", "dept=eng"), []byte("x")}, 2, "must/c1.txt", "dept=eng", "STANDARD", false, false},
		{"C2", "PUT must/?x-amz-tagging=dept=eng", usReq{"PUT", "/" + b + "/must/c2.txt", "x-amz-tagging=dept%3Deng", nil, []byte("x")}, 2, "must/c2.txt", "dept=eng", "STANDARD", false, false},
		{"C3", "PUT must/?X-Amz-Tagging=dept=eng", usReq{"PUT", "/" + b + "/must/c3.txt", "X-Amz-Tagging=dept%3Deng", nil, []byte("x")}, 2, "must/c3.txt", "dept=eng", "STANDARD", false, false},
		{"C4", "PUT std/?x-amz-storage-class=STANDARD", usReq{"PUT", "/" + b + "/std/c4.txt", "x-amz-storage-class=STANDARD", nil, []byte("x")}, 2, "std/c4.txt", "", "STANDARD", false, false},
		{"C5", "PutObjectTagging must/t2.txt, body dept=eng", usReq{"PUT", "/" + b + "/must/t2.txt", "tagging=", nil, tagXML("dept", "eng")}, 2, "must/t2.txt", "dept=eng", "STANDARD", false, false},
		{"C6", "CopyObject -> must/, header tags dept=eng, tagging REPLACE", usReq{"PUT", "/" + b + "/must/c6.txt", "", cp("src/y.txt", "X-Amz-Tagging", "dept=eng", "X-Amz-Tagging-Directive", "REPLACE"), nil}, 2, "must/c6.txt", "dept=eng", "STANDARD", false, false},
		{"C7", "CopyObject src/rr.txt -> std/?x-amz-storage-class=STANDARD", usReq{"PUT", "/" + b + "/std/c7.txt", "x-amz-storage-class=STANDARD", cp("src/rr.txt"), nil}, 2, "std/c7.txt", "", "STANDARD", false, false},
		{"C8", "CopyObject src/rr.txt -> std/?X-Amz-Storage-Class=STANDARD (header spelling)", usReq{"PUT", "/" + b + "/std/c8.txt", "X-Amz-Storage-Class=STANDARD", cp("src/rr.txt"), nil}, 2, "std/c8.txt", "", "STANDARD", false, false},
		{"C9", "PutObjectExtract into drop/, plain tar", usReq{"PUT", "/" + b + "/drop/c9.tar", "", snow(), mkTar("c9.txt", nil)}, 2, "drop/c9.txt", "", "STANDARD", false, false},
		// The root user: a copy's tags follow the tagging directive only.
		{"R1", "CopyObject as root, header tags, metadata REPLACE, tagging COPY", usReq{"PUT", "/" + b + "/drop/r1.txt", "", cp("src/y.txt", "X-Amz-Tagging", "public=yes", "X-Amz-Metadata-Directive", "REPLACE"), nil}, 2, "drop/r1.txt", "", "STANDARD", true, false},
		{"R2", "CopyObject as root, ?x-amz-tagging=public=yes, metadata REPLACE, tagging COPY", usReq{"PUT", "/" + b + "/drop/r2.txt", "x-amz-tagging=public%3Dyes", cp("src/y.txt", "X-Amz-Metadata-Directive", "REPLACE"), nil}, 2, "drop/r2.txt", "", "STANDARD", true, false},

		// Values the condition saw and the request did not store.
		{"Q1", "PUT must/?x-amz-tagging=dept=eng, empty X-Amz-Tagging header", usReq{"PUT", "/" + b + "/must/q1.txt", "x-amz-tagging=dept%3Deng", hdr("X-Amz-Tagging", ""), []byte("x")}, 4, "must/q1.txt", "", "", false, true},
		{"Q3", "PutObjectTagging must/t1.txt?x-amz-tagging=dept=eng, empty tag set", usReq{"PUT", "/" + b + "/must/t1.txt", "tagging=&x-amz-tagging=dept%3Deng", nil, tagXML()}, 4, "must/t1.txt", "dept=eng", "STANDARD", false, false},
		{"Q4", "CopyObject -> drop/?x-amz-storage-class=REDUCED_REDUNDANCY, empty class header", usReq{"PUT", "/" + b + "/drop/q4.txt", "x-amz-storage-class=REDUCED_REDUNDANCY", cp("src/y.txt", "X-Amz-Storage-Class", ""), nil}, 2, "drop/q4.txt", "", "STANDARD", false, false},
		{"Q14", "CopyObject -> must/?x-amz-tagging=dept=eng, tagging COPY", usReq{"PUT", "/" + b + "/must/q14.txt", "x-amz-tagging=dept%3Deng", cp("src/y.txt"), nil}, 4, "must/q14.txt", "", "", false, true},
		{"Q14a", "CopyObject -> must/, header tags dept=eng, tagging COPY", usReq{"PUT", "/" + b + "/must/q14a.txt", "", cp("src/y.txt", "X-Amz-Tagging", "dept=eng"), nil}, 4, "must/q14a.txt", "", "", false, true},
		{"Q14b", "CopyObject -> must/?x-amz-tagging=dept=eng, tagging REPLACE", usReq{"PUT", "/" + b + "/must/q14b.txt", "x-amz-tagging=dept%3Deng", cp("src/y.txt", "X-Amz-Tagging-Directive", "REPLACE"), nil}, 4, "must/q14b.txt", "", "", false, true},
		{"Q8", "PutObjectExtract into drop/, PAX tags public=yes and class REDUCED_REDUNDANCY", usReq{"PUT", "/" + b + "/drop/q8.tar", "", snow(), mkTar("q8.txt", map[string]string{
			"minio.metadata.X-Amz-Tagging": "public=yes", "minio.metadata.X-Amz-Storage-Class": "REDUCED_REDUNDANCY",
		})}, 4, "drop/q8.txt", "", "", false, true},
		{"Q8b", "PutObjectExtract into drop/, PAX class REDUCED_REDUNDANCY only", usReq{"PUT", "/" + b + "/drop/q8b.tar", "", snow(), mkTar("q8b.txt", map[string]string{
			"minio.metadata.X-Amz-Storage-Class": "REDUCED_REDUNDANCY",
		})}, 4, "drop/q8b.txt", "", "", false, true},
		{"Q8d", "PutObjectExtract into drop/, PAX tags public=yes only", usReq{"PUT", "/" + b + "/drop/q8d.tar", "", snow(), mkTar("q8d.txt", map[string]string{
			"minio.metadata.X-Amz-Tagging": "public=yes",
		})}, 4, "drop/q8d.txt", "", "", false, true},
		{"Q8c", "PutObjectExtract into drop/, PAX tags that do not parse", usReq{"PUT", "/" + b + "/drop/q8c.tar", "", snow(), mkTar("q8c.txt", map[string]string{
			"minio.metadata.X-Amz-Tagging": "a=1&a=2",
		})}, 4, "drop/q8c.txt", "", "", false, true},

		// A setting given more than once has no one value: refused.
		{"Q6", "PUT drop/?X-Amz-Storage-Class=STANDARD&x-amz-storage-class=REDUCED_REDUNDANCY", usReq{"PUT", "/" + b + "/drop/q6.txt", "X-Amz-Storage-Class=STANDARD&x-amz-storage-class=REDUCED_REDUNDANCY", nil, []byte("x")}, http.StatusBadRequest, "drop/q6.txt", "", "", false, true},
		{"Q7", "PUT drop/?X-Amz-Tagging=dept=eng&x-amz-tagging=public=yes", usReq{"PUT", "/" + b + "/drop/q7.txt", "X-Amz-Tagging=dept%3Deng&x-amz-tagging=public%3Dyes", nil, []byte("x")}, http.StatusBadRequest, "drop/q7.txt", "", "", false, true},
		{"Q9", "PUT std/?x-amz-storage-class=STANDARD&x-amz-storage-class=REDUCED_REDUNDANCY", usReq{"PUT", "/" + b + "/std/q9.txt", "x-amz-storage-class=STANDARD&x-amz-storage-class=REDUCED_REDUNDANCY", nil, []byte("x")}, http.StatusBadRequest, "std/q9.txt", "", "", false, true},
		{"Q10", "PUT std/, two X-Amz-Storage-Class headers", usReq{"PUT", "/" + b + "/std/q10.txt", "", hdr("X-Amz-Storage-Class", "STANDARD", "X-Amz-Storage-Class", "REDUCED_REDUNDANCY"), []byte("x")}, http.StatusBadRequest, "std/q10.txt", "", "", false, true},
		{"Q11", "PUT drop/, two X-Amz-Tagging headers", usReq{"PUT", "/" + b + "/drop/q11.txt", "", hdr("X-Amz-Tagging", "dept=eng", "X-Amz-Tagging", "public=yes"), []byte("x")}, http.StatusBadRequest, "drop/q11.txt", "", "", false, true},
		{"Q13", "PUT must/?x-amz-tagging=dept=eng&x-amz-tagging=x", usReq{"PUT", "/" + b + "/must/q13.txt", "x-amz-tagging=dept%3Deng&x-amz-tagging=x", nil, []byte("x")}, http.StatusBadRequest, "must/q13.txt", "", "", false, true},
		{"Q12", "PUT drop/?x-amz-tagging=public=yes&public=yes (tags that do not parse)", usReq{"PUT", "/" + b + "/drop/q12.txt", "x-amz-tagging=public%3Dyes%26public%3Dyes", nil, []byte("x")}, http.StatusBadRequest, "drop/q12.txt", "", "", false, true},
		{"Q17", "PUT drop/?x-amz-storage-class=NOSUCHCLASS", usReq{"PUT", "/" + b + "/drop/q17.txt", "x-amz-storage-class=NOSUCHCLASS", nil, []byte("x")}, http.StatusBadRequest, "drop/q17.txt", "", "", false, true},
		{"Q15", "CreateMultipartUpload drop/?X-Amz-Tagging=dept=eng&x-amz-tagging=public=yes", usReq{"POST", "/" + b + "/drop/q15.txt", "uploads=&X-Amz-Tagging=dept%3Deng&x-amz-tagging=public%3Dyes", nil, nil}, http.StatusBadRequest, "", "", "", false, false},
		{"Q16", "CreateMultipartUpload must/?x-amz-tagging=dept=eng, empty X-Amz-Tagging header", usReq{"POST", "/" + b + "/must/q16.txt", "uploads=&x-amz-tagging=dept%3Deng", hdr("X-Amz-Tagging", ""), nil}, 4, "", "", "", false, false},
	}
	for _, tc := range cases {
		ak, sk := "quin", "quin-secret-key"
		if tc.asRoot {
			ak, sk = suite.accessKey, suite.secretKey
		}
		code := send(tc.req, ak, sk)
		switch {
		case tc.want < 10 && code/100 != tc.want, tc.want >= 10 && code != tc.want:
			t.Errorf("%s %s: got %d, want %d", tc.id, tc.what, code, tc.want)
			continue
		}
		if tc.object == "" {
			continue
		}
		tags, class, ok := stored(tc.object)
		switch {
		case tc.storedNot && ok:
			t.Errorf("%s %s: refused, but %s is stored (tags %q, class %q)", tc.id, tc.what, tc.object, tags, class)
		case !tc.storedNot && !ok:
			t.Errorf("%s %s: %s is not stored", tc.id, tc.what, tc.object)
		case !tc.storedNot && (tags != tc.tags || class != tc.sc):
			t.Errorf("%s %s: stored tags %q class %q, want %q %q", tc.id, tc.what, tags, class, tc.tags, tc.sc)
		}
	}

	// POST policy: the upload stores the form's tagging field only, so the
	// URL's query is not a source of request tags.
	quinClient := suite.getUserClient(c, "quin", "quin-secret-key", "")
	post := func(key, rawQuery string) int {
		pp := minio.NewPostPolicy()
		pp.SetBucket(b)
		pp.SetKey(key)
		pp.SetExpires(time.Now().Add(time.Hour))
		postURL, form, err := quinClient.PresignedPostPolicy(ctx, pp)
		if err != nil {
			c.Fatalf("post policy: %v", err)
		}
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range form {
			mw.WriteField(k, v)
		}
		fw, _ := mw.CreateFormFile("file", "post.txt")
		fw.Write([]byte("posted"))
		mw.Close()
		u := *postURL
		u.RawQuery = rawQuery
		req, _ := http.NewRequest(http.MethodPost, u.String(), &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, err := suite.TestSuiteCommon.client.Do(req)
		if err != nil {
			c.Fatalf("post: %v", err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post("must/q2.txt", url.Values{"x-amz-tagging": {"dept=eng"}}.Encode()); code/100 == 2 {
		tags, _, _ := stored("must/q2.txt")
		t.Errorf("Q2 POST must/?x-amz-tagging=dept=eng without a tagging field: got %d, stored tags %q", code, tags)
	}
}
