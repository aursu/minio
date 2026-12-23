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
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio/internal/auth"
)

// Each field of a POST form must be named by a condition of the signed
// policy. A fan-out entry stores its own metadata and tags, so they are held
// to the same rule: a policy that names none of them does not let the entry
// store them (fork note 216).
func TestPostPolicyFanOutEntryFieldsNamed(t *testing.T) {
	ExecObjectLayerAPITest(ExecObjectLayerAPITestArgs{t: t, objAPITest: testPostPolicyFanOutEntryFieldsNamed})
}

func testPostPolicyFanOutEntryFieldsNamed(obj ObjectLayer, instance, bucket string, router http.Handler, root auth.Credentials, t *testing.T) {
	tagging := fanOutTestTagging("planted", "yes")
	for i, c := range []struct {
		name  string
		entry minio.PutObjectFanOutEntry
		form  map[string]string
		conds []string
		want  int
	}{
		{name: "user metadata no condition names", entry: minio.PutObjectFanOutEntry{
			UserMetadata: map[string]string{"X-Amz-Meta-Planted": "yes"},
		}, want: http.StatusForbidden},
		{name: "MinIO user metadata no condition names", entry: minio.PutObjectFanOutEntry{
			UserMetadata: map[string]string{"X-Minio-Meta-Planted": "yes"},
		}, want: http.StatusForbidden},
		{name: "a header no condition names", entry: minio.PutObjectFanOutEntry{
			UserMetadata: map[string]string{"Content-Disposition": "attachment"},
		}, want: http.StatusForbidden},
		{name: "a tag without a condition on $tagging", entry: minio.PutObjectFanOutEntry{
			UserTags: map[string]string{"planted": "yes"},
		}, want: http.StatusForbidden},
		{name: "one of two keys named", entry: minio.PutObjectFanOutEntry{
			UserMetadata: map[string]string{"X-Amz-Meta-Named": "yes", "X-Amz-Meta-Planted": "yes"},
		}, conds: []string{`["starts-with", "$x-amz-meta-named", ""]`}, want: http.StatusForbidden},
		{name: "user metadata named", entry: minio.PutObjectFanOutEntry{
			UserMetadata: map[string]string{"X-Amz-Meta-Planted": "yes"},
		}, conds: []string{`["starts-with", "$x-amz-meta-planted", ""]`}, want: http.StatusOK},
		{name: "a header named", entry: minio.PutObjectFanOutEntry{
			UserMetadata: map[string]string{"Content-Disposition": "attachment"},
		}, conds: []string{`["starts-with", "$Content-Disposition", ""]`}, want: http.StatusOK},
		{name: "a tag named", entry: minio.PutObjectFanOutEntry{
			UserTags: map[string]string{"planted": "yes"},
		}, form: map[string]string{"tagging": tagging}, conds: []string{fmt.Sprintf(`["eq", "$tagging", "%s"]`, tagging)}, want: http.StatusOK},
		{name: "nothing of its own (control)", want: http.StatusOK},
	} {
		prefix := fmt.Sprintf("fields%d", i)
		c.entry.Key = prefix + "/entry"
		form := map[string]string{"x-minio-fanout-list": fanOutTestList(t, c.entry)}
		for k, v := range c.form {
			form[k] = v
		}
		rec := fanOutTestPostForm(t, router, bucket, prefix, root, form, c.conds...)
		if rec.Code != c.want {
			t.Errorf("%s: %s: got %d %s, want %d", instance, c.name, rec.Code, rec.Body.String(), c.want)
		}
		if c.want == http.StatusForbidden && !strings.Contains(rec.Body.String(), "not specified in the policy") {
			t.Errorf("%s: %s: %s, want the unnamed field reported", instance, c.name, rec.Body.String())
		}
		oi, err := obj.GetObjectInfo(t.Context(), bucket, c.entry.Key, ObjectOptions{})
		if (err == nil) != (c.want == http.StatusOK) {
			t.Errorf("%s: %s: entry written %t (%v), want %t", instance, c.name, err == nil, err, c.want == http.StatusOK)
			continue
		}
		if err == nil {
			for k, v := range c.entry.UserMetadata {
				if got := oi.UserDefined[k]; got != v && oi.UserDefined[strings.ToLower(k)] != v {
					t.Errorf("%s: %s: stored %s = %q, want %q", instance, c.name, k, got, v)
				}
			}
			if len(c.entry.UserTags) > 0 && oi.UserTags != "planted=yes" {
				t.Errorf("%s: %s: stored tags %q, want planted=yes", instance, c.name, oi.UserTags)
			}
		}
	}
}
