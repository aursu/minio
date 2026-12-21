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
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/kms"
)

// A signed request replayed with another body must be refused before the
// handler acts on it (fork note 205). The requests go through a real HTTP
// server: whether a reader sees the end of the body depends on how net/http
// hands it over, which a recorder does not reproduce.

// Ways a client covers the body with its signature.
const (
	bodySignV4        = "v4"        // header-signed: payload hash and Content-MD5
	bodySignV2        = "v2"        // header-signed: Content-MD5
	bodySignPresigned = "presigned" // query-signed V4 with a signed Content-MD5
)

// Ways the body is replaced: by one of the same length, or by one followed by
// whitespace, so that a decoder stops long before the end of the body.
const (
	bodySame = "same"
	bodyPad  = "pad"
)

type bodySigCtx struct {
	t      *testing.T
	obj    ObjectLayer
	ts     *httptest.Server
	cred   auth.Credentials
	locked string // object lock and versioning
	plain  string
	upload map[string][2]string // tag -> upload ID, ETag of part 1 (part 2 in etag2)
	etag2  map[string]string
}

type bodySigCase struct {
	name    string
	method  string
	url     func(c *bodySigCtx, tag string) string
	setup   func(c *bodySigCtx, tag string)
	signed  func(c *bodySigCtx, tag string) string
	sent    func(c *bodySigCtx, tag string) string
	applied func(c *bodySigCtx, tag string) bool // the sent body took effect
	// done tells that the signed body took effect, where a failure can come
	// with 200 (DeleteObjects reports errors per key).
	done      func(c *bodySigCtx, tag string) bool
	noControl bool // the signed body cannot succeed on this stand
	// minio-go's V2 signer, which the tests use, leaves "object-lock" and
	// "restore" out of the signed resource, so it cannot sign these. The
	// V2 path of authenticateRequest is the same for every handler.
	noV2 bool
}

func TestRequestBodySignature(t *testing.T) {
	key := make([]byte, 32)
	KMS, err := kms.ParseSecretKey("body-sig-test-key:" + base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	GlobalKMS = KMS
	defer func() { GlobalKMS = nil }()

	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testRequestBodySignature,
		makeBucketOptions: MakeBucketOptions{LockEnabled: true, VersioningEnabled: true},
	})
}

func testRequestBodySignature(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ts := httptest.NewServer(router)
	defer ts.Close()
	c := &bodySigCtx{
		t: t, obj: obj, ts: ts, cred: cred, locked: bucket, plain: "plain-" + strings.ToLower(instance),
		upload: map[string][2]string{}, etag2: map[string]string{},
	}
	if st, code, msg := c.do(bodySignV4, http.MethodPut, ts.URL+"/"+c.plain, "", ""); st != http.StatusOK {
		t.Fatalf("create %s: %d %s %s", c.plain, st, code, msg)
	}

	for _, tc := range bodySigCases() {
		for _, signer := range []string{bodySignV4, bodySignV2, bodySignPresigned} {
			if signer == bodySignV2 && tc.noV2 {
				continue
			}
			for _, mode := range []string{bodySame, bodyPad} {
				tag := signer + "-" + mode
				if tc.setup != nil {
					tc.setup(c, tag)
				}
				signed, sent := bodySigBodies(mode, tc.signed(c, tag), tc.sent(c, tag))
				st, code, msg := c.do(signer, tc.method, tc.url(c, tag), signed, sent)
				if !isBodyMismatch(code, msg) {
					t.Errorf("%s %s %s %s: another body than the signed one was not refused: HTTP %d %s %q",
						instance, tc.name, signer, mode, st, code, msg)
				}
				if tc.applied != nil && tc.applied(c, tag) {
					t.Errorf("%s %s %s %s: the unsigned body took effect", instance, tc.name, signer, mode)
				}
				if tc.noControl {
					continue
				}
				if st, code, msg := c.do(signer, tc.method, tc.url(c, tag), signed, signed); st >= 300 {
					t.Errorf("%s %s %s %s: the signed body itself failed: HTTP %d %s %q", instance, tc.name, signer, mode, st, code, msg)
				} else if tc.done != nil && !tc.done(c, tag) {
					t.Errorf("%s %s %s %s: the signed body itself did not take effect", instance, tc.name, signer, mode)
				}
			}
		}
	}
}

func isBodyMismatch(code, msg string) bool {
	switch code {
	case "XAmzContentSHA256Mismatch", "BadDigest":
		return true
	case "InvalidArgument":
		return strings.Contains(msg, "checksum")
	}
	return false
}

