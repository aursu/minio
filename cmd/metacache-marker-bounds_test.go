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
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/minio/minio/internal/auth"
)

// A listing marker comes from the client. One whose tag closes before it
// opens, or names a negative pool or set, made the server panic; it is now
// taken as a marker without a usable cache tag (fork note 224, AIStor A562).
func TestListMarkerBounds(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testListMarkerBounds})
}

func testListMarkerBounds(obj ObjectLayer, instance, bucket string, router http.Handler, cred auth.Credentials, t *testing.T) {
	for _, key := range []string{"a", "b", "c"} {
		if _, err := obj.PutObject(t.Context(), bucket, key, mustGetPutObjReader(t, bytes.NewReader([]byte("x")), 1, "", ""), ObjectOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	list := func(marker, maxKeys string) *httptest.ResponseRecorder {
		t.Helper()
		req, err := newTestSignedRequestV4(http.MethodGet, getListObjectsV1URL("", bucket, "", maxKeys, "")+"&marker="+url.QueryEscape(marker),
			0, nil, cred.AccessKey, cred.SecretKey, nil)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("%s: marker %q: panic %v", instance, marker, p)
				}
			}()
			router.ServeHTTP(rec, req)
		}()
		return rec
	}
	// A marker the server wrote, for a listing it keeps: its pool and set
	// made negative.
	var first ListObjectsResponse
	for page := 0; page < 3 && !strings.Contains(first.NextMarker, ",p:"); page++ {
		rec := list(first.NextMarker, "1")
		if rec.Code != http.StatusOK || xml.Unmarshal(rec.Body.Bytes(), &first) != nil || first.NextMarker == "" {
			t.Fatalf("%s: page %d: HTTP %d %s", instance, page+1, rec.Code, rec.Body.String())
		}
	}
	var resumed []string
	if strings.Contains(first.NextMarker, ",p:0,s:0]") {
		for _, ps := range []string{",p:-1,s:0]", ",p:0,s:-1]", ",p:-9223372036854775808,s:0]"} {
			resumed = append(resumed, strings.Replace(first.NextMarker, ",p:0,s:0]", ps, 1))
		}
	} else {
		t.Logf("%s: the first page's marker has no cache tag: %q", instance, first.NextMarker)
	}
	for _, marker := range append(resumed,
		"a][minio_cache:v2",
		"a][minio_cache:v2,id:x",
		"a[minio_cache:v2,id:x,p:-1,s:0]",
		"a[minio_cache:v2,id:x,p:0,s:-1]",
		"a[minio_cache:v2,id:x,p:99999999999,s:0]",
		"a[minio_cache:v2,id:x,p:0,s:0]", // control: a marker as the server writes it
		first.NextMarker,                 // control: the marker the server wrote
	) {
		if rec := list(marker, "1000"); rec.Code != http.StatusOK {
			t.Errorf("%s: marker %q: HTTP %d %s, want 200", instance, marker, rec.Code, rec.Body.String())
		}
	}
}
