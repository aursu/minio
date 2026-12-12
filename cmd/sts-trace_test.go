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
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio-go/v7"
	cr "github.com/minio/minio-go/v7/pkg/credentials"
)

// TestSTSTraceHasNoSecrets subscribes to the trace as `mc admin trace -v`
// does and runs AssumeRole, a request signed with the issued credentials and
// a presigned GET with them. No trace event may carry the user's secret key,
// the issued secret key or session token, or a request signature (note 142).
func (s *TestSuiteIAM) TestSTSTraceHasNoSecrets(c *check) {
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()

	bucket := getRandomBucketName()
	if err := s.client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
		c.Fatalf("bucket create error: %v", err)
	}
	accessKey, secretKey := mustGenerateCredentials(c)
	if err := s.adm.SetUser(ctx, accessKey, secretKey, madmin.AccountEnabled); err != nil {
		c.Fatalf("Unable to set user: %v", err)
	}
	if _, err := s.adm.AttachPolicy(ctx, madmin.PolicyAssociationReq{
		Policies: []string{"readwrite"},
		User:     accessKey,
	}); err != nil {
		c.Fatalf("Unable to attach policy: %v", err)
	}

	traceCh := make(chan madmin.TraceInfo, 1000)
	traceCtx, traceCancel := context.WithCancel(ctx)
	defer traceCancel()
	if err := globalTrace.Subscribe(madmin.TraceAll, traceCh, traceCtx.Done(), nil); err != nil {
		c.Fatalf("trace subscribe: %v", err)
	}

	assumeRole := cr.STSAssumeRole{
		Client:      s.TestSuiteCommon.client,
		STSEndpoint: s.endPoint,
		Options:     cr.STSAssumeRoleOptions{AccessKey: accessKey, SecretKey: secretKey},
	}
	value, err := assumeRole.Retrieve()
	if err != nil {
		c.Fatalf("err calling assumeRole: %v", err)
	}
	stsClient, err := minio.New(s.endpoint, &minio.Options{
		Creds:     cr.NewStaticV4(value.AccessKeyID, value.SecretAccessKey, value.SessionToken),
		Secure:    s.secure,
		Transport: s.TestSuiteCommon.client.Transport,
	})
	if err != nil {
		c.Fatalf("Error initializing client: %v", err)
	}
	c.mustListObjects(ctx, stsClient, bucket)
	presigned, err := stsClient.PresignedGetObject(ctx, bucket, "no-such-object", time.Hour, nil)
	if err != nil {
		c.Fatalf("presign: %v", err)
	}
	resp, err := s.TestSuiteCommon.client.Get(presigned.String())
	if err != nil {
		c.Fatalf("presigned GET: %v", err)
	}
	resp.Body.Close()
	presignedSignature := presigned.Query().Get("X-Amz-Signature")

	secrets := map[string]string{
		"user secret key":           secretKey,
		"issued secret key":         value.SecretAccessKey,
		"issued session token":      value.SessionToken,
		"presigned URL signature":   presignedSignature,
		"escaped session token":     url.QueryEscape(value.SessionToken),
		"escaped issued secret key": url.QueryEscape(value.SecretAccessKey),
	}
	seen := map[string]bool{}
	deadline := time.After(5 * time.Second)
	for !(seen["sts.AssumeRole"] && seen["s3.ListObjectsV2"] && seen["s3.GetObject"]) {
		select {
		case ti := <-traceCh:
			seen[ti.FuncName] = true
			if ti.HTTP == nil {
				continue
			}
			buf, err := json.Marshal(ti)
			if err != nil {
				c.Fatalf("marshal trace: %v", err)
			}
			// Bodies are bytes, base64 in the JSON: search them as sent.
			event := string(buf) + string(ti.HTTP.ReqInfo.Body) + string(ti.HTTP.RespInfo.Body)
			for what, secret := range secrets {
				if secret != "" && strings.Contains(event, secret) {
					c.Fatalf("trace of %s carries the %s: %s", ti.FuncName, what, event)
				}
			}
			if auth := http.Header(ti.HTTP.ReqInfo.Headers).Get("Authorization"); strings.Contains(auth, "Signature=") &&
				!strings.HasSuffix(auth, "Signature=*REDACTED*") {
				c.Fatalf("trace of %s: Authorization %q, want the signature redacted", ti.FuncName, auth)
			}
			switch ti.FuncName {
			case "s3.ListObjectsV2":
				h := http.Header(ti.HTTP.ReqInfo.Headers)
				if got := h.Get("X-Amz-Security-Token"); got != "*REDACTED*" {
					c.Fatalf("trace of %s: session token header %q, want *REDACTED*", ti.FuncName, got)
				}
				if got := h.Get("Authorization"); !strings.Contains(got, "Credential="+value.AccessKeyID+"/") ||
					!strings.HasSuffix(got, "Signature=*REDACTED*") {
					c.Fatalf("trace of %s: Authorization %q, want the access key kept and the signature redacted", ti.FuncName, got)
				}
			case "s3.GetObject":
				if !strings.Contains(ti.HTTP.ReqInfo.RawQuery, "X-Amz-Signature=*REDACTED*") {
					c.Fatalf("trace of %s: query %q, want the signature redacted", ti.FuncName, ti.HTTP.ReqInfo.RawQuery)
				}
			}
		case <-deadline:
			c.Fatalf("trace events seen: %v; want sts.AssumeRole, s3.ListObjectsV2 and s3.GetObject", seen)
		}
	}
}
