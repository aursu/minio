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

package http

import (
	"net/http"
	"strings"
	"testing"
)

// TestRedactQuery covers the LDAP password cases of upstream's
// redactLDAPPwd test and the parameters of fork/notes/142-trace-credentials.md.
func TestRedactQuery(t *testing.T) {
	testCases := []struct {
		query         string
		expectedQuery string
	}{
		{"", ""},
		{
			"?Action=AssumeRoleWithLDAPIdentity&LDAPUsername=myusername&LDAPPassword=can+youreadthis%3F&Version=2011-06-15",
			"?Action=AssumeRoleWithLDAPIdentity&LDAPUsername=myusername&LDAPPassword=*REDACTED*&Version=2011-06-15",
		},
		{
			"LDAPPassword=can+youreadthis%3F&Version=2011-06-15&?Action=AssumeRoleWithLDAPIdentity&LDAPUsername=myusername",
			"LDAPPassword=*REDACTED*&Version=2011-06-15&?Action=AssumeRoleWithLDAPIdentity&LDAPUsername=myusername",
		},
		{
			"?Action=AssumeRoleWithLDAPIdentity&LDAPUsername=myusername&Version=2011-06-15&LDAPPassword=can+youreadthis%3F",
			"?Action=AssumeRoleWithLDAPIdentity&LDAPUsername=myusername&Version=2011-06-15&LDAPPassword=*REDACTED*",
		},
		{
			"?x=y&a=b",
			"?x=y&a=b",
		},
		{
			"X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=AKIA%2F20261212%2Fus-east-1%2Fs3%2Faws4_request&X-Amz-Date=20261212T000000Z&X-Amz-Expires=3600&X-Amz-Security-Token=tok%2Ben&X-Amz-SignedHeaders=host&X-Amz-Signature=abcdef",
			"X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=AKIA%2F20261212%2Fus-east-1%2Fs3%2Faws4_request&X-Amz-Date=20261212T000000Z&X-Amz-Expires=3600&X-Amz-Security-Token=*REDACTED*&X-Amz-SignedHeaders=host&X-Amz-Signature=*REDACTED*",
		},
		{
			"AWSAccessKeyId=AKIA&Expires=1700000000&Signature=abc%2Bdef%3D",
			"AWSAccessKeyId=AKIA&Expires=1700000000&Signature=*REDACTED*",
		},
		{
			"x-amz-signature=abc&Action=AssumeRoleWithWebIdentity&WebIdentityToken=eyJ&Version=2011-06-15",
			"x-amz-signature=*REDACTED*&Action=AssumeRoleWithWebIdentity&WebIdentityToken=*REDACTED*&Version=2011-06-15",
		},
		{
			"Action=AssumeRoleWithWebIdentity&WebIdentityToken=eyJ&WebIdentityAccessToken=ya29.live",
			"Action=AssumeRoleWithWebIdentity&WebIdentityToken=*REDACTED*&WebIdentityAccessToken=*REDACTED*",
		},
		{
			"Action=AssumeRoleWithClientGrants&Token=eyJ&DurationSeconds=900&tokenless&Token",
			"Action=AssumeRoleWithClientGrants&Token=*REDACTED*&DurationSeconds=900&tokenless&Token",
		},
		{
			"X%2DAmz%2DSignature=abc&prefix=Token%3Dx",
			"X%2DAmz%2DSignature=*REDACTED*&prefix=Token%3Dx",
		},
	}
	for i, test := range testCases {
		gotQuery := RedactQuery(test.query)
		if gotQuery != test.expectedQuery {
			t.Fatalf("test %d: expected %s got %s", i+1, test.expectedQuery, gotQuery)
		}
	}
}

// TestRedactHeaders: the signature and secrets go, the access key and
// the signed headers stay (fork/notes/142-trace-credentials.md).
func TestRedactHeaders(t *testing.T) {
	testCases := []struct {
		name, value, want string
	}{
		{
			"Authorization",
			"AWS4-HMAC-SHA256 Credential=AKIA/20261212/us-east-1/s3/aws4_request, SignedHeaders=host;x-amz-date, Signature=0123abcd",
			"AWS4-HMAC-SHA256 Credential=AKIA/20261212/us-east-1/s3/aws4_request, SignedHeaders=host;x-amz-date, Signature=*REDACTED*",
		},
		{"Authorization", "AWS AKIA:c2lnbmF0dXJl", "AWS AKIA:*REDACTED*"},
		{"Authorization", "Bearer eyJhbGciOi.payload.sig", "Bearer *REDACTED*"},
		{"Authorization", "AWS4-HMAC-SHA256 garbage", "AWS4-HMAC-SHA256 *REDACTED*"},
		{"Authorization", "opaque", "*REDACTED*"},
		{"X-Amz-Security-Token", "session-token", "*REDACTED*"},
		{"X-Amz-Server-Side-Encryption-Customer-Key", "MzJieXRlc2xvbmdzZWNyZXRrZXltdXN0cHJvdmlkZWQ=", "*REDACTED*"},
		{"X-Amz-Copy-Source-Server-Side-Encryption-Customer-Key", "MzJieXRlc2xvbmdzZWNyZXRrZXltdXN0cHJvdmlkZWQ=", "*REDACTED*"},
		{"X-Amz-Server-Side-Encryption-Customer-Key-Md5", "7PpPLAK26ONlVUGOWlusfg==", "7PpPLAK26ONlVUGOWlusfg=="},
		{"X-Amz-Content-Sha256", "UNSIGNED-PAYLOAD", "UNSIGNED-PAYLOAD"},
	}
	for _, tc := range testCases {
		h := http.Header{}
		h.Set(tc.name, tc.value)
		RedactHeaders(h)
		if got := h.Get(tc.name); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Every value of a repeated header is redacted, and an empty value stays
// empty (fork note 229).
func TestRedactHeadersEveryValue(t *testing.T) {
	const token, key = "sts-session-secret", "c2VjcmV0LXNzZWMtY3VzdG9tZXIta2V5LTMyYnl0ZXM="
	h := http.Header{
		"Authorization":                                         {"", "Bearer eyJhbGciOi.payload.sig"},
		"X-Amz-Security-Token":                                  {"", token, token},
		"X-Amz-Server-Side-Encryption-Customer-Key":             {"", key},
		"X-Amz-Copy-Source-Server-Side-Encryption-Customer-Key": {key, key},
	}
	RedactHeaders(h)
	want := http.Header{
		"Authorization":                                         {"", "Bearer *REDACTED*"},
		"X-Amz-Security-Token":                                  {"", "*REDACTED*", "*REDACTED*"},
		"X-Amz-Server-Side-Encryption-Customer-Key":             {"", "*REDACTED*"},
		"X-Amz-Copy-Source-Server-Side-Encryption-Customer-Key": {"*REDACTED*", "*REDACTED*"},
	}
	for name, vals := range want {
		if got := h[name]; strings.Join(got, "|") != strings.Join(vals, "|") {
			t.Errorf("%s: %q, want %q", name, got, vals)
		}
	}
}