// bodySigBodies returns the bodies to sign and to send for a mode.
func bodySigBodies(mode, signed, sent string) (string, string) {
	if mode == bodyPad {
		return signed, sent + strings.Repeat(" ", 16<<10)
	}
	pad := func(doc string, n int) string {
		if strings.HasPrefix(doc, "{") {
			return doc + strings.Repeat(" ", n)
		}
		return strings.Replace(doc, ">", strings.Repeat(" ", n)+">", 1)
	}
	if d := len(signed) - len(sent); d > 0 {
		sent = pad(sent, d)
	} else if d < 0 {
		signed = pad(signed, -d)
	}
	return signed, sent
}

// do signs a request for the body signed and sends the body sent.
func (c *bodySigCtx) do(signer, method, urlStr, signed, sent string) (int, string, string) {
	c.t.Helper()
	sb := []byte(signed)
	var req *http.Request
	var err error
	switch signer {
	case bodySignV4:
		req, err = newTestSignedRequestV4(method, urlStr, int64(len(sb)), bytes.NewReader(sb), c.cred.AccessKey, c.cred.SecretKey, nil)
	case bodySignV2:
		req, err = newTestSignedRequestV2(method, urlStr, int64(len(sb)), bytes.NewReader(sb), c.cred.AccessKey, c.cred.SecretKey, nil)
	default:
		req, err = newTestRequest(method, urlStr, int64(len(sb)), bytes.NewReader(sb))
		if err == nil {
			req.Header.Del("x-amz-content-sha256")
			presignV4ContentMD5(req, c.cred)
		}
	}
	if err != nil {
		c.t.Fatal(err)
	}
	req.Body = io.NopCloser(strings.NewReader(sent))
	if sent == "" {
		// Otherwise the client sends an empty body chunked, without a length.
		req.Body = http.NoBody
	}
	req.ContentLength = int64(len(sent))
	req.GetBody = nil
	resp, err := c.ts.Client().Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	var e struct{ Code, Message string }
	if xml.Unmarshal(data, &e) != nil {
		_ = json.Unmarshal(data, &e)
	}
	return resp.StatusCode, e.Code, e.Message
}

// presignV4ContentMD5 presigns a request with Content-MD5 among the signed
// headers, as a client does that wants the body of a presigned request
// covered.
func presignV4ContentMD5(req *http.Request, cred auth.Credentials) {
	region := globalSite.Region()
	date := UTCNow()
	scope := getScope(date, region)
	query := req.URL.Query()
	query.Set("X-Amz-Algorithm", signV4Algorithm)
	query.Set("X-Amz-Date", date.Format(iso8601Format))
	query.Set("X-Amz-Expires", "600")
	query.Set("X-Amz-SignedHeaders", "content-md5;host")
	query.Set("X-Amz-Credential", cred.AccessKey+"/"+scope)
	query.Set("X-Amz-Content-Sha256", unsignedPayload)
	signedHeaders := make(http.Header)
	signedHeaders.Set("host", req.Host)
	signedHeaders.Set("content-md5", req.Header.Get("Content-Md5"))
	queryStr := strings.ReplaceAll(query.Encode(), "+", "%20")
	canonical := getCanonicalRequest(signedHeaders, unsignedPayload, queryStr, req.URL.Path, req.Method)
	signature := getSignature(getSigningKey(cred.SecretKey, date, region, serviceS3), getStringToSign(canonical, date, scope))
	req.URL.RawQuery = query.Encode() + "&X-Amz-Signature=" + url.QueryEscape(signature)
}

func (c *bodySigCtx) put(bucket, object string) {
	c.t.Helper()
	if _, err := c.obj.PutObject(context.Background(), bucket, object, mustGetPutObjReader(c.t, bytes.NewReader([]byte("v")), 1, "", ""), ObjectOptions{}); err != nil {
		c.t.Fatal(err)
	}
}

func (c *bodySigCtx) info(bucket, object string) (ObjectInfo, bool) {
	oi, err := c.obj.GetObjectInfo(context.Background(), bucket, object, ObjectOptions{})
	return oi, err == nil
}

