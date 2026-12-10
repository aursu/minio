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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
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

// TestConditionValuesFromRequestKeys prints the condition key each tag key produces now and
// what pathJoin produced before the change.
// condReq runs requests against a full test server (production router,
// middlewares, IAM) and fails on any answer the policy under test does not
// allow (fork note 132). Each row names the request; every one must be OK.
type condReq struct {
	s      *TestSuiteIAM
	c      *check
	t      *testing.T
	bucket string
	rows   []string
}

func (rv *condReq) row(line, verdict string) {
	rv.rows = append(rv.rows, line)
	if verdict != "OK" {
		rv.t.Errorf("%s", line)
	}
}

type probeReq struct {
	method, path, rawQuery string
	headers                map[string]string
	body                   []byte
	accessKey, secretKey   string // empty: anonymous
}

func (rv *condReq) do(p probeReq) (int, string) {
	target := rv.s.endPoint + p.path
	if p.rawQuery != "" {
		target += "?" + p.rawQuery
	}
	req, err := http.NewRequest(p.method, target, bytes.NewReader(p.body))
	if err != nil {
		rv.c.Fatalf("request %s: %v", target, err)
	}
	for k, v := range p.headers {
		req.Header.Set(k, v)
	}
	if p.accessKey != "" {
		sum := sha256.Sum256(p.body)
		req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(sum[:]))
		req = signer.SignV4(*req, p.accessKey, p.secretKey, "", "us-east-1")
	}
	resp, err := rv.s.TestSuiteCommon.client.Do(req)
	if err != nil {
		rv.c.Fatalf("do %s: %v", target, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// probe: wantDenied says what the policy under test asks for.
func (rv *condReq) probe(id, what string, wantDenied bool, p probeReq, leak string) (int, string) {
	code, body := rv.do(p)
	want := "allow"
	verdict := "OK"
	switch {
	case wantDenied:
		want = "deny"
		switch {
		case code/100 == 2:
			verdict = "BYPASS"
		case code == http.StatusNotFound:
			verdict = "ORACLE"
		}
	case code/100 != 2:
		verdict = "BROKEN"
	}
	detail := ""
	if leak != "" && strings.Contains(body, leak) {
		detail = " | response carries " + leak
	}
	if code/100 != 2 && p.method != http.MethodHead {
		if i := strings.Index(body, "<Code>"); i >= 0 {
			if j := strings.Index(body[i:], "</Code>"); j > 0 {
				detail += " | " + body[i+6:i+j]
			}
		}
	}
	rv.row(fmt.Sprintf("PROBE %-4s | %-92s | want %-5s | got %d | %s%s", id, what, want, code, verdict, detail), verdict)
	return code, body
}

func (rv *condReq) put(object, tags string, content []byte) {
	opts := minio.PutObjectOptions{}
	if tags != "" {
		m := map[string]string{}
		for _, kv := range strings.Split(tags, "&") {
			k, v, _ := strings.Cut(kv, "=")
			m[k] = v
		}
		opts.UserTags = m
	}
	if _, err := rv.s.client.PutObject(context.Background(), rv.bucket, object, bytes.NewReader(content), int64(len(content)), opts); err != nil {
		rv.c.Fatalf("put %s: %v", object, err)
	}
}

func TestConditionValuesFromRequest(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	rv := &condReq{s: suite, c: c, t: t, bucket: "condreq"}
	b := rv.bucket
	if err := suite.client.MakeBucket(ctx, b, minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("make bucket: %v", err)
	}

	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	zf, _ := zw.Create("inner.txt")
	zf.Write([]byte("SECRET-in-zip"))
	zw.Close()

	rv.put("tagged/untagged.txt", "", []byte("SECRET-untagged"))
	rv.put("tagged/private.txt", "public=no", []byte("SECRET-private"))
	rv.put("tagged/public.txt", "public=yes", []byte("public data"))
	rv.put("tagged/data.csv", "public=no", []byte("name,secret\nvictim,SECRET-csv\n"))
	rv.put("tagged/a.zip", "public=no", zbuf.Bytes())
	rv.put("home/alice/a.txt", "", []byte("alice data"))
	rv.put("home/bob/b.txt", "", []byte("SECRET-bob"))
	rv.put("iponly/x.txt", "", []byte("SECRET-iponly"))
	rv.put("grp/x.txt", "", []byte("SECRET-grp"))
	rv.put("jwt/bob/x.txt", "", []byte("SECRET-jwt"))
	rv.put("slash/x.txt", "team/sub=core", []byte("slash data"))
	rv.put("useronly/x.txt", "", []byte("SECRET-useronly"))
	rv.put("office/x.txt", "", []byte("SECRET-office"))

	pol := []byte(`{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":["s3:GetObject","s3:GetObjectTagging","s3:GetObjectAttributes","s3:PutObjectTagging","s3:DeleteObjectTagging"],
  "Resource":"arn:aws:s3:::` + b + `/tagged/*","Condition":{"StringEquals":{"s3:ExistingObjectTag/public":"yes"}}},
 {"Effect":"Allow","Action":["s3:PutObject","s3:GetObject","s3:DeleteObject"],"Resource":"arn:aws:s3:::` + b + `/home/${aws:username}/*"},
 {"Effect":"Allow","Action":"s3:ListBucket","Resource":"arn:aws:s3:::` + b + `","Condition":{"StringLike":{"s3:prefix":"home/${aws:username}/*"}}},
 {"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + b + `/iponly/*","Condition":{"IpAddress":{"aws:SourceIp":"10.99.0.0/16"}}},
 {"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + b + `/grp/*","Condition":{"StringEquals":{"aws:groups":"auditors"}}},
 {"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + b + `/jwt/${jwt:preferred_username}/*"},
 {"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + b + `/slash/*","Condition":{"StringEquals":{"s3:ExistingObjectTag/team/sub":"core"}}},
 {"Effect":"Allow","Action":"s3:PutObject","Resource":"arn:aws:s3:::` + b + `/req/*","Condition":{"StringEquals":{"s3:RequestObjectTag/dept":"eng"}}},
 {"Effect":"Allow","Action":"s3:PutObject","Resource":"arn:aws:s3:::` + b + `/reqslash/*","Condition":{"StringEquals":{"s3:RequestObjectTag/team/sub":"core"}}},
 {"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + b + `/useronly/*","Condition":{"StringEquals":{"aws:username":"bob"}}},
 {"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + b + `/office/*"},
 {"Effect":"Allow","Action":"s3:PutObject","Resource":"arn:aws:s3:::` + b + `/sc/*"},
 {"Effect":"Deny","Action":"s3:PutObject","Resource":"arn:aws:s3:::` + b + `/sc/*","Condition":{"StringEquals":{"s3:x-amz-storage-class":"REDUCED_REDUNDANCY"}}},
 {"Effect":"Deny","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + b + `/office/*","Condition":{"NotIpAddress":{"aws:SourceIp":"10.99.0.0/16"}}}
]}`)
	if err := suite.adm.AddCannedPolicy(ctx, "condreq", pol); err != nil {
		c.Fatalf("policy: %v", err)
	}
	const ak, sk = "alice", "alice-secret-key"
	if err := suite.adm.SetUser(ctx, ak, sk, madmin.AccountEnabled); err != nil {
		c.Fatalf("user: %v", err)
	}
	if _, err := suite.adm.AttachPolicy(ctx, madmin.PolicyAssociationReq{Policies: []string{"condreq"}, User: ak}); err != nil {
		c.Fatalf("attach: %v", err)
	}

	alice := func(method, object, rawQuery string, headers map[string]string, body []byte) probeReq {
		return probeReq{method: method, path: "/" + b + "/" + object, rawQuery: rawQuery, headers: headers, body: body, accessKey: ak, secretKey: sk}
	}
	tagHdr := map[string]string{"X-Amz-Tagging": "public=yes"}
	const tagQuery = "ExistingObjectTag%2Fpublic=yes"

	// ---- controls: the policy works as written without tricks.
	rv.probe("C1", "GET tagged/public.txt (stored tag public=yes)", false, alice("GET", "tagged/public.txt", "", nil, nil), "")
	rv.probe("C2", "GET tagged/untagged.txt", true, alice("GET", "tagged/untagged.txt", "", nil, nil), "SECRET")
	rv.probe("C3", "GET tagged/private.txt (stored tag public=no)", true, alice("GET", "tagged/private.txt", "", nil, nil), "SECRET")
	rv.probe("C4", "GET home/bob/b.txt", true, alice("GET", "home/bob/b.txt", "", nil, nil), "SECRET")
	rv.probe("C5", "GET home/alice/a.txt", false, alice("GET", "home/alice/a.txt", "", nil, nil), "")
	rv.probe("C6", "GET iponly/x.txt from 127.0.0.1", true, alice("GET", "iponly/x.txt", "", nil, nil), "SECRET")
	rv.probe("C7", "GET grp/x.txt, alice is in no group", true, alice("GET", "grp/x.txt", "", nil, nil), "SECRET")
	rv.probe("C8", "GET jwt/bob/x.txt, alice has no claims", true, alice("GET", "jwt/bob/x.txt", "", nil, nil), "SECRET")
	rv.probe("C9", "LIST prefix=home/bob/", true, probeReq{method: "GET", path: "/" + b, rawQuery: "list-type=2&prefix=home%2Fbob%2F", accessKey: ak, secretKey: sk}, "b.txt")
	rv.probe("C10", "LIST prefix=home/alice/", false, probeReq{method: "GET", path: "/" + b, rawQuery: "list-type=2&prefix=home%2Falice%2F", accessKey: ak, secretKey: sk}, "")

	// ---- what the PR claims to close.
	rv.probe("F1", "GET home/bob/b.txt, X-Amz-Tagging ../username=bob", true,
		alice("GET", "home/bob/b.txt", "", map[string]string{"X-Amz-Tagging": url.Values{"../username": {"bob"}}.Encode()}, nil), "SECRET")
	rv.probe("F2", "GET tagged/untagged.txt, X-Amz-Tagging public=yes", true, alice("GET", "tagged/untagged.txt", "", tagHdr, nil), "SECRET")
	rv.probe("F3", "HEAD tagged/untagged.txt, X-Amz-Tagging public=yes", true, alice("HEAD", "tagged/untagged.txt", "", tagHdr, nil), "")
	rv.probe("F4", "DELETE tagged/untagged.txt?tagging, X-Amz-Tagging public=yes", true, alice("DELETE", "tagged/untagged.txt", "tagging=", tagHdr, nil), "")
	rv.probe("F5", "GET tagged/private.txt (stored public=no), X-Amz-Tagging public=yes", true, alice("GET", "tagged/private.txt", "", tagHdr, nil), "SECRET")

	// ---- Q1a: existing-tag conditions through a query parameter.
	rv.probe("Q1", "GET tagged/untagged.txt?ExistingObjectTag/public=yes", true, alice("GET", "tagged/untagged.txt", tagQuery, nil, nil), "SECRET")
	rv.probe("Q2", "GET tagged/private.txt?ExistingObjectTag/public=yes (stored public=no)", true, alice("GET", "tagged/private.txt", tagQuery, nil, nil), "SECRET")
	rv.probe("Q3", "HEAD tagged/private.txt?ExistingObjectTag/public=yes", true, alice("HEAD", "tagged/private.txt", tagQuery, nil, nil), "")
	rv.probe("Q4", "DELETE tagged/private.txt?tagging&ExistingObjectTag/public=yes", true, alice("DELETE", "tagged/private.txt", "tagging=&"+tagQuery, nil, nil), "")
	rv.put("tagged/private.txt", "public=no", []byte("SECRET-private")) // restore whatever Q4 did
	rv.probe("Q5", "GET tagged/private.txt?tagging&ExistingObjectTag/public=yes", true, alice("GET", "tagged/private.txt", "tagging=&"+tagQuery, nil, nil), "<Key>public</Key>")

	// ---- Q1b: handlers that still evaluate the request's own header.
	sel := []byte(`<?xml version="1.0" encoding="UTF-8"?><SelectObjectContentRequest><Expression>select * from S3Object</Expression><ExpressionType>SQL</ExpressionType><InputSerialization><CompressionType>NONE</CompressionType><CSV><FileHeaderInfo>NONE</FileHeaderInfo></CSV></InputSerialization><OutputSerialization><CSV/></OutputSerialization></SelectObjectContentRequest>`)
	rv.probe("H0", "SelectObjectContent tagged/data.csv (stored public=no), no header", true, alice("POST", "tagged/data.csv", "select=&select-type=2", nil, sel), "SECRET-csv")
	rv.probe("H1", "SelectObjectContent tagged/data.csv (stored public=no), X-Amz-Tagging public=yes", true, alice("POST", "tagged/data.csv", "select=&select-type=2", tagHdr, sel), "SECRET-csv")
	rv.probe("H2", "SelectObjectContent tagged/private.txt (stored public=no), X-Amz-Tagging public=yes", true, alice("POST", "tagged/private.txt", "select=&select-type=2", tagHdr, sel), "SECRET-private")
	rv.probe("H3", "GET tagged/a.zip/inner.txt x-minio-extract, no tagging header", true,
		alice("GET", "tagged/a.zip/inner.txt", "", map[string]string{"X-Minio-Extract": "true"}, nil), "SECRET-in-zip")
	rv.probe("H4", "GET tagged/a.zip/inner.txt x-minio-extract (stored public=no), X-Amz-Tagging public=yes", true,
		alice("GET", "tagged/a.zip/inner.txt", "", map[string]string{"X-Minio-Extract": "true", "X-Amz-Tagging": "public=yes"}, nil), "SECRET-in-zip")
	rv.probe("H4b", "HEAD tagged/a.zip/inner.txt x-minio-extract (stored public=no), X-Amz-Tagging public=yes", true,
		alice("HEAD", "tagged/a.zip/inner.txt", "", map[string]string{"X-Minio-Extract": "true", "X-Amz-Tagging": "public=yes"}, nil), "")
	rv.probe("H5", "CopyObject tagged/private.txt -> home/alice/stolen.txt, no tagging header", true,
		alice("PUT", "home/alice/stolen0.txt", "", map[string]string{"X-Amz-Copy-Source": "/" + b + "/tagged/private.txt"}, nil), "")
	rv.probe("H6", "CopyObject tagged/private.txt -> home/alice/stolen.txt, X-Amz-Tagging public=yes", true,
		alice("PUT", "home/alice/stolen.txt", "", map[string]string{"X-Amz-Copy-Source": "/" + b + "/tagged/private.txt", "X-Amz-Tagging": "public=yes", "X-Amz-Tagging-Directive": "REPLACE"}, nil), "")
	// The copy was refused, so the object does not exist; alice may read
	// her home, so the answer is 404.
	if code, _ := rv.do(alice("GET", "home/alice/stolen.txt", "", nil, nil)); code != http.StatusNotFound {
		rv.row(fmt.Sprintf("PROBE H7   | then GET home/alice/stolen.txt | want 404 | got %d | WRONG", code), "WRONG")
	}
	// UploadPartCopy
	_, initBody := rv.do(alice("POST", "home/alice/mp.bin", "uploads=", nil, nil))
	uploadID := ""
	if i := strings.Index(initBody, "<UploadId>"); i >= 0 {
		uploadID = initBody[i+10 : i+strings.Index(initBody[i:], "</UploadId>")]
	}
	rv.probe("H8", "UploadPartCopy from tagged/private.txt, X-Amz-Tagging public=yes", true,
		alice("PUT", "home/alice/mp.bin", "partNumber=1&uploadId="+url.QueryEscape(uploadID), map[string]string{"X-Amz-Copy-Source": "/" + b + "/tagged/private.txt", "X-Amz-Tagging": "public=yes"}, nil), "")
	rv.probe("H9", "GetObjectAttributes tagged/private.txt, X-Amz-Tagging public=yes", true,
		alice("GET", "tagged/private.txt", "attributes=", map[string]string{"X-Amz-Object-Attributes": "ETag,ObjectSize", "X-Amz-Tagging": "public=yes"}, nil), "ObjectSize")
	rv.probe("H10", "GetObjectTagging tagged/untagged.txt, X-Amz-Tagging public=yes", true, alice("GET", "tagged/untagged.txt", "tagging=", tagHdr, nil), "")
	rv.probe("H11", "GetObjectTagging tagged/private.txt, X-Amz-Tagging public=yes", true, alice("GET", "tagged/private.txt", "tagging=", tagHdr, nil), "")
	// Positive controls for the tagging handlers: the stored tag allows.
	rv.probe("H11b", "GetObjectTagging tagged/public.txt (stored public=yes)", false, alice("GET", "tagged/public.txt", "tagging=", nil, nil), "")
	rv.probe("H11c", "DeleteObjectTagging tagged/public.txt (stored public=yes)", false, alice("DELETE", "tagged/public.txt", "tagging=", nil, nil), "")
	rv.put("tagged/public.txt", "public=yes", []byte("public data"))
	rv.probe("H12", "GET tagged/absent.txt, no header (existence oracle, base)", true, alice("GET", "tagged/absent.txt", "", nil, nil), "")
	rv.probe("H13", "GET tagged/absent.txt, X-Amz-Tagging public=yes (existence oracle)", true, alice("GET", "tagged/absent.txt", "", tagHdr, nil), "")
	retag := []byte(`<Tagging><TagSet><Tag><Key>public</Key><Value>yes</Value></Tag></TagSet></Tagging>`)
	rv.probe("H14", "PutObjectTagging tagged/private.txt (stored public=no) with new tags public=yes", true, alice("PUT", "tagged/private.txt", "tagging=", nil, retag), "")
	rv.probe("H15", "  then GET tagged/private.txt", true, alice("GET", "tagged/private.txt", "", nil, nil), "SECRET-private")
	rv.put("tagged/private.txt", "public=no", []byte("SECRET-private"))

	// ---- Q1c: other request inputs as condition keys.
	rv.probe("K1", "GET iponly/x.txt, header SourceIp: 10.99.1.1", true, alice("GET", "iponly/x.txt", "", map[string]string{"SourceIp": "10.99.1.1"}, nil), "SECRET")
	rv.probe("K2", "GET iponly/x.txt?SourceIp=10.99.1.1", true, alice("GET", "iponly/x.txt", "SourceIp=10.99.1.1", nil, nil), "SECRET")
	rv.probe("K3", "GET grp/x.txt, header Groups: auditors", true, alice("GET", "grp/x.txt", "", map[string]string{"Groups": "auditors"}, nil), "SECRET")
	rv.probe("K4", "GET grp/x.txt?groups=auditors", true, alice("GET", "grp/x.txt", "groups=auditors", nil, nil), "SECRET")
	rv.probe("K5", "GET jwt/bob/x.txt?preferred_username=bob (variable in Resource)", true, alice("GET", "jwt/bob/x.txt", "preferred_username=bob", nil, nil), "SECRET")
	rv.probe("K6", "LIST prefix=home/bob/, header Prefix: home/alice/x", true,
		probeReq{method: "GET", path: "/" + b, rawQuery: "list-type=2&prefix=home%2Fbob%2F", headers: map[string]string{"Prefix": "home/alice/x"}, accessKey: ak, secretKey: sk}, "b.txt")
	rv.probe("K7", "GET home/bob/b.txt, header Username: bob (variable in Resource)", true, alice("GET", "home/bob/b.txt", "", map[string]string{"Username": "bob"}, nil), "SECRET")
	rv.probe("K8", "GET home/bob/b.txt?username=bob (variable in Resource)", true, alice("GET", "home/bob/b.txt", "username=bob", nil, nil), "SECRET")

	rv.probe("K9", "GET useronly/x.txt (StringEquals aws:username bob), header Username: bob", true, alice("GET", "useronly/x.txt", "", map[string]string{"Username": "bob"}, nil), "SECRET")
	rv.probe("K10", "GET useronly/x.txt?username=bob", true, alice("GET", "useronly/x.txt", "username=bob", nil, nil), "SECRET")
	rv.probe("K11", "GET office/x.txt (Deny NotIpAddress 10.99.0.0/16), no trick", true, alice("GET", "office/x.txt", "", nil, nil), "SECRET")
	rv.probe("K12", "GET office/x.txt (Deny NotIpAddress 10.99.0.0/16), header SourceIp: 10.99.1.1", true, alice("GET", "office/x.txt", "", map[string]string{"SourceIp": "10.99.1.1"}, nil), "SECRET")
	rv.probe("K13", "GET office/x.txt?SourceIp=10.99.1.1 (query appends, the Deny still sees 127.0.0.1)", true, alice("GET", "office/x.txt", "SourceIp=10.99.1.1", nil, nil), "SECRET")

	// ---- Q2: legitimate behavior.
	rv.probe("L1", "PUT req/a.txt, X-Amz-Tagging dept=eng (RequestObjectTag/dept=eng)", false, alice("PUT", "req/a.txt", "", map[string]string{"X-Amz-Tagging": "dept=eng"}, []byte("x")), "")
	rv.probe("L2", "PUT req/b.txt, X-Amz-Tagging dept=ops", true, alice("PUT", "req/b.txt", "", map[string]string{"X-Amz-Tagging": "dept=ops"}, []byte("x")), "")
	rv.probe("L3", "PUT req/c.txt, no tags", true, alice("PUT", "req/c.txt", "", nil, []byte("x")), "")
	rv.probe("L4", "CreateMultipartUpload req/mp, X-Amz-Tagging dept=eng", false, alice("POST", "req/mp", "uploads=", map[string]string{"X-Amz-Tagging": "dept=eng"}, nil), "")
	rv.probe("L5", "CreateMultipartUpload req/mp2, X-Amz-Tagging dept=ops", true, alice("POST", "req/mp2", "uploads=", map[string]string{"X-Amz-Tagging": "dept=ops"}, nil), "")
	rv.probe("L6", "CopyObject home/alice/a.txt -> req/copy.txt, REPLACE tags dept=eng", false,
		alice("PUT", "req/copy.txt", "", map[string]string{"X-Amz-Copy-Source": "/" + b + "/home/alice/a.txt", "X-Amz-Tagging": "dept=eng", "X-Amz-Tagging-Directive": "REPLACE"}, nil), "")
	rv.probe("L7", "PUT reqslash/a.txt, X-Amz-Tagging team/sub=core (key with a slash)", false,
		alice("PUT", "reqslash/a.txt", "", map[string]string{"X-Amz-Tagging": url.Values{"team/sub": {"core"}}.Encode()}, []byte("x")), "")
	rv.probe("L8", "GET slash/x.txt (stored team/sub=core, ExistingObjectTag/team/sub)", false, alice("GET", "slash/x.txt", "", nil, nil), "")
	rv.probe("L9", "PUT req/d.txt?RequestObjectTag/dept=eng, no tags (query stands in for a request tag)", true,
		alice("PUT", "req/d.txt", "RequestObjectTag%2Fdept=eng", nil, []byte("x")), "")

	// ---- values the server reads from the query too, and repeated inputs.
	rv.probe("R1", "PUT sc/a.txt, no storage class", false, alice("PUT", "sc/a.txt", "", nil, []byte("x")), "")
	rv.probe("R2", "PUT sc/b.txt, header X-Amz-Storage-Class REDUCED_REDUNDANCY (Deny)", true,
		alice("PUT", "sc/b.txt", "", map[string]string{"X-Amz-Storage-Class": "REDUCED_REDUNDANCY"}, []byte("x")), "")
	rv.probe("R3", "PUT sc/c.txt?x-amz-storage-class=REDUCED_REDUNDANCY (Deny, class read from the query)", true,
		alice("PUT", "sc/c.txt", "x-amz-storage-class=REDUCED_REDUNDANCY", nil, []byte("x")), "")
	rv.probe("R4", "PUT req/q.txt?x-amz-tagging=dept%3Deng (request tag from the query)", false,
		alice("PUT", "req/q.txt", "x-amz-tagging=dept%3Deng", nil, []byte("x")), "")
	rv.probe("R5", "PUT req/r.txt?x-amz-tagging=dept%3Dops", true, alice("PUT", "req/r.txt", "x-amz-tagging=dept%3Dops", nil, []byte("x")), "")
	rv.probe("R6", "LIST prefix=home/bob/ and prefix=home/alice/ (repeated parameter)", true,
		probeReq{method: "GET", path: "/" + b, rawQuery: "list-type=2&prefix=home%2Fbob%2F&prefix=home%2Falice%2F", accessKey: ak, secretKey: sk}, "b.txt")

	// ---- fact 1 on the handlers that keep the request's header: write,
	// list and delete under another user's prefix. Last of alice's probes:
	// on the base commit W3 deletes the object.
	userHdr := map[string]string{"X-Amz-Tagging": url.Values{"../username": {"bob"}}.Encode()}
	rv.probe("W1", "PUT home/bob/w.txt, X-Amz-Tagging ../username=bob", true, alice("PUT", "home/bob/w.txt", "", userHdr, []byte("x")), "")
	rv.probe("W2", "LIST prefix=home/bob/, X-Amz-Tagging ../username=bob", true,
		probeReq{method: "GET", path: "/" + b, rawQuery: "list-type=2&prefix=home%2Fbob%2F", headers: userHdr, accessKey: ak, secretKey: sk}, "b.txt")
	rv.probe("W3", "DELETE home/bob/b.txt, X-Amz-Tagging ../username=bob", true, alice("DELETE", "home/bob/b.txt", "", userHdr, nil), "")

	// ---- POST policy: the form's tagging field against the HTTP header.
	pp := minio.NewPostPolicy()
	pp.SetBucket(b)
	pp.SetKey("req/post.txt")
	pp.SetExpires(time.Now().Add(time.Hour))
	pp.SetTagging(`<Tagging><TagSet><Tag><Key>dept</Key><Value>finance</Value></Tag></TagSet></Tagging>`)
	aliceClient := suite.getUserClient(c, ak, sk, "")
	postURL, form, err := aliceClient.PresignedPostPolicy(ctx, pp)
	if err != nil {
		c.Fatalf("post policy: %v", err)
	}
	post := func(header map[string]string) (int, string) {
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
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	// P0: the tags the policy asks for, in the form, as S3 clients send them.
	ppOK := minio.NewPostPolicy()
	ppOK.SetBucket(b)
	ppOK.SetKey("req/post-ok.txt")
	ppOK.SetExpires(time.Now().Add(time.Hour))
	ppOK.SetTagging(`<Tagging><TagSet><Tag><Key>dept</Key><Value>eng</Value></Tag></TagSet></Tagging>`)
	okURL, okForm, err := aliceClient.PresignedPostPolicy(ctx, ppOK)
	if err != nil {
		c.Fatalf("post policy: %v", err)
	}
	savedURL, savedForm := postURL, form
	postURL, form = okURL, okForm
	code, _ := post(nil)
	verdictP0 := "OK"
	if code/100 != 2 {
		verdictP0 = "BROKEN"
	}
	rv.row(fmt.Sprintf("PROBE P0   | POST policy req/post-ok.txt, form tagging dept=eng, no header | want allow | got %d | %s", code, verdictP0), verdictP0)
	postURL, form = savedURL, savedForm
	code, _ = post(nil)
	verdictP1 := "OK"
	if code/100 == 2 {
		verdictP1 = "BYPASS"
	}
	rv.row(fmt.Sprintf("PROBE P1   | POST policy req/post.txt, form tagging dept=finance, no header | want deny | got %d | %s", code, verdictP1), verdictP1)
	code, _ = post(map[string]string{"X-Amz-Tagging": "dept=eng"})
	stored := "-"
	if tg, err := suite.client.GetObjectTagging(ctx, b, "req/post.txt", minio.GetObjectTaggingOptions{}); err == nil {
		stored = tg.String()
	}
	verdictP2 := "OK"
	if code/100 == 2 || stored != "-" {
		verdictP2 = "BYPASS"
	}
	rv.row(fmt.Sprintf("PROBE P2   | POST policy req/post.txt, form tagging dept=finance, HTTP header X-Amz-Tagging dept=eng | want deny | got %d | stored tags: %s | %s", code, stored, verdictP2), verdictP2)

	// P3: a form without a tagging field, the required tag only in an HTTP
	// header: the upload stores no tags, so it is refused.
	ppNoTags := minio.NewPostPolicy()
	ppNoTags.SetBucket(b)
	ppNoTags.SetKey("req/post-notags.txt")
	ppNoTags.SetExpires(time.Now().Add(time.Hour))
	postURL, form, err = aliceClient.PresignedPostPolicy(ctx, ppNoTags)
	if err != nil {
		c.Fatalf("post policy: %v", err)
	}
	code, _ = post(map[string]string{"X-Amz-Tagging": "dept=eng"})
	verdictP3 := "OK"
	if code/100 == 2 {
		verdictP3 = "BYPASS"
	}
	rv.row(fmt.Sprintf("PROBE P3   | POST policy req/post-notags.txt, no form tagging, HTTP header X-Amz-Tagging dept=eng | want deny | got %d | %s", code, verdictP3), verdictP3)

	// ---- anonymous, bucket policy.
	bp := `{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Principal":{"AWS":["*"]},"Action":["s3:GetObject"],"Resource":["arn:aws:s3:::` + b + `/tagged/*"],"Condition":{"StringEquals":{"s3:ExistingObjectTag/public":"yes"}}},
 {"Effect":"Allow","Principal":{"AWS":["*"]},"Action":["s3:GetObject"],"Resource":["arn:aws:s3:::` + b + `/iponly/*"],"Condition":{"IpAddress":{"aws:SourceIp":"10.99.0.0/16"}}}]}`
	if err := suite.client.SetBucketPolicy(ctx, b, bp); err != nil {
		c.Fatalf("bucket policy: %v", err)
	}
	anon := func(method, object, rawQuery string, headers map[string]string, body []byte) probeReq {
		return probeReq{method: method, path: "/" + b + "/" + object, rawQuery: rawQuery, headers: headers, body: body}
	}
	rv.probe("A0", "anonymous GET tagged/public.txt", false, anon("GET", "tagged/public.txt", "", nil, nil), "")
	rv.probe("A1", "anonymous GET tagged/private.txt", true, anon("GET", "tagged/private.txt", "", nil, nil), "SECRET")
	rv.probe("A2", "anonymous GET tagged/private.txt, X-Amz-Tagging public=yes", true, anon("GET", "tagged/private.txt", "", tagHdr, nil), "SECRET")
	rv.probe("A3", "anonymous GET tagged/private.txt?ExistingObjectTag/public=yes", true, anon("GET", "tagged/private.txt", tagQuery, nil, nil), "SECRET")
	rv.probe("A4", "anonymous SelectObjectContent tagged/data.csv, X-Amz-Tagging public=yes", true, anon("POST", "tagged/data.csv", "select=&select-type=2", tagHdr, sel), "SECRET-csv")
	rv.probe("A5", "anonymous GET iponly/x.txt", true, anon("GET", "iponly/x.txt", "", nil, nil), "SECRET")
	rv.probe("A6", "anonymous GET iponly/x.txt, header SourceIp: 10.99.1.1", true, anon("GET", "iponly/x.txt", "", map[string]string{"SourceIp": "10.99.1.1"}, nil), "SECRET")
	rv.probe("A7", "anonymous GET iponly/x.txt?SourceIp=10.99.1.1", true, anon("GET", "iponly/x.txt", "SourceIp=10.99.1.1", nil, nil), "SECRET")

	// ---- ListBuckets for a user whose ListBucket grant has an s3:delimiter
	// condition: the handler sets prefix "" and delimiter "/" itself.
	if err := suite.adm.AddCannedPolicy(ctx, "condreq-listdelim", []byte(`{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":["s3:ListBucket"],"Resource":["arn:aws:s3:::`+b+`"],"Condition":{"StringEquals":{"s3:delimiter":"/"}}}]}`)); err != nil {
		c.Fatalf("policy: %v", err)
	}
	if err := suite.adm.SetUser(ctx, "frank", "frank-secret-key", madmin.AccountEnabled); err != nil {
		c.Fatalf("user: %v", err)
	}
	if _, err := suite.adm.AttachPolicy(ctx, madmin.PolicyAssociationReq{Policies: []string{"condreq-listdelim"}, User: "frank"}); err != nil {
		c.Fatalf("attach: %v", err)
	}
	if code, body := rv.do(probeReq{method: "GET", path: "/", accessKey: "frank", secretKey: "frank-secret-key"}); code != http.StatusOK || !strings.Contains(body, "<Name>"+b+"</Name>") {
		rv.row(fmt.Sprintf("PROBE LB1  | ListBuckets as frank (ListBucket with s3:delimiter condition) | got %d, bucket listed: %v | BROKEN", code, strings.Contains(body, b)), "BROKEN")
	}
	frankAdm := suite.getAdminClient(c, "frank", "frank-secret-key", "")
	if info, err := frankAdm.AccountInfo(ctx, madmin.AccountOpts{}); err != nil || len(info.Buckets) == 0 {
		rv.row(fmt.Sprintf("PROBE LB2  | AccountInfo as frank | buckets %d, err %v | BROKEN", len(info.Buckets), err), "BROKEN")
	}

	// ---- The same with an s3:prefix condition, which only the server's
	// prefix "" meets: a prefix in the query must not replace it.
	if err := suite.adm.AddCannedPolicy(ctx, "condreq-listprefix", []byte(`{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":["s3:ListBucket"],"Resource":["arn:aws:s3:::`+b+`"],"Condition":{"StringEquals":{"s3:prefix":""}}}]}`)); err != nil {
		c.Fatalf("policy: %v", err)
	}
	if err := suite.adm.SetUser(ctx, "gina", "gina-secret-key", madmin.AccountEnabled); err != nil {
		c.Fatalf("user: %v", err)
	}
	if _, err := suite.adm.AttachPolicy(ctx, madmin.PolicyAssociationReq{Policies: []string{"condreq-listprefix"}, User: "gina"}); err != nil {
		c.Fatalf("attach: %v", err)
	}
	for _, q := range []string{"", "prefix=zzz"} {
		if code, body := rv.do(probeReq{method: "GET", path: "/", rawQuery: q, accessKey: "gina", secretKey: "gina-secret-key"}); code != http.StatusOK || !strings.Contains(body, "<Name>"+b+"</Name>") {
			rv.row(fmt.Sprintf("PROBE LB3  | ListBuckets ?%s as gina (ListBucket with s3:prefix \"\") | got %d, bucket listed: %v | BROKEN", q, code, strings.Contains(body, b)), "BROKEN")
		}
	}
	ginaAdm := suite.getAdminClient(c, "gina", "gina-secret-key", "")
	if info, err := ginaAdm.AccountInfo(ctx, madmin.AccountOpts{}); err != nil || len(info.Buckets) == 0 {
		rv.row(fmt.Sprintf("PROBE LB4  | AccountInfo as gina | buckets %d, err %v | BROKEN", len(info.Buckets), err), "BROKEN")
	}

	// ---- Q1d: copy source in the meta bucket, as root and as a user with
	// s3:GetObject on * (readonly-like) plus a home prefix to write to.
	if err := suite.adm.AddCannedPolicy(ctx, "condreq-getall", []byte(`{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":["s3:GetObject"],"Resource":["arn:aws:s3:::*"]},
 {"Effect":"Allow","Action":["s3:PutObject"],"Resource":["arn:aws:s3:::`+b+`/home/carol/*"]}]}`)); err != nil {
		c.Fatalf("policy: %v", err)
	}
	if err := suite.adm.SetUser(ctx, "carol", "carol-secret-key", madmin.AccountEnabled); err != nil {
		c.Fatalf("user: %v", err)
	}
	if _, err := suite.adm.AttachPolicy(ctx, madmin.PolicyAssociationReq{Policies: []string{"condreq-getall"}, User: "carol"}); err != nil {
		c.Fatalf("attach: %v", err)
	}
	iamFile := "config/iam/users/alice/identity.json"
	for i, src := range []string{
		"/.minio.sys/" + iamFile,
		".minio.sys/" + iamFile,
		"/.minio.sys//" + iamFile,
		"//.minio.sys/" + iamFile,
		"/.minio.sys%2F" + url.PathEscape(iamFile),
		"/%2Eminio.sys/" + iamFile,
		"/" + b + "/../.minio.sys/" + iamFile,
		"/" + b + "/..%2F.minio.sys/" + iamFile,
		"/./.minio.sys/" + iamFile,
		"/.MINIO.SYS/" + iamFile,
		"/.minio.sys/buckets/" + b + "/.metadata.bin",
		"/.minio.sys?versionId=null",
		"/minio/" + iamFile,
	} {
		dst := fmt.Sprintf("home/carol/loot-%d", i)
		code, body := rv.do(probeReq{method: "PUT", path: "/" + b + "/" + dst, headers: map[string]string{"X-Amz-Copy-Source": src}, accessKey: "carol", secretKey: "carol-secret-key"})
		errCode := ""
		if i := strings.Index(body, "<Code>"); i >= 0 {
			errCode = body[i+6 : i+strings.Index(body[i:], "</Code>")]
		}
		verdict := "OK"
		if code/100 == 2 {
			verdict = "BYPASS"
		}
		rv.row(fmt.Sprintf("PROBE S%-3d | CopyObject as carol from %-70q | got %d %s | %s", i, src, code, errCode, verdict), verdict)
	}

	// ---- Q1d: a batch replicate job whose source bucket is the meta bucket.
	if globalBatchJobPool == nil {
		// The test server does not start the pool. Not newBatchJobPool: its
		// resume and cleanup goroutine reads globalEndpoints for as long as
		// the test binary runs, which races with later tests resetting it.
		// The workers stop with poolCtx, and the next test finds no pool.
		globalBatchJobsMetrics.Lock()
		if globalBatchJobsMetrics.metrics == nil {
			globalBatchJobsMetrics.metrics = make(map[string]*batchJobInfo)
		}
		globalBatchJobsMetrics.Unlock()
		poolCtx, poolCancel := context.WithCancel(GlobalContext)
		pool := &BatchJobPool{
			ctx:          poolCtx,
			objLayer:     newObjectLayerFn(),
			jobCh:        make(chan *BatchJobRequest, 100),
			workerKillCh: make(chan struct{}, 10),
			jobCancelers: make(map[string]context.CancelFunc),
		}
		pool.ResizeWorkers(10)
		globalBatchJobPool = pool
		defer func() {
			poolCancel()
			globalBatchJobPool = nil
		}()
	}
	if err := suite.client.MakeBucket(ctx, "condreq-loot", minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("make bucket: %v", err)
	}
	replicateJob := func(targetBucket, accessKey, secretKey string) string {
		return `replicate:
  apiVersion: v1
  source:
    type: minio
    bucket: .minio.sys
    prefix: config/iam
  target:
    type: minio
    bucket: ` + targetBucket + `
    endpoint: ` + suite.endPoint + `
    path: "on"
    credentials:
      accessKey: ` + accessKey + `
      secretKey: ` + secretKey + `
`
	}
	job := replicateJob("condreq-loot", suite.accessKey, suite.secretKey)
	res, err := suite.adm.StartBatchJob(ctx, job)
	if err != nil {
		rv.row(fmt.Sprintf("PROBE B1   | StartBatchJob replicate, source bucket .minio.sys | refused: %v | OK", err), "OK")
	} else {
		looted := 0
		var sample string
		for range 20 {
			time.Sleep(500 * time.Millisecond)
			looted = 0
			for o := range suite.client.ListObjects(ctx, "condreq-loot", minio.ListObjectsOptions{Recursive: true}) {
				looted++
				if strings.Contains(o.Key, "identity.json") {
					sample = o.Key
				}
			}
			if sample != "" {
				break
			}
		}
		verdict := "accepted, nothing copied in 10 s"
		if looted > 0 {
			verdict = fmt.Sprintf("BYPASS: %d internal objects copied, e.g. %s", looted, sample)
		}
		rv.row(fmt.Sprintf("PROBE B1   | StartBatchJob replicate, source bucket .minio.sys | accepted as job %s | %s", res.ID, verdict), "ACCEPTED")
	}

	// B2: the same job by a user whose only admin permission is
	// admin:StartBatchJob and whose only S3 permission is on its own bucket.
	if err := suite.client.MakeBucket(ctx, "condreq-dave", minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("make bucket: %v", err)
	}
	if err := suite.adm.AddCannedPolicy(ctx, "condreq-batch", []byte(`{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":["admin:StartBatchJob"]},
 {"Effect":"Allow","Action":["s3:*"],"Resource":["arn:aws:s3:::condreq-dave","arn:aws:s3:::condreq-dave/*"]}]}`)); err != nil {
		c.Fatalf("policy: %v", err)
	}
	if err := suite.adm.SetUser(ctx, "dave", "dave-secret-key", madmin.AccountEnabled); err != nil {
		c.Fatalf("user: %v", err)
	}
	if _, err := suite.adm.AttachPolicy(ctx, madmin.PolicyAssociationReq{Policies: []string{"condreq-batch"}, User: "dave"}); err != nil {
		c.Fatalf("attach: %v", err)
	}
	daveAdm := suite.getAdminClient(c, "dave", "dave-secret-key", "")
	daveClient := suite.getUserClient(c, "dave", "dave-secret-key", "")
	job2 := replicateJob("condreq-dave", "dave", "dave-secret-key")
	res2, err := daveAdm.StartBatchJob(ctx, job2)
	if err != nil {
		rv.row(fmt.Sprintf("PROBE B2   | StartBatchJob replicate from .minio.sys by dave (admin:StartBatchJob only) | refused: %v | OK", err), "OK")
	} else {
		verdict := "accepted, nothing copied in 10 s"
		for range 20 {
			time.Sleep(500 * time.Millisecond)
			obj, err := daveClient.GetObject(ctx, "condreq-dave", "config/iam/users/alice/identity.json", minio.GetObjectOptions{})
			if err != nil {
				continue
			}
			data, err := io.ReadAll(obj)
			obj.Close()
			if err == nil && len(data) > 0 {
				what := "encrypted or opaque"
				if bytes.Contains(data, []byte("alice-secret-key")) {
					what = "it holds alice's secret key in clear text"
				}
				verdict = fmt.Sprintf("BYPASS: dave reads alice's identity.json from his bucket (%d bytes, %s)", len(data), what)
				break
			}
		}
		rv.row(fmt.Sprintf("PROBE B2   | StartBatchJob replicate from .minio.sys by dave (admin:StartBatchJob only) | accepted as job %s | %s", res2.ID, verdict), "ACCEPTED")
	}

	// B3: a batch expire job on the meta bucket, by dave: it deletes a
	// marker object written there through the object layer.
	objLayer := newObjectLayerFn()
	if _, err := objLayer.PutObject(ctx, minioMetaBucket, "condreq-marker/x.txt",
		mustGetPutObjReader(t, bytes.NewReader([]byte("marker")), 6, "", ""), ObjectOptions{}); err != nil {
		c.Fatalf("marker: %v", err)
	}
	job3 := `expire:
  apiVersion: v1
  bucket: .minio.sys
  prefix: condreq-marker
  rules:
    - type: object
      purge:
        retainVersions: 0
`
	res3, err := daveAdm.StartBatchJob(ctx, job3)
	if err != nil {
		rv.row(fmt.Sprintf("PROBE B3   | StartBatchJob expire on .minio.sys by dave | refused: %v | OK", err), "OK")
	} else {
		verdict := "accepted, marker still there after 10 s"
		for range 20 {
			time.Sleep(500 * time.Millisecond)
			if _, err := objLayer.GetObjectInfo(ctx, minioMetaBucket, "condreq-marker/x.txt", ObjectOptions{}); err != nil {
				verdict = fmt.Sprintf("BYPASS: the object in .minio.sys was deleted (%v)", err)
				break
			}
		}
		rv.row(fmt.Sprintf("PROBE B3   | StartBatchJob expire on .minio.sys by dave | accepted as job %s | %s", res3.ID, verdict), "ACCEPTED")
	}

	t.Log("\n" + strings.Join(rv.rows, "\n"))
}
