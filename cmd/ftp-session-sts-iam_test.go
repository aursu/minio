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
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
)

// TestIAMFTPSessionSTS: an LDAP user's FTP session keeps the temporary
// credentials it made until they are halfway to their expiry, the directory
// lookup changes, or the server no longer knows them (fork note 258). Its
// name starts with TestIAM so that the IAM integration workflow, which has
// an LDAP server, runs it.
func TestIAMFTPSessionSTS(t *testing.T) {
	for i, testCase := range iamTestSuites {
		t.Run(
			fmt.Sprintf("Test: %d, ServerType: %s", i+1, testCase.ServerTypeDescription),
			func(t *testing.T) {
				c := &check{t, testCase.serverType}
				suite := testCase
				ldapServer := os.Getenv(EnvTestLDAPServer)
				if ldapServer == "" {
					c.Skipf("Skipping LDAP test as no LDAP server is provided via %s", EnvTestLDAPServer)
				}
				suite.SetUpSuite(c)
				defer suite.TearDownSuite(c)
				suite.SetUpLDAP(c, ldapServer)
				suite.FTPSessionKeepsSTS(c)
			},
		)
	}
}

func (s *TestSuiteIAM) FTPSessionKeepsSTS(c *check) {
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()
	req := madmin.PolicyAssociationReq{Policies: []string{"readonly"}, User: collisionDillonDN}
	if _, err := s.adm.AttachPolicyLDAP(ctx, req); err != nil {
		c.Fatalf("Unable to attach a policy to %s: %v", collisionDillonDN, err)
	}
	defer func() {
		if _, err := s.adm.DetachPolicyLDAP(context.Background(), req); err != nil {
			c.Fatalf("Unable to detach the policy from %s: %v", collisionDillonDN, err)
		}
	}()

	login, err := ftpPasswordLogin("dillon", "dillon", "203.0.113.70")
	if err != nil || login == nil || login.ldapDN != collisionDillonDN {
		c.Fatalf("FTP login of dillon by LDAP: %+v, %v", login, err)
	}
	// command returns the access key of the credentials one command of the
	// session runs with.
	command := func() string {
		c.Helper()
		creds, err := login.minioCredentials("dillon")
		if err != nil {
			c.Fatalf("the session's credentials: %v", err)
		}
		v, err := creds.Get()
		if err != nil {
			c.Fatal(err)
		}
		return v.AccessKeyID
	}
	edit := func(f func(*ftpSessionSTS)) {
		login.sts.mu.Lock()
		defer login.sts.mu.Unlock()
		f(login.sts)
	}

	first := command()
	for i := range 5 {
		if ak := command(); ak != first {
			c.Errorf("command %d of the session made new credentials %s; want %s kept", i+2, ak, first)
		}
	}

	edit(func(sts *ftpSessionSTS) { sts.renewAfter = UTCNow().Add(-time.Second) })
	renewed := command()
	if renewed == first {
		c.Errorf("credentials halfway to their expiry were kept: %s", renewed)
	}
	if ak := command(); ak != renewed {
		c.Errorf("the renewed credentials %s were not kept: %s", renewed, ak)
	}

	edit(func(sts *ftpSessionSTS) { sts.groups = append(sts.groups, "cn=another-group,dc=min,dc=io") })
	regrouped := command()
	if regrouped == renewed {
		c.Errorf("credentials made from other groups were kept: %s", regrouped)
	}

	edit(func(sts *ftpSessionSTS) { sts.accessKey = "unknown-to-the-server" })
	if ak := command(); ak == regrouped {
		c.Errorf("credentials the server does not know were kept: %s", ak)
	}

	other, err := ftpPasswordLogin("dillon", "dillon", "203.0.113.71")
	if err != nil || other == nil {
		c.Fatalf("a second FTP login of dillon: %+v, %v", other, err)
	}
	if creds, err := other.minioCredentials("dillon"); err != nil {
		c.Errorf("the second session's credentials: %v", err)
	} else if v, _ := creds.Get(); v.AccessKeyID == command() {
		c.Errorf("two sessions share the credentials %s", v.AccessKeyID)
	}
}
