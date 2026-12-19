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
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/minio/minio/internal/auth"
	xhttp "github.com/minio/minio/internal/http"
)

// conditionRequest is a request for /bucket/object?query, signed in the
// header with V4 when signed is true, with the given headers.
func conditionRequest(query string, signed bool, headers map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodPut, "/bucket/object?"+query, nil)
	if signed {
		r.Header.Set(xhttp.Authorization, signV4Algorithm+" Credential=alice/20261219/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=00")
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	r.ParseForm()
	return r
}

// TestConditionValuesAreHandlerValues: a condition value is the value the
// handler acts on, in whatever spelling the request uses for it (fork note
// 194).
func TestConditionValuesAreHandlerValues(t *testing.T) {
	const vid = "6f1c2a3b-4d5e-4f60-8a1b-2c3d4e5f6a7b"
	until := UTCNow().Add(3650 * 24 * time.Hour).Format(time.RFC3339)
	alice := auth.Credentials{AccessKey: "alice"}
	for _, tc := range []struct {
		name    string
		query   string
		signed  bool
		headers map[string]string
		key     string
		want    []string
	}{
		{"lock mode in lower case", "", true, map[string]string{xhttp.AmzObjectLockMode: "compliance"}, "object-lock-mode", []string{"COMPLIANCE"}},
		{"lock mode in mixed case", "", true, map[string]string{xhttp.AmzObjectLockMode: "Compliance"}, "object-lock-mode", []string{"COMPLIANCE"}},
		{"legal hold in lower case", "", true, map[string]string{xhttp.AmzObjectLockLegalHold: "on"}, "object-lock-legal-hold", []string{"ON"}},
		{"retention days of a header date", "", true, map[string]string{xhttp.AmzObjectLockMode: "GOVERNANCE", xhttp.AmzObjectLockRetainUntilDate: until}, "object-lock-remaining-retention-days", []string{"3650"}},
		{"SSE-S3 in lower case", "", true, map[string]string{xhttp.AmzServerSideEncryption: "aes256"}, xhttp.AmzServerSideEncryption, []string{"AES256"}},
		{"SSE-KMS stays", "", true, map[string]string{xhttp.AmzServerSideEncryption: "aws:kms"}, xhttp.AmzServerSideEncryption, []string{"aws:kms"}},
		{"KMS key ID", "", true, map[string]string{xhttp.AmzServerSideEncryptionKmsID: "my-key"}, xhttp.AmzServerSideEncryptionKmsID, []string{"my-key", "arn:aws:kms:my-key"}},
		{"KMS key ARN", "", true, map[string]string{xhttp.AmzServerSideEncryptionKmsID: "arn:aws:kms:my-key"}, xhttp.AmzServerSideEncryptionKmsID, []string{"my-key", "arn:aws:kms:my-key"}},
		{"presigned without payload hash", "X-Amz-Algorithm=" + signV4Algorithm + "&X-Amz-Credential=alice%2F20261219%2Fus-east-1%2Fs3%2Faws4_request&X-Amz-Signature=00", false, nil, xhttp.AmzContentSha256, []string{unsignedPayload}},
		{"presigned query hash over header", "X-Amz-Algorithm=" + signV4Algorithm + "&X-Amz-Credential=alice%2F20261219%2Fus-east-1%2Fs3%2Faws4_request&X-Amz-Signature=00&X-Amz-Content-Sha256=" + emptySHA256, false, map[string]string{xhttp.AmzContentSha256: unsignedPayload}, xhttp.AmzContentSha256, []string{emptySHA256}},
		{"signed payload hash header", "", true, map[string]string{xhttp.AmzContentSha256: unsignedPayload}, xhttp.AmzContentSha256, []string{unsignedPayload}},
		{"version ID with a leading space", "versionId=%20" + vid, true, nil, "versionid", []string{vid}},
		{"version ID with a trailing space", "versionId=" + vid + "%20", true, nil, "versionid", []string{vid}},
		{"version ID in upper case", "versionId=6F1C2A3B-4D5E-4F60-8A1B-2C3D4E5F6A7B", true, nil, "versionid", []string{vid}},
		{"version ID as a URN", "versionId=urn:uuid:" + vid, true, nil, "versionid", []string{vid}},
		{"null version ID", "versionId=null", true, nil, "versionid", []string{"null"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := getConditionValues(conditionRequest(tc.query, tc.signed, tc.headers), "", alice)
			if got := args[tc.key]; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("args[%q] = %q, want %q", tc.key, got, tc.want)
			}
		})
	}
}

