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
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/signer"
	"github.com/minio/minio/internal/auth"
	xhttp "github.com/minio/minio/internal/http"
)

// A request signed with Signature V4 must not act on an x-amz-* header its
// signature does not cover (CVE-2026-97731, CVE-2026-122267). Runs through
// the production router, where x-amz-copy-source alone selects CopyObject.
func TestUnsignedAmzHeaders(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testUnsignedAmzHeaders})
}

func testUnsignedAmzHeaders(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	secret := []byte("victim's bytes")
	if _, err := obj.PutObject(ctx, bucket, "victim", mustGetPutObjReader(t, bytes.NewReader(secret), int64(len(secret)), "", ""), ObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	copySource := SlashSeparator + bucket + SlashSeparator + "victim"
	body := []byte("uploaded")

	presigned := func(object string) *http.Request {
		req, err := http.NewRequest(http.MethodPut, "http://localhost/"+bucket+"/"+object, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if err = preSignV4(req, cred.AccessKey, cred.SecretKey, 300); err != nil {
			t.Fatal(err)
		}
		return req
	}
	// The URL carries no payload hash, so the server takes it from the header.
	presignedNoHash := func(object string) *http.Request {
		req, err := http.NewRequest(http.MethodPut, "http://localhost/"+bucket+"/"+object, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		return signer.PreSignV4(*req, cred.AccessKey, cred.SecretKey, "", globalSite.Region(), 300)
	}
	signed := func(object string, data []byte, headers map[string]string) *http.Request {
		req, err := newTestSignedRequestV4(http.MethodPut, "http://localhost/"+bucket+"/"+object, int64(len(data)), bytes.NewReader(data), cred.AccessKey, cred.SecretKey, headers)
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	streaming := func(object string) *http.Request {
		req, err := newTestStreamingSignedRequest(http.MethodPut, "http://localhost/"+bucket+"/"+object, int64(len(body)), 1024, bytes.NewReader(body), cred.AccessKey, cred.SecretKey)
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	// The chunks are unsigned; with a signed-chunk payload type only the
	// request's own signature is valid, which is checked first.
	trailer := func(object, payload string) *http.Request {
		req, err := http.NewRequest(http.MethodPut, "http://localhost/"+bucket+"/"+object, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(xhttp.AmzContentSha256, payload)
		return signer.SignV4Trailer(*req, cred.AccessKey, cred.SecretKey, "", globalSite.Region(),
			http.Header{"X-Amz-Checksum-Crc32": {unsignedTrailerCRC(body)}})
	}
	with := func(req *http.Request, name string, values ...string) *http.Request {
		req.Header[http.CanonicalHeaderKey(name)] = values
		return req
	}

	for _, tc := range []struct {
		name string
		req  func(object string) *http.Request
		want APIErrorCode
		data []byte // what the object holds after a success
	}{
		{"presigned", presigned, ErrNone, body},
		{"presigned-copy-source", func(o string) *http.Request {
			return with(presigned(o), xhttp.AmzCopySource, copySource)
		}, ErrUnsignedHeaders, nil},
		{"presigned-copy-source-empty-first", func(o string) *http.Request {
			return with(presigned(o), xhttp.AmzCopySource, "", copySource)
		}, ErrUnsignedHeaders, nil},
		{"presigned-tagging", func(o string) *http.Request {
			return with(presigned(o), xhttp.AmzObjectTagging, "a=b")
		}, ErrUnsignedHeaders, nil},
		{"presigned-source-etag", func(o string) *http.Request {
			return with(presigned(o), xhttp.MinIOSourceETag, "forged")
		}, ErrUnsignedHeaders, nil},
		{"presigned-same-sha256", func(o string) *http.Request {
			return with(presignedNoHash(o), xhttp.AmzContentSha256, unsignedPayload)
		}, ErrNone, body},
		{"presigned-other-sha256", func(o string) *http.Request {
			return with(presignedNoHash(o), xhttp.AmzContentSha256, emptySHA256)
		}, ErrSignatureDoesNotMatch, nil},
		{"signed", func(o string) *http.Request { return signed(o, body, nil) }, ErrNone, body},
		{"signed-copy", func(o string) *http.Request {
			return signed(o, nil, map[string]string{xhttp.AmzCopySource: copySource})
		}, ErrNone, secret},
		{"signed-copy-source-added", func(o string) *http.Request {
			return with(signed(o, nil, nil), xhttp.AmzCopySource, copySource)
		}, ErrUnsignedHeaders, nil},
		{"signed-source-etag-added", func(o string) *http.Request {
			return with(signed(o, body, nil), xhttp.MinIOSourceETag, "forged")
		}, ErrUnsignedHeaders, nil},
		{"streaming", streaming, ErrNone, body},
		{"streaming-tagging-added", func(o string) *http.Request {
			return with(streaming(o), xhttp.AmzObjectTagging, "a=b")
		}, ErrUnsignedHeaders, nil},
		{"streaming-trailer-tagging-added", func(o string) *http.Request {
			return with(trailer(o, streamingContentSHA256Trailer), xhttp.AmzObjectTagging, "a=b")
		}, ErrUnsignedHeaders, nil},
		{"unsigned-trailer", func(o string) *http.Request {
			return trailer(o, unsignedPayloadTrailer)
		}, ErrNone, body},
		{"unsigned-trailer-tagging-added", func(o string) *http.Request {
			return with(trailer(o, unsignedPayloadTrailer), xhttp.AmzObjectTagging, "a=b")
		}, ErrUnsignedHeaders, nil},
	} {
		t.Run(strings.ReplaceAll(instance, " ", "-")+"/"+tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, tc.req(tc.name))

			if tc.want != ErrNone {
				var response APIErrorResponse
				_ = xml.Unmarshal(rec.Body.Bytes(), &response)
				apiErr := errorCodes.ToAPIErr(tc.want)
				if rec.Code != apiErr.HTTPStatusCode || response.Code != apiErr.Code || response.Message != apiErr.Description {
					t.Errorf("HTTP %d %s, want %d %s", rec.Code, rec.Body.String(), apiErr.HTTPStatusCode, apiErr.Description)
				}
				if _, err := obj.GetObjectInfo(ctx, bucket, tc.name, ObjectOptions{}); !isErrObjectNotFound(err) {
					t.Errorf("the refused request wrote the object: %v", err)
				}
				return
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("HTTP %d %s, want 200", rec.Code, rec.Body.String())
			}
			var got bytes.Buffer
			if err := GetObject(ctx, obj, bucket, tc.name, 0, int64(len(tc.data)), &got, "", ObjectOptions{}); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Bytes(), tc.data) {
				t.Errorf("object holds %q, want %q", got.Bytes(), tc.data)
			}
		})
	}
}

// A signature joins the values of a repeated header with ",", and handlers
// read the first value. A signed value that has a comma, sent as two headers,
// keeps its signature and must not act as its first part.
func TestSignedHeaderValueSplit(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testSignedHeaderValueSplit})
}

func testSignedHeaderValueSplit(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	for object, data := range map[string]string{"report": "short", "report,final.txt": "final"} {
		if _, err := obj.PutObject(ctx, bucket, object, mustGetPutObjReader(t, strings.NewReader(data), int64(len(data)), "", ""), ObjectOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	if err := tw.WriteHeader(&tar.Header{Name: "file", Mode: 0o600, Size: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	// stored returns the data of an object, or "" when there is none.
	stored := func(object string) string {
		oi, err := obj.GetObjectInfo(ctx, bucket, object, ObjectOptions{})
		if isErrObjectNotFound(err) {
			return ""
		}
		if err != nil {
			t.Fatal(err)
		}
		var got bytes.Buffer
		if err = GetObject(ctx, obj, bucket, object, 0, oi.Size, &got, "", ObjectOptions{}); err != nil {
			t.Fatal(err)
		}
		return got.String()
	}
	notSigned := errorCodes.ToAPIErr(ErrUnsignedHeaders).Description

	for _, s := range []struct {
		name string
		sign func(r *http.Request) (*http.Request, error)
	}{
		{"signed-v4", func(r *http.Request) (*http.Request, error) {
			r.Header.Set(xhttp.AmzContentSha256, unsignedPayload)
			return r, signRequestV4(r, cred.AccessKey, cred.SecretKey)
		}},
		{"presigned-v4", func(r *http.Request) (*http.Request, error) {
			return signer.PreSignV4(*r, cred.AccessKey, cred.SecretKey, "", globalSite.Region(), 300), nil
		}},
		{"presigned-v2", func(r *http.Request) (*http.Request, error) {
			return r, preSignV2(r, cred.AccessKey, cred.SecretKey, 300)
		}},
	} {
		for _, split := range []bool{false, true} {
			name := fmt.Sprintf("%s-%t", s.name, split)
			// send signs the request with header set to value, and splits the
			// value at its comma when split is set.
			send := func(object string, body []byte, header, value string, more map[string]string) *httptest.ResponseRecorder {
				req, err := http.NewRequest(http.MethodPut, "http://localhost/"+bucket+"/"+object, bytes.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set(header, value)
				for k, v := range more {
					req.Header.Set(k, v)
				}
				if req, err = s.sign(req); err != nil {
					t.Fatal(err)
				}
				if split {
					req.Header[http.CanonicalHeaderKey(header)] = strings.SplitN(value, ",", 2)
				}
				req.RequestURI = req.URL.RequestURI()
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				return rec
			}
			refused := func(rec *httptest.ResponseRecorder) bool {
				return rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), notSigned)
			}

			rec := send(name, nil, xhttp.AmzCopySource, "/"+bucket+"/report,final.txt", nil)
			if got := stored(name); split && (!refused(rec) || got != "") || !split && (rec.Code != http.StatusOK || got != "final") {
				t.Errorf("%s: %s, copy source split %t: HTTP %d %s; the copy holds %q", instance, s.name, split, rec.Code, rec.Body.String(), got)
			}

			prefix := name + "-in"
			rec = send(name+".tar", archive.Bytes(), xhttp.MinIOSnowballPrefix, prefix+",box", map[string]string{xhttp.AmzSnowballExtract: "true"})
			whole, first := stored(prefix+",box/file"), stored(prefix+"/file")
			if split && (!refused(rec) || whole+first != "") || !split && (rec.Code != http.StatusOK || whole != "x") {
				t.Errorf("%s: %s, snowball prefix split %t: HTTP %d %s; extracted under the whole prefix %q, under its first part %q",
					instance, s.name, split, rec.Code, rec.Body.String(), whole, first)
			}
		}
	}
}

// A presigned DELETE of one object must not become the removal of everything
// under its name by an added x-minio-force-delete header.
func TestUnsignedForceDelete(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testUnsignedForceDelete})
}

func testUnsignedForceDelete(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name      string
		sign      func(req *http.Request) error
		force     string // "signed", "added" after signing, or "" for none
		wantCode  int
		wantChild bool
	}{
		{"v4", func(r *http.Request) error { return preSignV4(r, cred.AccessKey, cred.SecretKey, 300) }, "", http.StatusNoContent, true},
		{"v4-added", func(r *http.Request) error { return preSignV4(r, cred.AccessKey, cred.SecretKey, 300) }, "added", http.StatusBadRequest, true},
		{"v4-header", func(r *http.Request) error {
			r.Header.Set(xhttp.AmzContentSha256, emptySHA256)
			return signRequestV4(r, cred.AccessKey, cred.SecretKey)
		}, "signed", http.StatusNoContent, false},
	} {
		child := tc.name + "/child"
		if _, err := obj.PutObject(ctx, bucket, child, mustGetPutObjReader(t, strings.NewReader("x"), 1, "", ""), ObjectOptions{}); err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodDelete, "http://localhost/"+bucket+"/"+tc.name, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.force == "signed" {
			req.Header.Set(xhttp.MinIOForceDelete, "true")
		}
		if err = tc.sign(req); err != nil {
			t.Fatal(err)
		}
		if tc.force == "added" {
			req.Header.Set(xhttp.MinIOForceDelete, "true")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != tc.wantCode {
			t.Errorf("%s: %s: HTTP %d %s, want %d", instance, tc.name, rec.Code, rec.Body.String(), tc.wantCode)
		}
		_, err = obj.GetObjectInfo(ctx, bucket, child, ObjectOptions{})
		if tc.wantChild && err != nil || !tc.wantChild && !isErrObjectNotFound(err) {
			t.Errorf("%s: %s: %s after the delete: %v, want it there: %t", instance, tc.name, child, err, tc.wantChild)
		}
	}
}

// The payload hash header needs no entry in the signed headers: its value is
// part of the canonical request, so another value breaks the signature.
// Handlers verify a request more than once, and each check must agree.
func TestPresignedUnsignedSha256Header(t *testing.T) {
	obj, fsDir, err := prepareFS(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer removeRoots([]string{fsDir})
	if err = newTestConfig(globalMinioDefaultRegion, obj); err != nil {
		t.Fatal(err)
	}

	// Signed as a client does that leaves the hash out of the URL.
	req, err := http.NewRequest(http.MethodGet, "http://localhost/bucket/object", nil)
	if err != nil {
		t.Fatal(err)
	}
	req = signer.PreSignV4(*req, globalActiveCred.AccessKey, globalActiveCred.SecretKey, "", globalSite.Region(), 300)
	for _, tc := range []struct {
		sha256 string
		want   APIErrorCode
	}{
		{"", ErrNone},
		{unsignedPayload, ErrNone},
		{emptySHA256, ErrSignatureDoesNotMatch},
	} {
		r := req.Clone(t.Context())
		if tc.sha256 != "" {
			r.Header.Set(xhttp.AmzContentSha256, tc.sha256)
		}
		if err = r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		for i := range 2 {
			if got := reqSignatureV4Verify(r, globalSite.Region(), serviceS3); got != tc.want {
				t.Errorf("sha256 %q, check %d: got %s, want %s", tc.sha256, i+1, niceError(got), niceError(tc.want))
			}
		}
	}
}

// The same rule on the admin and STS APIs of a full server, and the identity
// of a request: it is the key that signed it, never one that another
// credential in the query or the body names.
func TestSignedRequestIdentityAndHeaders(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	const bucket, user, userSecret = "signedidentity", "nopolicy", "nopolicy-secret-key"
	if err := suite.client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := suite.adm.SetUser(ctx, user, userSecret, madmin.AccountEnabled); err != nil {
		t.Fatal(err)
	}

	// send signs the request, then adds the headers in unsigned.
	send := func(method, target, accessKey, secretKey, form string, unsigned map[string]string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, suite.endPoint+target, strings.NewReader(form))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(form))
		req.Header.Set(xhttp.AmzContentSha256, hex.EncodeToString(sum[:]))
		if form != "" {
			req.Header.Set(xhttp.ContentType, "application/x-www-form-urlencoded")
			req = signer.SignV4STS(*req, accessKey, secretKey, globalMinioDefaultRegion)
		} else {
			req = signer.SignV4(*req, accessKey, secretKey, "", globalMinioDefaultRegion)
		}
		for k, v := range unsigned {
			req.Header.Set(k, v)
		}
		resp, err := suite.TestSuiteCommon.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body)
	}

	const adminInfo = "/minio/admin/v3/info"
	assumeRole := url.Values{"Action": {"AssumeRole"}, "Version": {stsAPIVersion}}
	added := map[string]string{xhttp.AmzObjectTagging: "a=b"}
	notSigned := errorCodes.ToAPIErr(ErrUnsignedHeaders).Description
	rootIn := func(service serviceType) string {
		scope := strings.Join([]string{UTCNow().Format(yyyymmdd), globalMinioDefaultRegion, string(service), "aws4_request"}, SlashSeparator)
		return url.Values{xhttp.AmzCredential: {suite.accessKey + SlashSeparator + scope}}.Encode()
	}

	for _, tc := range []struct {
		name                 string
		method, target, form string
		accessKey, secretKey string
		unsigned             map[string]string
		wantCode             int
		wantBody             string
	}{
		{"admin", http.MethodGet, adminInfo, "", suite.accessKey, suite.secretKey, nil, http.StatusOK, ""},
		{"admin, header added", http.MethodGet, adminInfo, "", suite.accessKey, suite.secretKey, added, http.StatusBadRequest, notSigned},
		{"sts", http.MethodPost, "/", assumeRole.Encode(), user, userSecret, nil, http.StatusOK, ""},
		{"sts, header added", http.MethodPost, "/", assumeRole.Encode(), user, userSecret, added, http.StatusForbidden, notSigned},
		{"s3 without a policy", http.MethodGet, "/" + bucket + "/", "", user, userSecret, nil, http.StatusForbidden, "AccessDenied"},
		{"s3, root named in the query", http.MethodGet, "/" + bucket + "/?" + rootIn(serviceS3), "", user, userSecret, nil, http.StatusBadRequest, "multiple authentication types"},
		{"admin, root named in the query", http.MethodGet, adminInfo + "?" + rootIn(serviceS3), "", user, userSecret, nil, http.StatusBadRequest, "multiple authentication types"},
	} {
		code, body := send(tc.method, tc.target, tc.accessKey, tc.secretKey, tc.form, tc.unsigned)
		if code != tc.wantCode || !strings.Contains(body, tc.wantBody) {
			t.Errorf("%s: HTTP %d %s, want %d %q", tc.name, code, body, tc.wantCode, tc.wantBody)
		}
	}

	// Root named in the signed body of an STS call: the credentials are the
	// signer's.
	code, body := send(http.MethodPost, "/", user, userSecret, assumeRole.Encode()+"&"+rootIn(serviceSTS), nil)
	var response AssumeRoleResponse
	if err := xml.Unmarshal([]byte(body), &response); code != http.StatusOK || err != nil {
		t.Fatalf("sts, root named in the body: HTTP %d %s (%v)", code, body, err)
	}
	cred, ok := globalIAMSys.GetUser(ctx, response.Result.Credentials.AccessKey)
	if !ok || cred.Credentials.ParentUser != user {
		t.Errorf("sts, root named in the body: credentials of %q, want %q", cred.Credentials.ParentUser, user)
	}
}

