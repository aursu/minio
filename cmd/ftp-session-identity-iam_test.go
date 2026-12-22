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
	"os"
	"testing"

	"github.com/minio/madmin-go/v3"
)

// TestIAMFTPSessionIdentity: an FTP session works as the identity its login
// proved, whatever the login name means later (fork note 210). Its name
// starts with TestIAM so that the IAM integration workflow, which has an
// LDAP server, runs it.
func TestIAMFTPSessionIdentity(t *testing.T) {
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
				suite.FTPSessionKeepsIdentity(c)
			},
		)
	}
}

// sessionParent returns the parent user of the credentials an FTP session
// of login gets now.
func sessionParent(c *check, login *ftpLogin) (string, error) {
	c.Helper()
	creds, err := login.minioCredentials("dillon")
	if err != nil {
		return "", err
	}
	v, err := creds.Get()
	if err != nil {
		c.Fatal(err)
	}
	ui, ok := globalIAMSys.GetUser(context.Background(), v.AccessKeyID)
	if !ok {
		c.Fatalf("the session's credentials %s are unknown", v.AccessKeyID)
	}
	return ui.Credentials.ParentUser, nil
}

func (s *TestSuiteIAM) FTPSessionKeepsIdentity(c *check) {
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()
	for _, dn := range []string{collisionDillonDN, collisionLizaDN} {
		req := madmin.PolicyAssociationReq{Policies: []string{"readonly"}, User: dn}
		if _, err := s.adm.AttachPolicyLDAP(ctx, req); err != nil {
			c.Fatalf("Unable to attach a policy to %s: %v", dn, err)
		}
		defer func() {
			if _, err := s.adm.DetachPolicyLDAP(context.Background(), req); err != nil {
				c.Fatalf("Unable to detach the policy from %s: %v", dn, err)
			}
		}()
	}
	addKey := func(owner, secret string) {
		if _, err := s.adm.AddServiceAccount(ctx, madmin.AddServiceAccountReq{TargetUser: owner, AccessKey: "dillon", SecretKey: secret}); err != nil {
			c.Fatalf("Unable to add %s's access key named dillon: %v", owner, err)
		}
	}
	deleteKey := func() {
		if err := s.adm.DeleteServiceAccount(context.Background(), "dillon"); err != nil {
			c.Fatalf("Unable to delete the access key named dillon: %v", err)
		}
	}

	// dillon logs in by LDAP before any access key is named like him.
	ldapLogin, err := ftpPasswordLogin("dillon", "dillon", "203.0.113.60")
	if err != nil || ldapLogin == nil || ldapLogin.ldapDN != collisionDillonDN {
		c.Fatalf("FTP login of dillon by LDAP: %+v, %v", ldapLogin, err)
	}

	// liza's access key named dillon appears: the session stays dillon's.
	addKey("liza", collisionKeySecret)
	defer deleteKey()
	if parent, err := sessionParent(c, ldapLogin); parent != collisionDillonDN || err != nil {
		c.Errorf("the LDAP session after liza's key appeared works as %q, %v; want %s", parent, err, collisionDillonDN)
	}

	// A login with the key's secret is liza's key.
	keyLogin, err := ftpPasswordLogin("dillon", collisionKeySecret, "203.0.113.61")
	if err != nil || keyLogin == nil || !keyLogin.serviceAccount || keyLogin.parent != collisionLizaDN {
		c.Fatalf("FTP login with the key's secret: %+v, %v", keyLogin, err)
	}
	if parent, err := sessionParent(c, keyLogin); parent != collisionLizaDN || err != nil {
		c.Errorf("the key's session works as %q, %v; want %s", parent, err, collisionLizaDN)
	}

	// The key is deleted and created again by dillon: liza's session does
	// not become his, and his LDAP session is still his.
	deleteKey()
	addKey("dillon", "dillons-own-key-1")
	if parent, err := sessionParent(c, keyLogin); !errors.Is(err, errAuthentication) {
		c.Errorf("the key's session after the key changed owner works as %q, %v; want errAuthentication", parent, err)
	}
	if parent, err := sessionParent(c, ldapLogin); parent != collisionDillonDN || err != nil {
		c.Errorf("the LDAP session after the key changed owner works as %q, %v; want %s", parent, err, collisionDillonDN)
	}
}