func bodySigCases() []bodySigCase {
	objURL := func(bucket func(*bodySigCtx) string, prefix, query string) func(*bodySigCtx, string) string {
		return func(c *bodySigCtx, tag string) string {
			return c.ts.URL + "/" + bucket(c) + "/" + prefix + tag + "?" + query
		}
	}
	bucketURL := func(bucket func(*bodySigCtx) string, query string) func(*bodySigCtx, string) string {
		return func(c *bodySigCtx, _ string) string { return c.ts.URL + "/" + bucket(c) + "?" + query }
	}
	locked := func(c *bodySigCtx) string { return c.locked }
	plain := func(c *bodySigCtx) string { return c.plain }
	doc := func(s string) func(*bodySigCtx, string) string { return func(*bodySigCtx, string) string { return s } }
	until := time.Now().AddDate(1, 0, 0).UTC().Format(time.RFC3339)
	retention := func(mode string) func(*bodySigCtx, string) string {
		return doc("<Retention><Mode>" + mode + "</Mode><RetainUntilDate>" + until + "</RetainUntilDate></Retention>")
	}
	lockConfig := func(mode string) func(*bodySigCtx, string) string {
		return doc("<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention><Mode>" +
			mode + "</Mode><Days>1</Days></DefaultRetention></Rule></ObjectLockConfiguration>")
	}
	lifecycleDoc := func(id, prefix string, days int) func(*bodySigCtx, string) string {
		return doc(fmt.Sprintf("<LifecycleConfiguration><Rule><ID>%s</ID><Status>Enabled</Status><Filter><Prefix>%s</Prefix></Filter>"+
			"<Expiration><Days>%d</Days></Expiration></Rule></LifecycleConfiguration>", id, prefix, days))
	}
	sseDoc := func(alg string) func(*bodySigCtx, string) string {
		return doc("<ServerSideEncryptionConfiguration><Rule><ApplyServerSideEncryptionByDefault><SSEAlgorithm>" + alg +
			"</SSEAlgorithm></ApplyServerSideEncryptionByDefault></Rule></ServerSideEncryptionConfiguration>")
	}
	tagDoc := func(k, v string) func(*bodySigCtx, string) string {
		return doc("<Tagging><TagSet><Tag><Key>" + k + "</Key><Value>" + v + "</Value></Tag></TagSet></Tagging>")
	}
	selectDoc := func(sql string) func(*bodySigCtx, string) string {
		return doc("<SelectObjectContentRequest><Expression>" + sql + "</Expression><ExpressionType>SQL</ExpressionType>" +
			"<InputSerialization><CSV></CSV></InputSerialization><OutputSerialization><CSV></CSV></OutputSerialization>" +
			"</SelectObjectContentRequest>")
	}
	part := func(n int, etag string) string {
		return fmt.Sprintf("<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", n, etag)
	}
	aclDoc := func(perm string) func(*bodySigCtx, string) string {
		return doc("<AccessControlPolicy><Owner><ID>o</ID></Owner><AccessControlList><Grant><Grantee><ID>o</ID></Grantee>" +
			"<Permission>" + perm + "</Permission></Grant></AccessControlList></AccessControlPolicy>")
	}

	return []bodySigCase{
		{
			name: "DeleteObjects", method: http.MethodPost,
			url: func(c *bodySigCtx, _ string) string { return c.ts.URL + "/" + c.plain + "?delete" },
			setup: func(c *bodySigCtx, tag string) {
				c.put(c.plain, "del-"+tag+"-a")
				c.put(c.plain, "del-"+tag+"-b")
			},
			signed: func(_ *bodySigCtx, tag string) string {
				return "<Delete><Object><Key>del-" + tag + "-a</Key></Object></Delete>"
			},
			sent: func(_ *bodySigCtx, tag string) string {
				return "<Delete><Object><Key>del-" + tag + "-b</Key></Object></Delete>"
			},
			applied: func(c *bodySigCtx, tag string) bool { _, ok := c.info(c.plain, "del-"+tag+"-b"); return !ok },
			done:    func(c *bodySigCtx, tag string) bool { _, ok := c.info(c.plain, "del-"+tag+"-a"); return !ok },
		},
		{
			name: "PutObjectTagging", method: http.MethodPut, url: objURL(plain, "tag-", "tagging"),
			setup:  func(c *bodySigCtx, tag string) { c.put(c.plain, "tag-"+tag) },
			signed: tagDoc("class", "public1"), sent: tagDoc("class", "secret1"),
			applied: func(c *bodySigCtx, tag string) bool {
				oi, _ := c.info(c.plain, "tag-"+tag)
				return strings.Contains(oi.UserTags, "secret1")
			},
		},
		{
			name: "PutBucketTagging", method: http.MethodPut, url: bucketURL(plain, "tagging"),
			signed: tagDoc("team", "public1"), sent: tagDoc("team", "secret1"),
			applied: func(c *bodySigCtx, _ string) bool {
				tags, _, err := globalBucketMetadataSys.GetTaggingConfig(c.plain)
				return err == nil && strings.Contains(tags.String(), "secret1")
			},
		},
		{
			name: "PutObjectRetention", method: http.MethodPut, url: objURL(locked, "ret-", "retention"),
			setup:  func(c *bodySigCtx, tag string) { c.put(c.locked, "ret-"+tag) },
			signed: retention("GOVERNANCE"), sent: retention("COMPLIANCE"),
			applied: func(c *bodySigCtx, tag string) bool {
				oi, _ := c.info(c.locked, "ret-"+tag)
				return strings.EqualFold(oi.UserDefined["x-amz-object-lock-mode"], "COMPLIANCE")
			},
		},
		{
			name: "PutObjectLegalHold", method: http.MethodPut, url: objURL(locked, "hold-", "legal-hold"),
			setup:  func(c *bodySigCtx, tag string) { c.put(c.locked, "hold-"+tag) },
			signed: doc("<LegalHold><Status>OFF</Status></LegalHold>"), sent: doc("<LegalHold><Status>ON</Status></LegalHold>"),
			applied: func(c *bodySigCtx, tag string) bool {
				oi, _ := c.info(c.locked, "hold-"+tag)
				return strings.EqualFold(oi.UserDefined["x-amz-object-lock-legal-hold"], "ON")
			},
		},
		{
			name: "PutObjectLockConfiguration", method: http.MethodPut, url: bucketURL(locked, "object-lock"),
			signed: lockConfig("GOVERNANCE"), sent: lockConfig("COMPLIANCE"), noV2: true,
			applied: func(c *bodySigCtx, _ string) bool {
				cfg, _, err := globalBucketMetadataSys.GetObjectLockConfig(c.locked)
				return err == nil && cfg.Rule != nil && string(cfg.Rule.DefaultRetention.Mode) == "COMPLIANCE"
			},
		},
		{
			name: "PutBucketVersioning", method: http.MethodPut, url: bucketURL(plain, "versioning"),
			signed:  doc("<VersioningConfiguration><Status>Suspended</Status></VersioningConfiguration>"),
			sent:    doc("<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>"),
			applied: func(c *bodySigCtx, _ string) bool { return globalBucketVersioningSys.Enabled(c.plain) },
		},
		{
			name: "PutBucketLifecycle", method: http.MethodPut, url: bucketURL(plain, "lifecycle"),
			signed: lifecycleDoc("signed", "keep/", 3650), sent: lifecycleDoc("sent", "", 1),
			applied: func(c *bodySigCtx, _ string) bool {
				lc, _, err := globalBucketMetadataSys.GetLifecycleConfig(c.plain)
				return err == nil && len(lc.Rules) > 0 && lc.Rules[0].ID == "sent"
			},
		},
		{
			name: "PutBucketEncryption", method: http.MethodPut, url: bucketURL(plain, "encryption"),
			signed: sseDoc("AES256"), sent: sseDoc("aws:kms"),
			applied: func(c *bodySigCtx, _ string) bool {
				cfg, _, err := globalBucketMetadataSys.GetSSEConfig(c.plain)
				return err == nil && string(cfg.Algo()) == "aws:kms"
			},
		},
		{
			name: "PutBucketNotification", method: http.MethodPut, url: bucketURL(plain, "notification"),
			signed: doc("<NotificationConfiguration></NotificationConfiguration>"),
			sent: doc("<NotificationConfiguration><QueueConfiguration><Queue>arn:minio:sqs::1:webhook</Queue>" +
				"<Event>s3:ObjectCreated:*</Event></QueueConfiguration></NotificationConfiguration>"),
		},
		{
			name: "PutBucketReplication", method: http.MethodPut, url: bucketURL(locked, "replication"),
			// No remote target on this stand: the signed body cannot succeed;
			// the refusal of the other body must still be the body check.
			signed:    doc("<ReplicationConfiguration><Role></Role></ReplicationConfiguration>"),
			sent:      doc("<ReplicationConfiguration><Role>arn:x</Role></ReplicationConfiguration>"),
			noControl: true,
		},
		{
			name: "PutBucketACL", method: http.MethodPut, url: bucketURL(plain, "acl"),
			signed: aclDoc("FULL_CONTROL"), sent: aclDoc("READ"),
		},
		{
			name: "PutObjectACL", method: http.MethodPut, url: objURL(plain, "acl-", "acl"),
			setup:  func(c *bodySigCtx, tag string) { c.put(c.plain, "acl-"+tag) },
			signed: aclDoc("FULL_CONTROL"), sent: aclDoc("READ"),
		},
		{
			name: "SelectObjectContent", method: http.MethodPost, url: objURL(plain, "sel-", "select&select-type=2"),
			setup:  func(c *bodySigCtx, tag string) { c.put(c.plain, "sel-"+tag) },
			signed: selectDoc("SELECT s._1 FROM S3Object s"), sent: selectDoc("SELECT bogus syntax"),
		},
		{
			name: "PostRestoreObject", method: http.MethodPost, url: objURL(plain, "rst-", "restore"),
			// The object is not transitioned: the signed body cannot succeed.
			setup:     func(c *bodySigCtx, tag string) { c.put(c.plain, "rst-"+tag) },
			signed:    doc("<RestoreRequest><Days>1</Days></RestoreRequest>"),
			sent:      doc("<RestoreRequest><Days>9</Days></RestoreRequest>"),
			noControl: true,
			noV2:      true,
		},
		{
			name: "CreateBucket", method: http.MethodPut,
			url: func(c *bodySigCtx, tag string) string { return c.ts.URL + "/cb-" + tag },
			signed: doc("<CreateBucketConfiguration><LocationConstraint>" + globalSite.Region() +
				"</LocationConstraint></CreateBucketConfiguration>"),
			sent: doc("<CreateBucketConfiguration><LocationConstraint>zz-bogus-9</LocationConstraint></CreateBucketConfiguration>"),
		},
		{
			name: "CompleteMultipartUpload", method: http.MethodPost,
			url: func(c *bodySigCtx, tag string) string {
				return c.ts.URL + "/" + c.plain + "/mpu-" + tag + "?uploadId=" + url.QueryEscape(c.upload[tag][0])
			},
			setup: func(c *bodySigCtx, tag string) {
				ctx := context.Background()
				res, err := c.obj.NewMultipartUpload(ctx, c.plain, "mpu-"+tag, ObjectOptions{})
				if err != nil {
					c.t.Fatal(err)
				}
				p1, err := c.obj.PutObjectPart(ctx, c.plain, "mpu-"+tag, res.UploadID, 1,
					mustGetPutObjReader(c.t, bytes.NewReader(bytes.Repeat([]byte("a"), 5<<20)), 5<<20, "", ""), ObjectOptions{})
				if err != nil {
					c.t.Fatal(err)
				}
				p2, err := c.obj.PutObjectPart(ctx, c.plain, "mpu-"+tag, res.UploadID, 2,
					mustGetPutObjReader(c.t, bytes.NewReader([]byte("b")), 1, "", ""), ObjectOptions{})
				if err != nil {
					c.t.Fatal(err)
				}
				c.upload[tag] = [2]string{res.UploadID, p1.ETag}
				c.etag2[tag] = p2.ETag
			},
			signed: func(c *bodySigCtx, tag string) string {
				return "<CompleteMultipartUpload>" + part(1, c.upload[tag][1]) + part(2, c.etag2[tag]) + "</CompleteMultipartUpload>"
			},
			sent: func(c *bodySigCtx, tag string) string {
				return "<CompleteMultipartUpload>" + part(1, c.upload[tag][1]) + "</CompleteMultipartUpload>"
			},
			applied: func(c *bodySigCtx, tag string) bool { _, ok := c.info(c.plain, "mpu-"+tag); return ok },
			done: func(c *bodySigCtx, tag string) bool {
				oi, ok := c.info(c.plain, "mpu-"+tag)
				return ok && oi.Size == 5<<20+1
			},
		},
	}
}

// The admin heal options are JSON, read with a decoder: the same rule holds
// for admin requests (V4 header-signed only).
func TestHealRequestBodySignature(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	bed, err := prepareAdminErasureTestBed(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer bed.TearDown()
	if err = bed.objLayer.MakeBucket(ctx, "healbucket", MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(bed.router)
	defer ts.Close()
	c := &bodySigCtx{t: t, ts: ts, cred: globalActiveCred}
	target := ts.URL + adminPathPrefix + adminAPIVersionPrefix + "/heal/healbucket?forceStart=true"
	for _, mode := range []string{bodySame, bodyPad} {
		signed, sent := bodySigBodies(mode, `{"recursive":false,"dryRun":true}`, `{"recursive":true,"dryRun":true}`)
		if st, code, msg := c.do(bodySignV4, http.MethodPost, target, signed, sent); !isBodyMismatch(code, msg) {
			t.Errorf("heal %s: another body than the signed one was not refused: HTTP %d %s %q", mode, st, code, msg)
		}
		if st, code, msg := c.do(bodySignV4, http.MethodPost, target, signed, signed); st >= 300 {
			t.Errorf("heal %s: the signed body itself failed: HTTP %d %s %q", mode, st, code, msg)
		}
	}
}
