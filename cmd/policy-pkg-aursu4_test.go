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
	"fmt"
	"io"
	"strings"

	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio-go/v7"
	"github.com/minio/pkg/v3/policy"
)

// newPolicyUser stores the policy document, creates a user and attaches the
// policy to it; it returns the user's keys.
func (s *TestSuiteIAM) newPolicyUser(ctx context.Context, c *check, policyName, doc string) (accessKey, secretKey string) {
	c.Helper()
	if err := s.adm.AddCannedPolicy(ctx, policyName, []byte(doc)); err != nil {
		c.Fatalf("policy %s: %v", policyName, err)
	}
	accessKey, secretKey = mustGenerateCredentials(c)
	if err := s.adm.SetUser(ctx, accessKey, secretKey, madmin.AccountEnabled); err != nil {
		c.Fatalf("set user: %v", err)
	}
	if _, err := s.adm.AttachPolicy(ctx, madmin.PolicyAssociationReq{Policies: []string{policyName}, User: accessKey}); err != nil {
		c.Fatalf("attach %s: %v", policyName, err)
	}
	return accessKey, secretKey
}

// TestAdminActionsGrantable: a policy can grant admin:ForceUnlock and
// admin:InspectData, and a user holding it may call the two admin APIs; a
// user without it may not (fork/notes/225-pkg-aursu4-console-master.md).
func (s *TestSuiteIAM) TestAdminActionsGrantable(c *check) {
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()

	bucket := getRandomBucketName()
	if err := s.client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("bucket create error: %v", err)
	}
	if _, err := s.client.PutObject(ctx, bucket, "obj", bytes.NewReader([]byte("data")), 4, minio.PutObjectOptions{}); err != nil {
		c.Fatalf("put: %v", err)
	}

	inspect := func(adm *madmin.AdminClient) error {
		c.Helper()
		_, rc, err := adm.Inspect(ctx, madmin.InspectOptions{Volume: bucket, File: "obj/xl.meta"})
		if err != nil {
			return err
		}
		defer rc.Close()
		_, err = io.Copy(io.Discard, rc)
		return err
	}
	// madmin's Inspect closes the response body before it reads the error, so
	// a refusal comes back with the HTTP status as its code.
	refused := func(err error) bool {
		code := madmin.ToErrorResponse(err).Code
		return code == "AccessDenied" || code == "403 Forbidden"
	}

	// The force-unlock route exists only on a distributed server, which this
	// suite does not run; ForceUnlockHandler's check is checkAdminRequestAuth,
	// which asks globalIAMSys.IsAllowed this question.
	mayForceUnlock := func(accessKey string) bool {
		return globalIAMSys.IsAllowed(policy.Args{
			AccountName:     accessKey,
			Action:          policy.Action(policy.ForceUnlockAdminAction),
			ConditionValues: map[string][]string{},
		})
	}

	// The control: a user with only S3 rights is refused both.
	ak, sk := s.newPolicyUser(ctx, c, "aa-s3-only",
		`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:GetObject"],"Resource":["arn:aws:s3:::`+bucket+`/*"]}]}`)
	other := s.getAdminClient(c, ak, sk, "")
	if mayForceUnlock(ak) {
		c.Fatalf("ForceUnlock allowed without admin:ForceUnlock")
	}
	if err := inspect(other); !refused(err) {
		c.Fatalf("Inspect without admin:InspectData: got %v, want a refusal", err)
	}

	ak, sk = s.newPolicyUser(ctx, c, "aa-force-unlock-inspect",
		`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["admin:ForceUnlock","admin:InspectData"]}]}`)
	admin := s.getAdminClient(c, ak, sk, "")
	if !mayForceUnlock(ak) {
		c.Fatalf("ForceUnlock refused with admin:ForceUnlock")
	}
	if err := inspect(admin); err != nil {
		c.Fatalf("Inspect with admin:InspectData: %v", err)
	}
}

// TestPolicyVersionIDCanonical: an s3:versionid condition written with an
// upper-case or braced version ID matches that version, which the request
// names in lower case; it does not match any other version
// (fork/notes/225-pkg-aursu4-console-master.md).
func (s *TestSuiteIAM) TestPolicyVersionIDCanonical(c *check) {
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()

	bucket := getRandomBucketName()
	if err := s.client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("bucket create error: %v", err)
	}
	if err := s.client.EnableVersioning(ctx, bucket); err != nil {
		c.Fatalf("enable versioning: %v", err)
	}
	put := func(body string) string {
		c.Helper()
		info, err := s.client.PutObject(ctx, bucket, "obj", strings.NewReader(body), int64(len(body)), minio.PutObjectOptions{})
		if err != nil {
			c.Fatalf("put: %v", err)
		}
		return info.VersionID
	}
	v1 := put("first")
	v2 := put("second")

	for i, written := range []string{strings.ToUpper(v1), "{" + strings.ToUpper(v1) + "}"} {
		doc := fmt.Sprintf(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:GetObject","s3:GetObjectVersion"],"Resource":["arn:aws:s3:::%s/*"],"Condition":{"StringEquals":{"s3:versionid":[%q]}}}]}`, bucket, written)
		accessKey, secretKey := s.newPolicyUser(ctx, c, fmt.Sprintf("vid-canonical-%d", i), doc)
		user := s.getUserClient(c, accessKey, secretKey, "")

		get := func(versionID string) string {
			c.Helper()
			obj, err := user.GetObject(ctx, bucket, "obj", minio.GetObjectOptions{VersionID: versionID})
			if err == nil {
				_, err = io.ReadAll(obj)
				obj.Close()
			}
			return minio.ToErrorResponse(err).Code
		}
		if got := get(v1); got != "" {
			c.Fatalf("policy versionid %s: GET of version %s: got %q, want success", written, v1, got)
		}
		if got := get(v2); got != "AccessDenied" {
			c.Fatalf("policy versionid %s: GET of version %s: got %q, want AccessDenied", written, v2, got)
		}
	}
}