// The X-Minio-Internal-* names of validSSEReplicationHeaders pass
// containsReservedMetadata and checkUnsignedHeaders, so anyone can add them to a
// signed request. No handler reads them from the request: nothing is stored.
func TestInternalSSEHeadersIgnored(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	const bucket = "internalsse"
	body := []byte("uploaded")
	if err := suite.client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := suite.client.PutObject(ctx, bucket, "source", bytes.NewReader(body), int64(len(body)), minio.PutObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	signHeader := func(r *http.Request) error {
		r.Header.Set(xhttp.AmzContentSha256, emptySHA256)
		return signRequestV4(r, suite.accessKey, suite.secretKey)
	}

	for _, tc := range []struct {
		name, method, query string
		body                []byte
		copySource          bool
		sign                func(r *http.Request) error
	}{
		{"presigned-v4", http.MethodPut, "", body, false, func(r *http.Request) error { return preSignV4(r, suite.accessKey, suite.secretKey, 300) }},
		{"presigned-v2", http.MethodPut, "", body, false, func(r *http.Request) error { return preSignV2(r, suite.accessKey, suite.secretKey, 300) }},
		{"copy", http.MethodPut, "", nil, true, signHeader},
		{"multipart", http.MethodPost, "?uploads=", nil, false, signHeader},
	} {
		req, err := http.NewRequest(tc.method, suite.endPoint+"/"+bucket+"/"+tc.name+tc.query, bytes.NewReader(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		if tc.copySource {
			req.Header.Set(xhttp.AmzCopySource, "/"+bucket+"/source")
		}
		if err = tc.sign(req); err != nil {
			t.Fatal(err)
		}
		for name := range validSSEReplicationHeaders {
			req.Header.Set(name, "1")
		}
		resp, err := suite.TestSuiteCommon.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		answer, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Errorf("%s: HTTP %d %s (%v), want 200", tc.name, resp.StatusCode, answer, err)
			continue
		}

		var stored map[string]string
		if tc.query != "" {
			var initiated InitiateMultipartUploadResponse
			if err = xml.Unmarshal(answer, &initiated); err != nil {
				t.Fatal(err)
			}
			mi, err := newObjectLayerFn().GetMultipartInfo(ctx, bucket, tc.name, initiated.UploadID, ObjectOptions{})
			if err != nil {
				t.Fatal(err)
			}
			stored = mi.UserDefined
		} else {
			oi, err := newObjectLayerFn().GetObjectInfo(ctx, bucket, tc.name, ObjectOptions{})
			if err != nil {
				t.Fatal(err)
			}
			stored = oi.UserDefined
			object, err := suite.client.GetObject(ctx, bucket, tc.name, minio.GetObjectOptions{})
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(object)
			object.Close()
			if err != nil || !bytes.Equal(got, body) {
				t.Errorf("%s: the object reads back as %q (%v), want %q", tc.name, got, err, body)
			}
		}
		for k, v := range stored {
			for name := range validSSEReplicationHeaders {
				if strings.EqualFold(k, name) {
					t.Errorf("%s: the request stored %s: %q", tc.name, k, v)
				}
			}
		}
	}
}

// recordPayloadType notes the payload type of the last object PUT it carries.
type recordPayloadType struct {
	http.RoundTripper
	payload string
}

func (r *recordPayloadType) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodPut && strings.HasSuffix(req.URL.Path, "/trailer") {
		r.payload = req.Header.Get(xhttp.AmzContentSha256)
	}
	return r.RoundTripper.RoundTrip(req)
}

// An upload with signed chunks and a signed trailer, as minio-go sends it over
// plain HTTP, has all its x-amz-* headers signed and is accepted.
func TestStreamingSignedTrailerUpload(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	const bucket = "signedtrailer"
	if err := suite.client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	transport := &recordPayloadType{RoundTripper: suite.TestSuiteCommon.client.Transport}
	client, err := minio.New(suite.endpoint, &minio.Options{
		Creds:           credentials.NewStaticV4(suite.accessKey, suite.secretKey, ""),
		Secure:          suite.secure,
		Transport:       transport,
		TrailingHeaders: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	body := bytes.Repeat([]byte("signed trailer "), 10000)
	info, err := client.PutObject(ctx, bucket, "trailer", bytes.NewReader(body), int64(len(body)), minio.PutObjectOptions{Checksum: minio.ChecksumCRC32C})
	if err != nil {
		t.Fatalf("payload type %q: %v", transport.payload, err)
	}
	// Any other payload type would not go through calculateSeedSignature
	// with a signed trailer.
	if transport.payload != streamingContentSHA256Trailer {
		t.Fatalf("minio-go sent payload type %q, want %s", transport.payload, streamingContentSHA256Trailer)
	}
	oi, err := newObjectLayerFn().GetObjectInfo(ctx, bucket, "trailer", ObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if oi.Size != int64(len(body)) || info.ChecksumCRC32C == "" || len(oi.Checksum) == 0 {
		t.Errorf("stored %d bytes, checksum in the answer %q, stored checksum of %d bytes", oi.Size, info.ChecksumCRC32C, len(oi.Checksum))
	}
}

// GET and HEAD authorize again after the handler changed the request
// (setStoredObjectTags). That check must still pass, or the Object Lock
// headers are missing from a 200 answer. A caller without the two lock
// permissions must not get them.
func TestObjectLockHeadersOnTaggedObjects(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testObjectLockHeadersOnTaggedObjects,
		makeBucketOptions: MakeBucketOptions{LockEnabled: true, VersioningEnabled: true},
	})
}

func testObjectLockHeadersOnTaggedObjects(obj ObjectLayer, instance, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	ctx := t.Context()
	lockHeaders := []string{xhttp.AmzObjectLockMode, xhttp.AmzObjectLockRetainUntilDate, xhttp.AmzObjectLockLegalHold}
	objects := []string{"untagged", "tagged"}
	for _, object := range objects {
		// Lower case keys: FilterObjectLockMetadata deletes no others.
		meta := map[string]string{
			strings.ToLower(xhttp.AmzObjectLockMode):            "GOVERNANCE",
			strings.ToLower(xhttp.AmzObjectLockRetainUntilDate): UTCNow().Add(24 * time.Hour).Format(time.RFC3339),
			strings.ToLower(xhttp.AmzObjectLockLegalHold):       "ON",
		}
		if object == "tagged" {
			meta[xhttp.AmzObjectTagging] = "a=b"
		}
		oi, err := obj.PutObject(ctx, bucket, object, mustGetPutObjReader(t, strings.NewReader("x"), 1, "", ""), ObjectOptions{Versioned: true, UserDefined: meta})
		if err != nil {
			t.Fatal(err)
		}
		if (oi.UserTags != "") != (object == "tagged") {
			t.Fatalf("%s: %s is stored with tags %q", instance, object, oi.UserTags)
		}
	}
	reader := fanOutTestUser(t, bucket, "", `"s3:GetObject"`)

	signers := []struct {
		name string
		sign func(r *http.Request, c auth.Credentials) error
	}{
		{"signed V4", func(r *http.Request, c auth.Credentials) error {
			r.Header.Set(xhttp.AmzContentSha256, emptySHA256)
			return signRequestV4(r, c.AccessKey, c.SecretKey)
		}},
		{"presigned V4", func(r *http.Request, c auth.Credentials) error { return preSignV4(r, c.AccessKey, c.SecretKey, 300) }},
		{"signed V2", func(r *http.Request, c auth.Credentials) error { return signRequestV2(r, c.AccessKey, c.SecretKey) }},
		{"presigned V2", func(r *http.Request, c auth.Credentials) error { return preSignV2(r, c.AccessKey, c.SecretKey, 300) }},
	}
	for _, caller := range []struct {
		name string
		cred auth.Credentials
		want int // lock headers in the answer
	}{{"root", root, len(lockHeaders)}, {"s3:GetObject only", reader, 0}} {
		for _, object := range objects {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				for _, s := range signers {
					req, err := http.NewRequest(method, "http://localhost/"+bucket+"/"+object, nil)
					if err != nil {
						t.Fatal(err)
					}
					if err = s.sign(req, caller.cred); err != nil {
						t.Fatal(err)
					}
					req.RequestURI = req.URL.RequestURI()
					rec := httptest.NewRecorder()
					router.ServeHTTP(rec, req)
					var got []string
					for _, name := range lockHeaders {
						if rec.Header().Get(name) != "" {
							got = append(got, name)
						}
					}
					if rec.Code != http.StatusOK || len(got) != caller.want {
						t.Errorf("%s: %s, %s %s, %s: HTTP %d with lock headers %v, want 200 with %d of them",
							instance, caller.name, method, object, s.name, rec.Code, got, caller.want)
					}
				}
			}
		}
	}
}

// The tagging calls of an object with both kinds of V4 signature: each works,
// and a header added after signing is refused and changes no tag.
func TestObjectTaggingSignedAndPresigned(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testObjectTaggingSignedAndPresigned})
}

