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
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio/internal/auth"
	sse "github.com/minio/minio/internal/bucket/encryption"
	xhttp "github.com/minio/minio/internal/http"
)

// "p__XLDIR__" is the stored name of the directory object "p/". A request
// naming it acted on "p/" while the policy was matched against the name as
// sent, so a Deny on "p/*" did not apply. A key holding the suffix is refused
// at the S3 API, wherever the key comes from (fork note 215).
func TestDirSuffixKeyRefused(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testDirSuffixKeyRefused})
}

func testDirSuffixKeyRefused(obj ObjectLayer, instance, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	ctx := t.Context()
	user := fanOutTestUserPolicy(t, fmt.Sprintf(`{"Version":"2012-10-17","Statement":[
		{"Effect":"Allow","Action":["s3:*"],"Resource":["arn:aws:s3:::%[1]s","arn:aws:s3:::%[1]s/*"]},
		{"Effect":"Deny","Action":["s3:PutObject","s3:GetObject","s3:DeleteObject","s3:GetObjectTagging"],"Resource":["arn:aws:s3:::%[1]s/p/*"]}]}`, bucket))

	// The directory object the Deny protects, with metadata and a tag.
	// Each case below starts from it, so that each shows its own effect.
	seedMarker := func() {
		t.Helper()
		marker := map[string]string{"x-amz-meta-secret": "yes", xhttp.AmzObjectTagging: "class=secret"}
		if _, err := obj.PutObject(ctx, bucket, "p/", mustGetPutObjReader(t, bytes.NewReader(nil), 0, "", ""), ObjectOptions{UserDefined: marker}); err != nil {
			t.Fatal(err)
		}
	}
	seedMarker()
	markerKept := func() bool {
		t.Helper()
		oi, err := obj.GetObjectInfo(ctx, bucket, "p/", ObjectOptions{})
		return err == nil && oi.UserDefined["x-amz-meta-secret"] == "yes"
	}
	written := func(key string) bool {
		t.Helper()
		_, err := obj.GetObjectInfo(ctx, bucket, key, ObjectOptions{})
		return err == nil
	}
	serve := func(req *http.Request, err error) *httptest.ResponseRecorder {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	signed := func(method, target string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		return serve(newTestSignedRequestV4(method, target, int64(len(body)), bytes.NewReader(body), user.AccessKey, user.SecretKey, headers))
	}
	invalidName := errorCodes.ToAPIErr(ErrInvalidObjectName)
	refused := func(rec *httptest.ResponseRecorder) bool {
		// HEAD answers without a body.
		return rec.Code == invalidName.HTTPStatusCode &&
			(rec.Body.Len() == 0 || strings.Contains(rec.Body.String(), "<Code>"+invalidName.Code+"</Code>"))
	}
	alias := "p" + globalDirSuffix

	// The Deny holds for the name it is written for.
	for _, c := range []struct {
		name   string
		method string
		target string
		want   int
	}{
		{"PUT p/ (control)", http.MethodPut, getPutObjectURL("", bucket, "p/"), http.StatusForbidden},
		{"HEAD p/ (control)", http.MethodHead, getHeadObjectURL("", bucket, "p/"), http.StatusForbidden},
		{"PUT ok/x (control)", http.MethodPut, getPutObjectURL("", bucket, "ok/x"), http.StatusOK},
	} {
		if rec := signed(c.method, c.target, nil, nil); rec.Code != c.want {
			t.Errorf("%s: %s: got %d %s, want %d", instance, c.name, rec.Code, rec.Body.String(), c.want)
		}
	}

	// The key in the path.
	for _, c := range []struct {
		name   string
		method string
		target string
		body   []byte
		key    string // must not be written
	}{
		{name: "PUT the alias", method: http.MethodPut, target: getPutObjectURL("", bucket, alias), body: []byte("data")},
		{name: "HEAD the alias", method: http.MethodHead, target: getHeadObjectURL("", bucket, alias)},
		{name: "GET the alias's tags", method: http.MethodGet, target: getGetObjectURL("", bucket, alias) + "?tagging="},
		{name: "DELETE the alias", method: http.MethodDelete, target: getDeleteObjectURL("", bucket, alias)},
		{name: "PUT a key with the suffix inside", method: http.MethodPut, target: getPutObjectURL("", bucket, "a"+globalDirSuffix+"b"), body: []byte("data"), key: "a" + globalDirSuffix + "b"},
	} {
		seedMarker()
		rec := signed(c.method, c.target, c.body, nil)
		if !refused(rec) {
			t.Errorf("%s: %s: got %d %s, want %d %s", instance, c.name, rec.Code, rec.Body.String(), invalidName.HTTPStatusCode, invalidName.Code)
		}
		if !markerKept() {
			t.Errorf("%s: %s: p/ changed or deleted", instance, c.name)
		}
		if c.key != "" && written(c.key) {
			t.Errorf("%s: %s: %q written", instance, c.name, c.key)
		}
	}

	// The key in a DeleteObjects entry.
	seedMarker()
	body := encodeResponse(DeleteObjectsRequest{Objects: []ObjectToDelete{{ObjectV: ObjectV{ObjectName: alias}}}})
	rec := signed(http.MethodPost, getDeleteMultipleObjectsURL("", bucket), body, nil)
	var res DeleteObjectsResponse
	if err := xml.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != http.StatusOK ||
		len(res.Errors) != 1 || res.Errors[0].Code != invalidName.Code || len(res.DeletedObjects) != 0 {
		t.Errorf("%s: DeleteObjects entry: HTTP %d %s, want the entry refused with %s", instance, rec.Code, rec.Body.String(), invalidName.Code)
	}
	if !markerKept() {
		t.Errorf("%s: DeleteObjects entry: p/ deleted", instance)
	}

	// The key in a copy source.
	seedMarker()
	rec = signed(http.MethodPut, getCopyObjectURL("", bucket, "ok/copy"), nil, map[string]string{xhttp.AmzCopySource: "/" + bucket + "/" + alias})
	if !refused(rec) || written("ok/copy") {
		t.Errorf("%s: copy source: got %d %s, written %t, want %s and nothing written", instance, rec.Code, rec.Body.String(), written("ok/copy"), invalidName.Code)
	}

	// A part copy from the alias was refused only by the object layer's
	// check of the stored name of "x/", which reads the suffix alone: a key
	// holding it inside, stored before, was copied.
	inside := "c" + globalDirSuffix + "d"
	if _, err := obj.PutObject(ctx, bucket, inside, mustGetPutObjReader(t, bytes.NewReader([]byte("data")), 4, "", ""), ObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	upload, err := obj.NewMultipartUpload(ctx, bucket, "ok/part", ObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for i, source := range []string{alias, inside} {
		seedMarker()
		rec = signed(http.MethodPut, getCopyObjectPartURL("", bucket, "ok/part", upload.UploadID, fmt.Sprint(i+1)), nil, map[string]string{xhttp.AmzCopySource: "/" + bucket + "/" + source})
		if !refused(rec) {
			t.Errorf("%s: part copy source %q: got %d %s, want %s", instance, source, rec.Code, rec.Body.String(), invalidName.Code)
		}
	}

	// The key in a POST form and in a fan-out entry.
	seedMarker()
	rec = fanOutTestPostForm(t, router, bucket, "form", user, map[string]string{"key": alias})
	if !refused(rec) || !markerKept() {
		t.Errorf("%s: POST form key: got %d %s, want %s and p/ unchanged", instance, rec.Code, rec.Body.String(), invalidName.Code)
	}
	seedMarker()
	rec = fanOutTestPostForm(t, router, bucket, "form", user, map[string]string{"x-minio-fanout-list": fanOutTestList(t, minio.PutObjectFanOutEntry{Key: alias})})
	if !refused(rec) || !markerKept() {
		t.Errorf("%s: fan-out entry key: got %d %s, want %s and p/ unchanged", instance, rec.Code, rec.Body.String(), invalidName.Code)
	}

	// The key in an archive entry.
	seedMarker()
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	if err := tw.WriteHeader(&tar.Header{Name: alias, Mode: 0o600, Size: 4, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("data")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	rec = signed(http.MethodPut, getPutObjectURL("", bucket, "archive.tar"), archive.Bytes(), map[string]string{xhttp.AmzSnowballExtract: "true"})
	if !refused(rec) || !markerKept() {
		t.Errorf("%s: archive entry: got %d %s, want %s and p/ unchanged", instance, rec.Code, rec.Body.String(), invalidName.Code)
	}

	// The prefix of a SELECT restore's output keys.
	for _, c := range []struct {
		prefix  string
		refused bool
	}{{"out/", false}, {"out" + globalDirSuffix, true}} {
		rreq := RestoreObjectRequest{
			Type:             SelectRestoreRequest,
			SelectParameters: &SelectParameters{},
			OutputLocation: OutputLocation{S3: S3Location{
				BucketName: bucket, Prefix: c.prefix,
				Encryption: Encryption{EncryptionType: sse.Algorithm(xhttp.AmzEncryptionAES)},
			}},
		}
		if err := rreq.validate(ctx, obj); (err != nil) != c.refused {
			t.Errorf("%s: restore output prefix %q: %v, want refused %t", instance, c.prefix, err, c.refused)
		}
	}
}
