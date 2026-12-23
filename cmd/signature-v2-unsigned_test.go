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
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/signer"
	"github.com/minio/minio/internal/auth"
	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/mux"
)

// The holder of a presigned Signature V2 URL must not change what it allows
// with a header or a query parameter that the signature does not cover.
func TestPresignedV2UnsignedParts(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{
		t: t, objAPITest: testPresignedV2UnsignedParts,
		makeBucketOptions: MakeBucketOptions{VersioningEnabled: true},
	})
}

func testPresignedV2UnsignedParts(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	ctx := t.Context()
	put := func(object, data string) string {
		oi, err := obj.PutObject(ctx, bucket, object, mustGetPutObjReader(t, strings.NewReader(data), int64(len(data)), "", ""), ObjectOptions{Versioned: true})
		if err != nil {
			t.Fatal(err)
		}
		return oi.VersionID
	}
	type signFunc func(r *http.Request) error
	presign := func(r *http.Request) error { return preSignV2(r, cred.AccessKey, cred.SecretKey, 300) }
	// The Authorization header, signed as minio-go does.
	signHeader := func(r *http.Request) error { return signRequestV2(r, cred.AccessKey, cred.SecretKey) }
	// send signs the request, then lets change alter it.
	send := func(sign signFunc, method, target string, header http.Header, change func(r *http.Request)) *httptest.ResponseRecorder {
		req, err := http.NewRequest(method, "http://localhost/"+bucket+"/"+target, bytes.NewReader([]byte("body")))
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range header {
			req.Header[k] = v
		}
		if err = sign(req); err != nil {
			t.Fatal(err)
		}
		if change != nil {
			change(req)
		}
		req.RequestURI = req.URL.RequestURI()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	do := func(method, target string, header http.Header, change func(r *http.Request)) *httptest.ResponseRecorder {
		return send(presign, method, target, header, change)
	}
	query := func(from, to string) func(r *http.Request) {
		return func(r *http.Request) {
			if !strings.Contains(r.URL.RawQuery, from) {
				t.Fatalf("no %q in %q", from, r.URL.RawQuery)
			}
			r.URL.RawQuery = strings.Replace(r.URL.RawQuery, from, to, 1)
		}
	}

	// The URL names the version "allowed"; "other" and the latest are not for
	// its holder.
	other, allowed := put("doc", "other"), put("doc", "allowed")
	put("doc", "latest")
	signed := "versionId=" + allowed
	signers := []struct {
		name string
		sign signFunc
	}{{"presigned", presign}, {"header", signHeader}}
	for _, tc := range []struct {
		name, to string
		want     int
	}{
		{"unchanged", signed, http.StatusOK},
		{"unrelated parameter", signed + "&x=a%26b", http.StatusOK},
		{"repeated", "versionId=" + other + "&" + signed, http.StatusBadRequest},
		{"hidden in a value", "versionId=" + other + "&x=1%26versionId%3D" + allowed, http.StatusBadRequest},
		{"hidden in a value, none named", "x=1%26versionId%3D" + allowed, http.StatusBadRequest},
		// 403: the added "=" is signed, so the signature refuses these two.
		{"hidden in a name", "versionId%3D" + allowed + "=", http.StatusForbidden},
		{"another value", "versionId=" + other, http.StatusForbidden},
	} {
		for _, s := range signers {
			rec := send(s.sign, http.MethodGet, "doc?"+signed, nil, query(signed, tc.to))
			if rec.Code != tc.want || tc.want == http.StatusOK && rec.Body.String() != "allowed" {
				t.Errorf("%s: %s GET, %s: HTTP %d %s, want %d", instance, s.name, tc.name, rec.Code, rec.Body.String(), tc.want)
			}
		}
	}
	// A name with the value inside it signs the same string when nothing
	// follows the added "=".
	rec := do(http.MethodGet, "doc?versionId="+allowed, nil, query(signed, "versionId%3D"+allowed))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("%s: GET, version in the name: HTTP %d %s, want 400", instance, rec.Code, rec.Body.String())
	}

	for _, tc := range []struct{ name, add string }{
		{"metadata", "&X-Amz-Meta-Owner=mallory"},
		{"lower case", "&x-amz-meta-owner=mallory"},
		{"tags", "&X-Amz-Tagging=a%3Db"},
		{"storage class", "&X-Amz-Storage-Class=REDUCED_REDUNDANCY"},
		{"MinIO metadata", "&X-Minio-Meta-Owner=mallory"},
		{"content type", "&Content-Type=text%2Fhtml"},
	} {
		// A presigned URL gets the parameter from its holder; a request
		// signed in its Authorization header from whoever captured it.
		for _, s := range signers {
			object := "put-" + s.name + "-" + strings.ReplaceAll(tc.name, " ", "-")
			change := query("Expires=", tc.add[1:]+"&Expires=")
			if s.name == "header" {
				change = func(r *http.Request) { r.URL.RawQuery += tc.add[1:] }
			}
			rec := send(s.sign, http.MethodPut, object, nil, change)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: %s PUT, %s in the query: HTTP %d %s, want 400", instance, s.name, tc.name, rec.Code, rec.Body.String())
			}
			if _, err := obj.GetObjectInfo(ctx, bucket, object, ObjectOptions{}); !isErrObjectNotFound(err) {
				t.Errorf("%s: %s PUT, %s in the query: the refused request wrote the object: %v", instance, s.name, tc.name, err)
			}
		}
	}

	// botocore repeats the signed headers in the query of a V2 URL. The
	// header is signed, and its value is the one stored.
	signedHeader := http.Header{"X-Amz-Meta-Owner": {"alice"}, xhttp.ContentType: {"text/plain"}}
	rec = do(http.MethodPut, "repeated", signedHeader, query("Expires=", "x-amz-meta-owner=alice&content-type=text%2Fplain&Expires="))
	if rec.Code != http.StatusOK {
		t.Errorf("%s: PUT with signed headers repeated in the query: HTTP %d %s, want 200", instance, rec.Code, rec.Body.String())
	}
	if oi, err := obj.GetObjectInfo(ctx, bucket, "repeated", ObjectOptions{}); err != nil || oi.UserDefined["X-Amz-Meta-Owner"] != "alice" || oi.ContentType != "text/plain" {
		t.Errorf("%s: PUT with signed headers repeated in the query stored %v, type %q (%v), want owner alice and text/plain", instance, oi.UserDefined, oi.ContentType, err)
	}

	// Another value than the header's is refused in any spelling: metadata
	// names that differ in case are stored side by side.
	for _, name := range []string{"x-amz-meta-owner", "X-Amz-Meta-Owner"} {
		rec = do(http.MethodPut, "repeated-other", signedHeader, query("Expires=", name+"=mallory&Expires="))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: PUT, %s with another value than the header: HTTP %d %s, want 400", instance, name, rec.Code, rec.Body.String())
		}
		if _, err := obj.GetObjectInfo(ctx, bucket, "repeated-other", ObjectOptions{}); !isErrObjectNotFound(err) {
			t.Errorf("%s: PUT, %s with another value than the header: the refused request wrote the object: %v", instance, name, err)
		}
	}

	// V2 signs the first Content-Type value only, and the server stores all
	// of them joined: a second value changed the stored type.
	notSigned := errorCodes.ToAPIErr(ErrUnsignedHeaders).Description
	for _, tc := range []struct {
		name         string
		signed, sent []string
		want         int
	}{
		{"one value", []string{"text/plain"}, nil, http.StatusOK},
		{"second value added", []string{"text/plain"}, []string{"text/plain", "text/html"}, http.StatusBadRequest},
		{"none signed and empty first value", nil, []string{"", "text/html"}, http.StatusBadRequest},
	} {
		for _, s := range signers {
			object := "type-" + s.name + "-" + strings.ReplaceAll(tc.name, " ", "-")
			header := http.Header{}
			if tc.signed != nil {
				header[xhttp.ContentType] = tc.signed
			}
			rec := send(s.sign, http.MethodPut, object, header, func(r *http.Request) {
				if tc.sent != nil {
					r.Header[xhttp.ContentType] = tc.sent
				}
			})
			oi, err := obj.GetObjectInfo(ctx, bucket, object, ObjectOptions{})
			ok := rec.Code == http.StatusOK && err == nil && oi.ContentType == "text/plain"
			if tc.want != http.StatusOK {
				ok = rec.Code == tc.want && strings.Contains(rec.Body.String(), notSigned) && isErrObjectNotFound(err)
			}
			if !ok {
				t.Errorf("%s: %s PUT, Content-Type %s: HTTP %d %s, want %d; stored Content-Type %q (%v)",
					instance, s.name, tc.name, rec.Code, rec.Body.String(), tc.want, oi.ContentType, err)
			}
		}
	}

	// A DELETE of one object must not remove everything under its name.
	for _, s := range signers {
		for _, added := range []bool{false, true} {
			put("dir/child", "x")
			want, change := http.StatusNoContent, func(*http.Request) {}
			if added {
				want, change = http.StatusBadRequest, func(r *http.Request) { r.Header.Set(xhttp.MinIOForceDelete, "true") }
			}
			if rec := send(s.sign, http.MethodDelete, "dir", nil, change); rec.Code != want {
				t.Errorf("%s: %s DELETE, force header added %t: HTTP %d %s, want %d", instance, s.name, added, rec.Code, rec.Body.String(), want)
			}
			if _, err := obj.GetObjectInfo(ctx, bucket, "dir/child", ObjectOptions{}); err != nil {
				t.Errorf("%s: %s DELETE, force header added %t: dir/child: %v", instance, s.name, added, err)
			}
		}
	}
}

