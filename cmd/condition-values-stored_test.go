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
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	minio "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/signer"
)

// TestConditionValuesFromStoredStateAndBody: conditions see the values the
// server acts on where they are not request headers (fork note 132): the
// stored tags of the object read, also by copy, select, attributes, zip,
// listing and retagging; the lock mode and legal hold of the body; a POST's
// form fields; the age of a presigned upload's signature; a copy source's
// version.
func TestConditionValuesFromStoredStateAndBody(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	const b, lb = "cvstored", "cvstoredlock"
	if err := suite.client.MakeBucket(ctx, b, minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("make bucket: %v", err)
	}
	if err := suite.client.MakeBucket(ctx, lb, minio.MakeBucketOptions{ObjectLocking: true}); err != nil {
		c.Fatalf("make lock bucket: %v", err)
	}
	put := func(bucket, object, tagging string, data []byte) minio.UploadInfo {
		opts := minio.PutObjectOptions{}
		if tagging != "" {
			k, v, _ := strings.Cut(tagging, "=")
			opts.UserTags = map[string]string{k: v}
		}
		info, err := suite.client.PutObject(ctx, bucket, object, bytes.NewReader(data), int64(len(data)), opts)
		if err != nil {
			c.Fatalf("put %s: %v", object, err)
		}
		return info
	}
	user := func(name, policyJSON string) {
		if err := suite.adm.AddCannedPolicy(ctx, "cvstored-"+name, []byte(policyJSON)); err != nil {
			c.Fatalf("policy %s: %v", name, err)
		}
		if err := suite.adm.SetUser(ctx, name, name+"-secret-key", madmin.AccountEnabled); err != nil {
			c.Fatalf("user %s: %v", name, err)
		}
		if _, err := suite.adm.AttachPolicy(ctx, madmin.PolicyAssociationReq{Policies: []string{"cvstored-" + name}, User: name}); err != nil {
			c.Fatalf("attach %s: %v", name, err)
		}
	}
	// send signs as user (empty: unsigned, for presigned URLs); withMD5
	// adds Content-MD5, which the object lock calls require.
	send := func(user, method, path, rawQuery string, headers map[string]string, body []byte, withMD5 bool) (int, string) {
		target := suite.endPoint + path
		if rawQuery != "" {
			target += "?" + rawQuery
		}
		req, err := http.NewRequest(method, target, bytes.NewReader(body))
		if err != nil {
			c.Fatalf("request %s: %v", target, err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if withMD5 {
			sum := md5.Sum(body)
			req.Header.Set("Content-Md5", base64.StdEncoding.EncodeToString(sum[:]))
		}
		if user != "" {
			sum := sha256.Sum256(body)
			req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(sum[:]))
			req = signer.SignV4(*req, user, user+"-secret-key", "", "us-east-1")
		}
		resp, err := suite.TestSuiteCommon.client.Do(req)
		if err != nil {
			c.Fatalf("do %s: %v", target, err)
		}
		defer resp.Body.Close()
		got, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(got)
	}
	expect := func(id, what string, code int, body string, allowed bool, leak string) {
		switch {
		case allowed && code/100 != 2:
			t.Errorf("%s %s: got %d, want success: %s", id, what, code, body)
		case !allowed && code/100 == 2:
			t.Errorf("%s %s: got %d, want refusal", id, what, code)
		case leak != "" && strings.Contains(body, leak):
			t.Errorf("%s %s: response carries %q", id, what, leak)
		}
	}

	// ---- Stored tags (a Deny on an existing tag).
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	zf, _ := zw.Create("inner.txt")
	zf.Write([]byte("SECRET-in-zip"))
	zw.Close()
	put(b, "cls/secret.txt", "classification=secret", []byte("SECRET-cls"))
	put(b, "cls/open.txt", "classification=open", []byte("open data"))
	put(b, "cls/data.csv", "classification=secret", []byte("name,secret\nvictim,SECRET-csv\n"))
	put(b, "cls/a.zip", "classification=secret", zbuf.Bytes())
	put(b, "cls/locked.txt", "locked=true", []byte("tags are frozen"))
	user("erin", `{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":["s3:GetObject","s3:GetObjectAttributes","s3:GetObjectTagging","s3:PutObjectTagging","s3:PutObject","s3:ListBucket"],"Resource":["arn:aws:s3:::`+b+`","arn:aws:s3:::`+b+`/*"]},
 {"Effect":"Deny","Action":["s3:GetObject","s3:GetObjectAttributes","s3:GetObjectTagging"],"Resource":"arn:aws:s3:::`+b+`/*","Condition":{"StringEquals":{"s3:ExistingObjectTag/classification":"secret"}}},
 {"Effect":"Deny","Action":"s3:PutObjectTagging","Resource":"arn:aws:s3:::`+b+`/*","Condition":{"StringEquals":{"s3:ExistingObjectTag/locked":"true"}}}
]}`)
	erin := func(id, what, method, path, rawQuery string, headers map[string]string, body []byte, allowed bool, leak string) string {
		code, got := send("erin", method, "/"+b+"/"+path, rawQuery, headers, body, false)
		expect(id, what, code, got, allowed, leak)
		return got
	}
	sel := []byte(`<?xml version="1.0" encoding="UTF-8"?><SelectObjectContentRequest><Expression>select * from S3Object</Expression><ExpressionType>SQL</ExpressionType><InputSerialization><CompressionType>NONE</CompressionType><CSV><FileHeaderInfo>NONE</FileHeaderInfo></CSV></InputSerialization><OutputSerialization><CSV/></OutputSerialization></SelectObjectContentRequest>`)
	erin("D0", "GET cls/secret.txt (control)", "GET", "cls/secret.txt", "", nil, nil, false, "SECRET")
	erin("D3a", "CopyObject cls/open.txt (control)", "PUT", "out/open.txt", "", map[string]string{"X-Amz-Copy-Source": "/" + b + "/cls/open.txt"}, nil, true, "")
	erin("D3", "CopyObject cls/secret.txt", "PUT", "out/copy.txt", "", map[string]string{"X-Amz-Copy-Source": "/" + b + "/cls/secret.txt", "X-Amz-Tagging-Directive": "REPLACE"}, nil, false, "")
	initBody := erin("D4a", "CreateMultipartUpload out/mp.bin (control)", "POST", "out/mp.bin", "uploads=", nil, nil, true, "")
	uploadID := ""
	if i := strings.Index(initBody, "<UploadId>"); i >= 0 {
		uploadID = initBody[i+10 : i+strings.Index(initBody[i:], "</UploadId>")]
	}
	erin("D4", "UploadPartCopy from cls/secret.txt", "PUT", "out/mp.bin", "partNumber=1&uploadId="+url.QueryEscape(uploadID), map[string]string{"X-Amz-Copy-Source": "/" + b + "/cls/secret.txt"}, nil, false, "")
	erin("D5", "SelectObjectContent cls/data.csv", "POST", "cls/data.csv", "select=&select-type=2", nil, sel, false, "SECRET-csv")
	erin("D6", "GetObjectAttributes cls/secret.txt", "GET", "cls/secret.txt", "attributes=", map[string]string{"X-Amz-Object-Attributes": "ETag,ObjectSize"}, nil, false, "ObjectSize")
	erin("D7", "GET cls/a.zip/inner.txt, x-minio-extract", "GET", "cls/a.zip/inner.txt", "", map[string]string{"X-Minio-Extract": "true"}, nil, false, "SECRET-in-zip")
	erin("D7b", "HEAD cls/a.zip/inner.txt, x-minio-extract", "HEAD", "cls/a.zip/inner.txt", "", map[string]string{"X-Minio-Extract": "true"}, nil, false, "")
	if code, got := send("erin", "GET", "/"+b, "list-type=2&metadata=true&prefix=cls%2F", nil, nil, false); code != http.StatusOK || strings.Contains(got, "classification=secret") || !strings.Contains(got, "classification=open") {
		t.Errorf("D7c LIST metadata=true: got %d, want the open object's tags only: %s", code, got)
	}
	erin("D9", "PutObjectTagging cls/locked.txt", "PUT", "cls/locked.txt", "tagging=", nil, []byte(`<Tagging><TagSet><Tag><Key>locked</Key><Value>false</Value></Tag></TagSet></Tagging>`), false, "")

	// ---- Object lock: the mode and the legal hold of the body.
	until := time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)
	retXML := func(mode string) []byte {
		return []byte(`<Retention xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Mode>` + mode + `</Mode><RetainUntilDate>` + until + `</RetainUntilDate></Retention>`)
	}
	holdXML := func(status string) []byte {
		return []byte(`<LegalHold xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>` + status + `</Status></LegalHold>`)
	}
	for _, o := range []string{"r1.txt", "r2.txt", "h0.txt"} {
		put(lb, o, "", []byte("locked data"))
	}
	user("rita", `{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":"s3:PutObjectRetention","Resource":"arn:aws:s3:::`+lb+`/*","Condition":{"StringEquals":{"s3:object-lock-mode":"GOVERNANCE"}}}]}`)
	user("hank", `{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":"s3:PutObjectLegalHold","Resource":"arn:aws:s3:::`+lb+`/*","Condition":{"StringEquals":{"s3:object-lock-legal-hold":"ON"}}}]}`)
	lock := func(id, what, who, object, query string, headers map[string]string, body []byte, allowed bool) {
		code, got := send(who, "PUT", "/"+lb+"/"+object, query, headers, body, true)
		expect(id, what, code, got, allowed, "")
	}
	lock("R1", "PutObjectRetention, body GOVERNANCE (control)", "rita", "r1.txt", "retention=", nil, retXML("GOVERNANCE"), true)
	lock("R2", "PutObjectRetention, body COMPLIANCE, header mode GOVERNANCE", "rita", "r2.txt", "retention=", map[string]string{"X-Amz-Object-Lock-Mode": "GOVERNANCE"}, retXML("COMPLIANCE"), false)
	lock("H1", "PutObjectLegalHold, body ON", "hank", "h0.txt", "legal-hold=", nil, holdXML("ON"), true)
	lock("H2", "PutObjectLegalHold, body OFF, header ON", "hank", "h0.txt", "legal-hold=", map[string]string{"X-Amz-Object-Lock-Legal-Hold": "ON"}, holdXML("OFF"), false)
	code, got := send("hank", "PUT", "/no-such-bucket/h0.txt", "legal-hold=", nil, holdXML("ON"), true)
	if code != http.StatusForbidden {
		t.Errorf("H3 PutObjectLegalHold on a missing bucket, without a grant there: got %d, want 403: %s", code, got)
	}

	// ---- A copy source's version.
	v1 := put(lb, "v.txt", "", []byte("SECRET-old-version"))
	v2 := put(lb, "v.txt", "", []byte("published version"))
	user("vera", `{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":["s3:GetObject","s3:GetObjectVersion"],"Resource":"arn:aws:s3:::`+lb+`/v.txt","Condition":{"StringEquals":{"s3:versionid":"`+v2.VersionID+`"}}},
 {"Effect":"Allow","Action":["s3:PutObject","s3:GetObject","s3:GetObjectVersion"],"Resource":"arn:aws:s3:::`+lb+`/vcopy/*"}]}`)
	vcopy := func(id, what, object, query, srcVersion string, allowed bool) {
		code, got := send("vera", "PUT", "/"+lb+"/vcopy/"+object, query, map[string]string{"X-Amz-Copy-Source": "/" + lb + "/v.txt?versionId=" + srcVersion}, nil, false)
		expect(id, what, code, got, allowed, "")
	}
	vcopy("X0", "CopyObject v.txt?versionId=<v2> (control)", "c0", "", v2.VersionID, true)
	vcopy("X3", "CopyObject v.txt?versionId=<v1>, destination ?versionId=<v2>", "c3", "versionId="+v2.VersionID, v1.VersionID, false)

	// ---- POST: the form's storage class.
	user("pia", `{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":"s3:PutObject","Resource":"arn:aws:s3:::`+b+`/drop/*"},
 {"Effect":"Deny","Action":"s3:PutObject","Resource":"arn:aws:s3:::`+b+`/drop/*","Condition":{"StringEquals":{"s3:x-amz-storage-class":"REDUCED_REDUNDANCY"}}},
 {"Effect":"Allow","Action":"s3:PutObject","Resource":"arn:aws:s3:::`+b+`/std/*","Condition":{"StringEquals":{"s3:x-amz-storage-class":"STANDARD"}}}]}`)
	piaClient := suite.getUserClient(c, "pia", "pia-secret-key", "")
	post := func(id, what, key, class string, header map[string]string, allowed bool) {
		pp := minio.NewPostPolicy()
		pp.SetBucket(b)
		pp.SetKey(key)
		pp.SetExpires(time.Now().Add(time.Hour))
		pp.SetUserData("storage-class", class)
		postURL, form, err := piaClient.PresignedPostPolicy(ctx, pp)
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
		req, _ := http.NewRequest(http.MethodPost, postURL.String(), &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		for k, v := range header {
			req.Header.Set(k, v)
		}
		resp, err := suite.TestSuiteCommon.client.Do(req)
		if err != nil {
			c.Fatalf("post: %v", err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		expect(id, what, resp.StatusCode, string(got), allowed, "")
	}
	post("F2", "POST drop/, form class REDUCED_REDUNDANCY", "drop/f2.txt", "REDUCED_REDUNDANCY", nil, false)
	post("F3", "POST std/, form class STANDARD", "std/f3.txt", "STANDARD", nil, true)
	post("F4", "POST std/, form class REDUCED_REDUNDANCY, header class STANDARD", "std/f4.txt", "REDUCED_REDUNDANCY", map[string]string{"X-Amz-Storage-Class": "STANDARD"}, false)

	// ---- The age of a presigned upload's signature.
	user("gina", `{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":"s3:PutObject","Resource":"arn:aws:s3:::`+b+`/age/*"},
 {"Effect":"Deny","Action":"s3:PutObject","Resource":"arn:aws:s3:::`+b+`/age/*","Condition":{"NumericGreaterThan":{"s3:signatureAge":"1500"}}}]}`)
	ginaClient := suite.getUserClient(c, "gina", "gina-secret-key", "")
	freshPut, err := ginaClient.Presign(ctx, http.MethodPut, b, "age/fresh.txt", time.Hour, nil)
	if err != nil {
		c.Fatalf("presign: %v", err)
	}
	code, got = send("", "PUT", freshPut.Path, freshPut.RawQuery, nil, []byte("x"), false)
	expect("G0", "presigned PUT used at once (control)", code, got, true, "")
	oldPut, err := ginaClient.Presign(ctx, http.MethodPut, b, "age/old.txt", time.Hour, nil)
	if err != nil {
		c.Fatalf("presign: %v", err)
	}
	time.Sleep(2500 * time.Millisecond)
	code, got = send("", "PUT", oldPut.Path, oldPut.RawQuery, nil, []byte("x"), false)
	expect("G2", "presigned PUT 2.5 s after signing", code, got, false, "")
}
