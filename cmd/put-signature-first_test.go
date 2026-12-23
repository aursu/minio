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
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/minio/minio/internal/auth"
	xhttp "github.com/minio/minio/internal/http"
)

// TestPutSignatureBeforePermission: PutObject, PutObjectPart and
// PutObjectExtract verify the signature before the permission, so a wrong
// secret answers SignatureDoesNotMatch whether the key may write there or
// not (fork note 212).
func TestPutSignatureBeforePermission(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testPutSignatureBeforePermission})
}

func testPutSignatureBeforePermission(obj ObjectLayer, instanceType, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	writer := fanOutTestUserPolicy(t, fmt.Sprintf(`{"Version":"2012-10-17","Statement":[
		{"Effect":"Allow","Action":["s3:PutObject"],"Resource":["arn:aws:s3:::%s/*"]}]}`, bucket))
	reader := fanOutTestUserPolicy(t, fmt.Sprintf(`{"Version":"2012-10-17","Statement":[
		{"Effect":"Allow","Action":["s3:GetObject"],"Resource":["arn:aws:s3:::%s/*"]}]}`, bucket))

	upload, err := obj.NewMultipartUpload(t.Context(), bucket, "part-object", ObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	if err = tw.WriteHeader(&tar.Header{Name: "entry.txt", Mode: 0o600, Size: 5}); err != nil {
		t.Fatal(err)
	}
	if _, err = tw.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err = tw.Close(); err != nil {
		t.Fatal(err)
	}

	type target struct {
		name    string
		url     string
		body    []byte
		headers map[string]string
	}
	targets := []target{
		{"PutObject", getPutObjectURL("", bucket, "object"), []byte("hello"), nil},
		{"PutObjectPart", getPutObjectPartURL("", bucket, "part-object", upload.UploadID, "1"), []byte("hello"), nil},
		{"PutObjectExtract", getPutObjectURL("", bucket, "archive.tar"), archive.Bytes(), map[string]string{xhttp.AmzSnowballExtract: "true"}},
	}
	signers := map[string]func(tg target, accessKey, secretKey string) (*http.Request, error){
		"v4": func(tg target, accessKey, secretKey string) (*http.Request, error) {
			return newTestSignedRequestV4(http.MethodPut, tg.url, int64(len(tg.body)), bytes.NewReader(tg.body), accessKey, secretKey, tg.headers)
		},
		"v4-streaming": func(tg target, accessKey, secretKey string) (*http.Request, error) {
			return newTestStreamingSignedRequest(http.MethodPut, tg.url, int64(len(tg.body)), 64*1024, bytes.NewReader(tg.body), accessKey, secretKey)
		},
		"v2": func(tg target, accessKey, secretKey string) (*http.Request, error) {
			return newTestSignedRequestV2(http.MethodPut, tg.url, int64(len(tg.body)), bytes.NewReader(tg.body), accessKey, secretKey, tg.headers)
		},
	}
	code := func(rec *httptest.ResponseRecorder) string {
		if rec.Code == http.StatusOK {
			return "OK"
		}
		var resp APIErrorResponse
		if err := xml.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			return fmt.Sprintf("HTTP %d %q", rec.Code, rec.Body.String())
		}
		return resp.Code
	}

	for _, tg := range targets {
		for signerName, sign := range signers {
			if signerName == "v4-streaming" && tg.headers != nil {
				// The streaming test signer takes no extra header.
				continue
			}
			for _, c := range []struct {
				user   string
				cred   auth.Credentials
				secret string
				want   string
			}{
				{"writer, wrong secret", writer, "wrong" + writer.SecretKey, "SignatureDoesNotMatch"},
				{"reader, wrong secret", reader, "wrong" + reader.SecretKey, "SignatureDoesNotMatch"},
				{"reader", reader, reader.SecretKey, "AccessDenied"},
				{"writer", writer, writer.SecretKey, "OK"},
			} {
				req, err := sign(tg, c.cred.AccessKey, c.secret)
				if err != nil {
					t.Fatal(err)
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if got := code(rec); got != c.want {
					t.Errorf("%s: %s %s, %s: got %s, want %s", instanceType, tg.name, signerName, c.user, got, c.want)
				}
			}
		}
	}
}