// TestConditionValuesVersionHeader: the version a handler passes for a
// check (a copy's source, a DeleteObjects entry) is canonical too.
func TestConditionValuesVersionHeader(t *testing.T) {
	const vid = "6f1c2a3b-4d5e-4f60-8a1b-2c3d4e5f6a7b"
	r := conditionRequest("", true, map[string]string{requestVersionIDHeader: "6F1C2A3B-4D5E-4F60-8A1B-2C3D4E5F6A7B"})
	if got := getConditionValues(r, "", auth.Credentials{AccessKey: "alice"})["versionid"]; !reflect.DeepEqual(got, []string{vid}) {
		t.Errorf("versionid = %q, want [%s]", got, vid)
	}
}

// TestConditionValuesClaims: a claim does not replace a value the server
// or the request sets, nor add one the request could set; other claims are
// values under their names. An LDAP user's short name is its username.
func TestConditionValuesClaims(t *testing.T) {
	const vid = "6f1c2a3b-4d5e-4f60-8a1b-2c3d4e5f6a7b"
	exp := UTCNow().Add(time.Hour)
	openid := auth.Credentials{
		AccessKey: "TMPKEY", SessionToken: "token", Expiration: exp, ParentUser: "openid-parent",
		Claims: map[string]any{
			"x-amz-server-side-encryption": "AES256",
			"versionid":                    "claimed",
			"prefix":                       "public/",
			"delimiter":                    "/",
			"max-keys":                     "1",
			"object-lock-mode":             "GOVERNANCE",
			"username":                     "root",
			"principaltype":                "Account",
			"ldapUsername":                 "mallory",
			"email":                        "bob@example.com",
			"preferred_username":           "bob",
		},
	}
	r := conditionRequest("versionId="+vid, true, nil)
	args := getConditionValues(r, "", openid)
	for key, want := range map[string][]string{
		"x-amz-server-side-encryption": nil,
		"versionid":                    {vid},
		"prefix":                       nil,
		"delimiter":                    nil,
		"max-keys":                     nil,
		"object-lock-mode":             nil,
		"username":                     {"openid-parent"},
		"principaltype":                {"AssumedRole"},
		"email":                        {"bob@example.com"},
		"preferred_username":           {"bob"},
	} {
		if got := args[key]; !reflect.DeepEqual(got, want) {
			t.Errorf("openid: args[%q] = %q, want %q", key, got, want)
		}
	}

	const dn = "uid=bob,ou=people,dc=example,dc=org"
	ldap := auth.Credentials{
		AccessKey: "TMPKEY", SessionToken: "token", Expiration: exp, ParentUser: dn,
		Claims: map[string]any{ldapUser: dn, ldapUserN: "bob", "ldapAttrib_dept": "eng"},
	}
	args = getConditionValues(conditionRequest("", true, nil), "", ldap)
	for key, want := range map[string][]string{
		"username":    {"bob"},
		"user":        {dn},
		"attrib_dept": {"eng"},
		"userid":      {dn},
	} {
		if got := args[key]; !reflect.DeepEqual(got, want) {
			t.Errorf("ldap: args[%q] = %q, want %q", key, got, want)
		}
	}
	if got := args[xhttp.AmzContentSha256]; !reflect.DeepEqual(got, []string{emptySHA256}) {
		t.Errorf("signed request without a payload hash: %q, want [%s]", got, emptySHA256)
	}
}
