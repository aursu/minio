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
	"strings"
	"testing"
	"time"

	"github.com/minio/pkg/v3/policy"
)

// TestBucketPolicyWildcardBounded checks that the server is built with the
// bounded wildcard matcher of aursu/minio-pkg (note 141): an anonymous
// GetObject against a bucket policy whose resource chains stars must be
// decided at once. With minio/pkg v3.1.3 the same check takes hours.
func TestBucketPolicyWildcardBounded(t *testing.T) {
	const bucket = "wcard"
	resource := "arn:aws:s3:::" + bucket + "/" + strings.Repeat("*a", 20) + "*b"
	config := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":["*"]},` +
		`"Action":["s3:GetObject"],"Resource":["` + resource + `"]}]}`
	bp, err := policy.ParseBucketPolicyConfig(strings.NewReader(config), bucket)
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	for _, object := range []string{strings.Repeat("a", 1000), strings.Repeat("a", 1000) + "b"} {
		allowed := bp.IsAllowed(policy.BucketPolicyArgs{
			Action:     policy.GetObjectAction,
			BucketName: bucket,
			ObjectName: object,
		})
		if want := strings.HasSuffix(object, "b"); allowed != want {
			t.Errorf("IsAllowed(%d bytes) = %v, want %v", len(object), allowed, want)
		}
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("two policy checks took %v: the wildcard matcher is not bounded", d)
	}
}