func testObjectTaggingSignedAndPresigned(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	tagging := func(key, value string) string {
		return "<Tagging><TagSet><Tag><Key>" + key + "</Key><Value>" + value + "</Value></Tag></TagSet></Tagging>"
	}
	notSigned := errorCodes.ToAPIErr(ErrUnsignedHeaders).Description
	for _, presigned := range []bool{false, true} {
		object := "tagging-signed"
		if presigned {
			object = "tagging-presigned"
		}
		if _, err := obj.PutObject(ctx, bucket, object, mustGetPutObjReader(t, strings.NewReader("x"), 1, "", ""), ObjectOptions{}); err != nil {
			t.Fatal(err)
		}
		for i, step := range []struct {
			method, body string
			added        bool // an x-amz-* header added after signing
			want         int
			wantBody     string
			wantTags     string
		}{
			{http.MethodPut, tagging("a", "b"), false, http.StatusOK, "", "a=b"},
			{http.MethodGet, "", false, http.StatusOK, "<Key>a</Key><Value>b</Value>", "a=b"},
			{http.MethodPut, tagging("c", "d"), true, http.StatusBadRequest, notSigned, "a=b"},
			{http.MethodDelete, "", true, http.StatusBadRequest, notSigned, "a=b"},
			{http.MethodDelete, "", false, http.StatusNoContent, "", ""},
		} {
			target := "http://localhost/" + bucket + "/" + object + "?tagging="
			var req *http.Request
			var err error
			if presigned {
				if req, err = http.NewRequest(step.method, target, strings.NewReader(step.body)); err == nil {
					err = preSignV4(req, cred.AccessKey, cred.SecretKey, 300)
				}
			} else {
				req, err = newTestSignedRequestV4(step.method, target, int64(len(step.body)), strings.NewReader(step.body), cred.AccessKey, cred.SecretKey, nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			if step.added {
				req.Header.Set(xhttp.AmzACL, "private")
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			stored, err := obj.GetObjectTags(ctx, bucket, object, ObjectOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if rec.Code != step.want || !strings.Contains(rec.Body.String(), step.wantBody) || stored.String() != step.wantTags {
				t.Errorf("%s: presigned %t, step %d, %s tagging, header added %t: HTTP %d %s with stored tags %q, want %d %q and tags %q",
					instance, presigned, i+1, step.method, step.added, rec.Code, rec.Body.String(), stored.String(), step.want, step.wantBody, step.wantTags)
			}
		}
	}
}

// The payload type header is exempt from the header check, so the holder of
// a presigned PUT URL can add it. A streaming marker must not make the upload
// a streaming one, whose chunks and trailers the URL does not cover.
func TestPresignedStreamingMarkerAdded(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testPresignedStreamingMarkerAdded})
}

func testPresignedStreamingMarkerAdded(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	original := []byte("original")
	signature := strings.Repeat("0", 64)
	framed := []byte("8;chunk-signature=" + signature + "\r\nuploaded\r\n0;chunk-signature=" + signature + "\r\n\r\n")

	for _, s := range []struct {
		name string
		sign func(r *http.Request) (*http.Request, error)
	}{
		{"v4", func(r *http.Request) (*http.Request, error) {
			return r, preSignV4(r, cred.AccessKey, cred.SecretKey, 300)
		}},
		// The URL carries no payload hash, so the server takes it from the header.
		{"v4-no-hash", func(r *http.Request) (*http.Request, error) {
			return signer.PreSignV4(*r, cred.AccessKey, cred.SecretKey, "", globalSite.Region(), 300), nil
		}},
		{"v2", func(r *http.Request) (*http.Request, error) {
			return r, preSignV2(r, cred.AccessKey, cred.SecretKey, 300)
		}},
	} {
		for _, marker := range []string{"", streamingContentSHA256, streamingContentSHA256Trailer, unsignedPayloadTrailer} {
			object := s.name + "-" + strings.ToLower(marker)
			if _, err := obj.PutObject(ctx, bucket, object, mustGetPutObjReader(t, bytes.NewReader(original), int64(len(original)), "", ""), ObjectOptions{}); err != nil {
				t.Fatal(err)
			}
			req, err := http.NewRequest(http.MethodPut, "http://localhost/"+bucket+"/"+object, bytes.NewReader(framed))
			if err != nil {
				t.Fatal(err)
			}
			if req, err = s.sign(req); err != nil {
				t.Fatal(err)
			}
			// The URL alone uploads the body as it is. A marker of signed
			// chunks, added unsigned, makes a streaming request without an
			// Authorization header; V2 signs every x-amz-* header.
			want, wantCode := framed, ""
			switch {
			case marker == unsignedPayloadTrailer:
				want, wantCode = original, "InvalidRequest"
			case marker != "" && s.name == "v2":
				want, wantCode = original, "SignatureDoesNotMatch"
			case marker != "":
				want, wantCode = original, "InvalidArgument"
			}
			if marker != "" {
				req.Header.Set(xhttp.AmzContentSha256, marker)
				// Without a date the request does not get past the date check.
				req.Header.Set(xhttp.Date, UTCNow().Format(http.TimeFormat))
			}
			req.RequestURI = req.URL.RequestURI()
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			var response APIErrorResponse
			_ = xml.Unmarshal(rec.Body.Bytes(), &response)

			var got bytes.Buffer
			if err = GetObject(ctx, obj, bucket, object, 0, int64(len(want)), &got, "", ObjectOptions{}); err != nil {
				t.Fatal(err)
			}
			if (rec.Code == http.StatusOK) != (marker == "") || response.Code != wantCode || !bytes.Equal(got.Bytes(), want) {
				t.Errorf("%s: presigned %s, marker %q: HTTP %d %s, want %q; object holds %q, want %q", instance, s.name, marker, rec.Code, rec.Body.String(), wantCode, got.Bytes(), want)
			}
		}
	}
}
