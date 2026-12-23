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
	"net/url"
	"strings"
)

// Redaction of request credentials for the places that copy requests out of
// the server: HTTP trace and audit entries. Their readers hold
// admin:ServerTrace or read an audit sink; they must not get what would let
// them act as the caller or as a node of the cluster
// (fork/notes/142-trace-credentials.md, fork/notes/149-audit-credentials.md).

// The Authorization schemes of AWS signature V4 and V2.
const (
	signV4Scheme = "AWS4-HMAC-SHA256"
	signV2Scheme = "AWS"
)

// secretQueryKeys names the query parameters whose values are secrets: the
// signature and session token of a presigned URL (V4 and V2), and the
// password and identity tokens STS takes in the query, the OAuth access
// token of AssumeRoleWithWebIdentity included. Lower case.
var secretQueryKeys = map[string]struct{}{
	"x-amz-signature":        {},
	"x-amz-security-token":   {},
	"signature":              {},
	"ldappassword":           {},
	"webidentitytoken":       {},
	"webidentityaccesstoken": {},
	"token":                  {},
}

// IsSecretQueryKey reports whether the value of the query parameter key is
// a secret. The comparison ignores case.
func IsSecretQueryKey(key string) bool {
	_, ok := secretQueryKeys[strings.ToLower(key)]
	return ok
}

// RedactQuery replaces the values of the secret parameters of a raw query
// with *REDACTED*, keeping the rest of the raw query as it came.
func RedactQuery(rawQuery string) string {
	if rawQuery == "" {
		return rawQuery
	}
	params := strings.Split(rawQuery, "&")
	for i, param := range params {
		rawKey, _, hasValue := strings.Cut(param, "=")
		if !hasValue {
			continue
		}
		key := strings.TrimPrefix(rawKey, "?")
		if unescaped, err := url.QueryUnescape(key); err == nil {
			key = unescaped
		}
		if IsSecretQueryKey(key) {
			params[i] = rawKey + "=*REDACTED*"
		}
	}
	return strings.Join(params, "&")
}

// RedactHeaders replaces secrets in request headers: the signature of an
// Authorization header (the rest names the access key and the signed
// headers), any other Authorization value whole (a bearer token), the
// session token, and SSE-C keys.
func RedactHeaders(h http.Header) {
	// Every value of a repeated header, not only the first (fork note 229).
	auth := http.CanonicalHeaderKey(Authorization)
	for i, v := range h[auth] {
		if v != "" {
			h[auth][i] = RedactAuthorization(v)
		}
	}
	for _, name := range []string{
		AmzSecurityToken,
		AmzServerSideEncryptionCustomerKey,
		AmzServerSideEncryptionCopyCustomerKey,
	} {
		key := http.CanonicalHeaderKey(name)
		for i, v := range h[key] {
			if v != "" {
				h[key][i] = "*REDACTED*"
			}
		}
	}
}

// RedactAuthorization keeps the access key and the signed headers of a V4
// or V2 signature and drops the signature; any other scheme is dropped
// whole, scheme name kept.
func RedactAuthorization(auth string) string {
	switch {
	case strings.HasPrefix(auth, signV4Scheme+" "):
		if i := strings.Index(auth, "Signature="); i >= 0 {
			return auth[:i] + "Signature=*REDACTED*"
		}
		return signV4Scheme + " *REDACTED*"
	case strings.HasPrefix(auth, signV2Scheme+" "):
		if i := strings.LastIndex(auth, ":"); i >= 0 {
			return auth[:i] + ":*REDACTED*"
		}
		return signV2Scheme + " *REDACTED*"
	}
	if scheme, _, ok := strings.Cut(auth, " "); ok {
		return scheme + " *REDACTED*"
	}
	return "*REDACTED*"
}
