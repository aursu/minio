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
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	xldap "github.com/minio/pkg/v3/ldap"
)

// countingDirectory is an LDAP directory that counts its binds. It accepts
// one password, if any, for every name.
type countingDirectory struct {
	binds    atomic.Int32
	password string
}

func (d *countingDirectory) Enabled() bool { return true }

func (d *countingDirectory) Bind(username, password, _ string) (*xldap.DNSearchResult, []string, error) {
	d.binds.Add(1)
	if d.password != "" && password == d.password {
		return &xldap.DNSearchResult{NormDN: "uid=" + username, ActualDN: "uid=" + username}, nil, nil
	}
	return nil, nil, errors.New("invalid credentials")
}

func (d *countingDirectory) LookupUserDN(string) (*xldap.DNSearchResult, []string, error) {
	return nil, nil, errors.New("not used")
}

func (d *countingDirectory) GetExpiryDuration(string) (time.Duration, error) {
	return time.Hour, nil
}

// TestIAMLDAPLoginLockoutBinds: with LDAP on, a service account's right
// secret refused by the login limits runs the LDAP bind a wrong secret
// runs, so the time of the refusal does not tell the secret (fork note
// 241). The directory is a fake; no LDAP server is needed.
func TestIAMLDAPLoginLockoutBinds(t *testing.T) {
	for i, testCase := range iamTestSuites {
		t.Run(
			fmt.Sprintf("Test: %d, ServerType: %s", i+1, testCase.ServerTypeDescription),
			func(t *testing.T) {
				c := &check{t, testCase.serverType}
				suite := testCase
				suite.SetUpSuite(c)
				defer suite.TearDownSuite(c)
				suite.LDAPLoginLockoutBinds(c)
			},
		)
	}
}

func (s *TestSuiteIAM) LDAPLoginLockoutBinds(c *check) {
	defer s.setBuiltinLoginLimits(c, testLoginLimits)()
	dir := &countingDirectory{}
	saved := loginLDAP
	loginLDAP = func() loginDirectory { return dir }
	defer func() { loginLDAP = saved }()

	parent, _ := s.newBuiltinUser(c)
	accessKey, secret := mustGenerateCredentials(c)
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()
	if _, err := s.adm.AddServiceAccount(ctx, madmin.AddServiceAccountReq{
		TargetUser: parent, AccessKey: accessKey, SecretKey: secret,
	}); err != nil {
		c.Fatalf("Unable to add a service account: %v", err)
	}
	const guesser, other = "203.0.113.60", "203.0.113.61"
	login := func(password, addr string) (*xldap.DNSearchResult, error) {
		_, lookup, _, err := passwordLoginLDAP(ctx, "FTP", accessKey, []byte(password), addr)
		return lookup, err
	}

	// Three wrong secrets: each binds, each is refused; the third locks
	// the key out at the guesser's address.
	for i := 1; i <= 3; i++ {
		if _, err := login("wrong-secret", guesser); !errors.Is(err, errSFTPServiceAccountRefused) {
			c.Fatalf("wrong secret %d: %v, want errSFTPServiceAccountRefused", i, err)
		}
	}
	if got := dir.binds.Load(); got != 3 {
		c.Fatalf("binds after three wrong secrets: %d, want 3", got)
	}

	// Locked out, the right secret is refused like a wrong one: after a
	// bind.
	if _, err := login(secret, guesser); !errors.Is(err, errSFTPServiceAccountRefused) {
		c.Fatalf("right secret in the lockout: %v, want errSFTPServiceAccountRefused", err)
	}
	if got := dir.binds.Load(); got != 4 {
		c.Fatalf("binds after the right secret in the lockout: %d, want 4 (one bind, as a wrong secret)", got)
	}
	if _, err := login("wrong-secret", guesser); !errors.Is(err, errSFTPServiceAccountRefused) {
		c.Fatalf("wrong secret in the lockout: %v, want errSFTPServiceAccountRefused", err)
	}
	if got := dir.binds.Load(); got != 5 {
		c.Fatalf("binds after a wrong secret in the lockout: %d, want 5", got)
	}

	// A bind that succeeds does not turn the locked-out key's name into an
	// LDAP login.
	dir.password = secret
	if lookup, err := login(secret, guesser); !errors.Is(err, errSFTPServiceAccountRefused) || lookup != nil {
		c.Fatalf("right secret in the lockout, the bind accepting it: %v, %v; want errSFTPServiceAccountRefused", lookup, err)
	}

	// Not locked out, the right secret logs in as the key without a bind.
	before := dir.binds.Load()
	cred, _, _, err := passwordLoginLDAP(ctx, "FTP", accessKey, []byte(secret), other)
	if err != nil || cred == nil || cred.AccessKey != accessKey {
		c.Fatalf("right secret from another address: %v, %v; want the access key", cred, err)
	}
	if got := dir.binds.Load(); got != before {
		c.Fatalf("binds after an accepted secret: %d, want %d", got, before)
	}
}
