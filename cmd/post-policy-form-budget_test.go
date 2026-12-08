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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/minio/minio/internal/auth"
)

// TestPostPolicyFormBudget sends PostPolicy forms of many plain fields of
// maxFormFieldSize each (fork note 116). The fields of one form share one
// budget of about 20 MiB, read before the signature is checked: a form over
// it is refused as malformed, whatever its signature.
func TestPostPolicyFormBudget(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testPostPolicyFormBudget})
}

func testPostPolicyFormBudget(obj ObjectLayer, instanceType, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	post := func(cred auth.Credentials, fields int) *httptest.ResponseRecorder {
		t.Helper()
		value := strings.Repeat("a", int(maxFormFieldSize))
		form := make(map[string]string, fields)
		for i := range fields {
			form[fmt.Sprintf("x-amz-meta-f%d", i)] = value
		}
		now := UTCNow()
		region := globalSite.Region()
		policyDoc := buildGenericPolicy(now, cred.AccessKey, region, bucket, "budget", false)
		req, err := newPostRequestV4Generic("", bucket, "budget", []byte("hello"),
			cred.AccessKey, cred.SecretKey, region, now, policyDoc, form, false, false, false)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	wrongSecret := root
	wrongSecret.SecretKey = "not-the-secret-key"
	for _, c := range []struct {
		name   string
		cred   auth.Credentials
		fields int
		code   int
		want   string
	}{
		// 25 MiB of fields: over the budget, refused before the signature.
		{"over the budget, signed", root, 25, http.StatusBadRequest, "MalformedPOSTRequest"},
		{"over the budget, wrong secret", wrongSecret, 25, http.StatusBadRequest, "MalformedPOSTRequest"},
		// 10 MiB of fields: within it, the signature decides.
		{"within the budget, wrong secret", wrongSecret, 10, http.StatusForbidden, "SignatureDoesNotMatch"},
	} {
		rec := post(c.cred, c.fields)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s: %s: got %d %.300s, want %d %s", instanceType, c.name, rec.Code, rec.Body.String(), c.code, c.want)
		}
	}
	if _, err := obj.GetObjectInfo(t.Context(), bucket, "budget/upload.txt", ObjectOptions{}); err == nil {
		t.Errorf("%s: an object was written", instanceType)
	}
}