// A query parameter that selects another API is either signed or refused. It
// turned the deletion of a bucket into that of its replication configuration.
func TestV2UnsignedSubresource(t *testing.T) {
	router := mux.NewRouter()
	registerAPIRouter(router)
	names := map[string]bool{}
	err := router.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		templates, err := route.GetQueriesTemplates()
		if err != nil {
			return nil //nolint:nilerr // The route matches no query.
		}
		for _, template := range templates {
			name, _, _ := strings.Cut(template, "=")
			names[name] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !names["replication"] || !names["restore"] {
		t.Fatalf("the walk missed routes: %v", names)
	}

	notImplemented := map[string]bool{}
	for _, api := range slices.Concat(rejectedObjAPIs, rejectedBucketAPIs) {
		if len(api.queries) > 0 {
			notImplemented[api.queries[0]] = true
		}
	}

	// A presigned URL is handed out; a request signed in its Authorization
	// header can be captured and replayed (fork note 188).
	cred := globalActiveCred
	for _, presigned := range []bool{true, false} {
		for name := range names {
			req, err := http.NewRequest(http.MethodDelete, "http://localhost/bucket", nil)
			if err != nil {
				t.Fatal(err)
			}
			verify := doesSignV2Match
			if presigned {
				if err = preSignV2(req, cred.AccessKey, cred.SecretKey, 300); err != nil {
					t.Fatal(err)
				}
				req.URL.RawQuery += "&"
				verify = doesPresignV2SignatureMatch
			} else if err = signRequestV2(req, cred.AccessKey, cred.SecretKey); err != nil {
				t.Fatal(err)
			}
			req.URL.RawQuery += name + "="
			req.RequestURI = req.URL.RequestURI()
			req.Form = req.URL.Query()
			want := ErrUnsignedQueryParamsV2
			switch {
			case slices.Contains(resourceList, name):
				want = ErrSignatureDoesNotMatch
			case slices.Contains(unsignedSubresources, name):
			case notImplemented[name]:
				want = ErrNone // The route answers 501 and does nothing.
			case name == "list-type" || name == "metadata":
				want = ErrNone // Other forms of the same listing.
			}
			if got := verify(req); got != want {
				t.Errorf("presigned %t, %s added to the URL: %v, want %v", presigned, name, got, want)
			}
		}
	}
}

// The key whose signature is checked is the identity the request acts as.
// The check read the last AWSAccessKeyId of the URL and the authorization the
// first, so any user could act as root.
func TestPresignedV2RepeatedAccessKey(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	const bucket, user, userSecret = "repeatedkey", "nopolicy", "nopolicy-secret-key"
	if err := suite.client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := suite.adm.SetUser(ctx, user, userSecret, madmin.AccountEnabled); err != nil {
		t.Fatal(err)
	}

	send := func(req *http.Request) (int, []byte) {
		resp, err := suite.TestSuiteCommon.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, body
	}
	rootKey := url.Values{xhttp.AmzAccessKeyID: {suite.accessKey}}.Encode()
	for _, tc := range []struct {
		name, accessKey, secretKey, prefix string
		hideOwn                            bool // the key's "=" escaped: its value is part of the name
		want                               int
	}{
		{"root", suite.accessKey, suite.secretKey, "", false, http.StatusOK},
		{"user without a policy", user, userSecret, "", false, http.StatusForbidden},
		{"user, root's key first", user, userSecret, rootKey + "&", false, http.StatusBadRequest},
		{"user, root's key first, own key hidden", user, userSecret, rootKey + "&", true, http.StatusBadRequest},
	} {
		req, err := http.NewRequest(http.MethodGet, suite.endPoint+"/"+bucket+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = preSignV2(req, tc.accessKey, tc.secretKey, 300); err != nil {
			t.Fatal(err)
		}
		if tc.hideOwn {
			own := xhttp.AmzAccessKeyID + "=" + tc.accessKey
			if !strings.Contains(req.URL.RawQuery, own) {
				t.Fatalf("no %q in %q", own, req.URL.RawQuery)
			}
			req.URL.RawQuery = strings.Replace(req.URL.RawQuery, own, xhttp.AmzAccessKeyID+"%3D"+tc.accessKey, 1)
		}
		req.URL.RawQuery = tc.prefix + req.URL.RawQuery
		code, body := send(req)
		if code != tc.want {
			t.Errorf("%s: HTTP %d %s, want %d", tc.name, code, body, tc.want)
		}
		// The refusal of the query, not another 400.
		if tc.want == http.StatusBadRequest && !bytes.Contains(body, []byte("<Code>AuthorizationQueryParametersError</Code>")) {
			t.Errorf("%s: HTTP %d %s, want AuthorizationQueryParametersError", tc.name, code, body)
		}
	}

	// A form body names no identity either: the handlers read the query only.
	for _, tc := range []struct {
		name, accessKey, secretKey string
		want                       int
	}{
		{"root", suite.accessKey, suite.secretKey, http.StatusOK},
		{"user", user, userSecret, http.StatusForbidden},
	} {
		object := "form-" + tc.name
		req, err := http.NewRequest(http.MethodPut, suite.endPoint+"/"+bucket+"/"+object, strings.NewReader(rootKey))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(xhttp.ContentType, "application/x-www-form-urlencoded")
		if err = preSignV2(req, tc.accessKey, tc.secretKey, 300); err != nil {
			t.Fatal(err)
		}
		code, body := send(req)
		oi, err := newObjectLayerFn().GetObjectInfo(ctx, bucket, object, ObjectOptions{})
		ok := code == tc.want && err == nil && oi.Size == int64(len(rootKey))
		if tc.want != http.StatusOK {
			ok = code == tc.want && isErrObjectNotFound(err)
		}
		if !ok {
			t.Errorf("%s, root's key in a form body: HTTP %d %s, want %d; stored size %d (%v)", tc.name, code, body, tc.want, oi.Size, err)
		}
	}

	// A second kind of authentication next to the URL is refused
	// (hasMultipleAuth), whoever it names.
	for _, authorization := range []string{
		"",
		signV2Algorithm + " " + suite.accessKey + ":c2lnbmF0dXJl",
		signV4Algorithm + " Credential=" + suite.accessKey + "/20261217/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=00",
	} {
		req, err := http.NewRequest(http.MethodGet, suite.endPoint+"/"+bucket+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = preSignV2(req, suite.accessKey, suite.secretKey, 300); err != nil {
			t.Fatal(err)
		}
		want, wantBody := http.StatusOK, ""
		if authorization != "" {
			req.Header.Set(xhttp.Authorization, authorization)
			// Without a date the request is refused before this check.
			req.Header.Set(xhttp.Date, UTCNow().Format(http.TimeFormat))
			want, wantBody = http.StatusBadRequest, "multiple authentication types"
		}
		if code, body := send(req); code != want || !strings.Contains(string(body), wantBody) {
			t.Errorf("presigned URL with Authorization %.16q: HTTP %d %s, want %d %q", authorization, code, body, want, wantBody)
		}
	}
}

// minio-go signs the replication subresource, so the server must sign it too.
func TestSignedV2ReplicationResource(t *testing.T) {
	cred := globalActiveCred
	for _, presigned := range []bool{false, true} {
		req, err := http.NewRequest(http.MethodGet, "http://localhost/bucket?replication", nil)
		if err != nil {
			t.Fatal(err)
		}
		var got APIErrorCode
		if presigned {
			req = signer.PreSignV2(*req, cred.AccessKey, cred.SecretKey, 300, false)
			req.RequestURI = req.URL.RequestURI()
			req.Form = req.URL.Query()
			got = doesPresignV2SignatureMatch(req)
		} else {
			req = signer.SignV2(*req, cred.AccessKey, cred.SecretKey, false)
			req.RequestURI = req.URL.RequestURI()
			got = doesSignV2Match(req)
		}
		if got != ErrNone {
			t.Errorf("?replication signed by minio-go, presigned %t: %s", presigned, niceError(got))
		}
	}
}
