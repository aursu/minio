// Copyright (c) 2015-2024 MinIO, Inc.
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

package dns

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

// The token the DNS webhook gets expires 15 minutes after it is made (fork
// note 224): it held 15 minutes in nanoseconds, read as a date about 28,000
// years ahead.
func TestOperatorDNSTokenExpiry(t *testing.T) {
	c := &OperatorDNS{username: "webhook-user", password: "webhook-secret"}
	r, err := http.NewRequest(http.MethodPost, "http://dns.example/bucket", nil)
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	if err = c.addAuthHeader(r); err != nil {
		t.Fatal(err)
	}
	claims := &jwt.StandardClaims{}
	if _, err = jwt.ParseWithClaims(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), claims, func(*jwt.Token) (any, error) {
		return []byte("webhook-secret"), nil
	}); err != nil {
		t.Fatalf("the token does not verify: %v", err)
	}
	exp := time.Unix(claims.ExpiresAt, 0)
	if exp.Before(before.Add(15*time.Minute-time.Second)) || exp.After(time.Now().Add(15*time.Minute+time.Second)) {
		t.Errorf("the token expires %s, want 15 minutes after %s", exp.UTC(), before.UTC())
	}
}
