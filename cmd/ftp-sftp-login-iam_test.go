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

	"github.com/minio/madmin-go/v3"
)

// TestIAMLoginNameCollision: with LDAP on, an access key named like an LDAP
// user takes neither the user's FTP and SFTP logins nor, through his
// logins, the key's login limits (fork note 210). Its name starts with
// TestIAM so that the IAM integration workflow, which has an LDAP server,
// runs it.
func TestIAMLoginNameCollision(t *testing.T) {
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
				suite.LoginNameCollisionWithLDAP(c)
			},
		)
	}
}

const (
	collisionDillonDN = "uid=dillon,ou=people,ou=swengg,dc=min,dc=io"
	collisionLizaDN   = "uid=liza,ou=people,ou=swengg,dc=min,dc=io"
	// The secret of liza's access key named "dillon".
	collisionKeySecret = "lizas-key-for-dillon"
)

// withCollidingKey gives dillon and liza (LDAP) a policy and liza an access
// key named "dillon"; it returns the cleanup.
func (s *TestSuiteIAM) withCollidingKey(c *check) func() {
	c.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()
	for _, dn := range []string{collisionDillonDN, collisionLizaDN} {
		if _, err := s.adm.AttachPolicyLDAP(ctx, madmin.PolicyAssociationReq{Policies: []string{"readonly"}, User: dn}); err != nil {
			c.Fatalf("Unable to attach a policy to %s: %v", dn, err)
		}
	}
	if _, err := s.adm.AddServiceAccount(ctx, madmin.AddServiceAccountReq{
		TargetUser: "liza", AccessKey: "dillon", SecretKey: collisionKeySecret,
	}); err != nil {
		c.Fatalf("Unable to add liza's access key named dillon: %v", err)
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
		defer cancel()
		if err := s.adm.DeleteServiceAccount(ctx, "dillon"); err != nil {
			c.Fatalf("Unable to delete the access key: %v", err)
		}
		for _, dn := range []string{collisionDillonDN, collisionLizaDN} {
			if _, err := s.adm.DetachPolicyLDAP(ctx, madmin.PolicyAssociationReq{Policies: []string{"readonly"}, User: dn}); err != nil {
				c.Fatalf("Unable to detach the policy from %s: %v", dn, err)
			}
		}
	}
}

// sftpLogin makes one SFTP password login and tells whose it is: the
// access key in the permissions, or "ldap" for an LDAP user, whose
// credentials come after the handshake (note 199).
func sftpLogin(login, ip, password string) (string, error) {
	perms, err := sshPasswordAuth(newSSHConnMockFrom(login, ip), []byte(password))
	if err != nil {
		return "", err
	}
	if _, ok := perms.ExtraData[sftpLDAPIdentityKey{}]; ok {
		return "ldap", nil
	}
	return perms.CriticalOptions["AccessKey"], nil
}

func (s *TestSuiteIAM) LoginNameCollisionWithLDAP(c *check) {
	defer s.setBuiltinLoginLimits(c, testLoginLimits)()
	defer s.withCollidingKey(c)()

	// dillon's LDAP password and the key's secret each find their account,
	// over FTP and over SFTP without a suffix.
	if ok, err := checkFTPPassword("dillon", "dillon", "203.0.113.40"); !ok || err != nil {
		c.Errorf("FTP dillon with his LDAP password: %v, %v; want accepted", ok, err)
	}
	if ok, err := checkFTPPassword("dillon", collisionKeySecret, "203.0.113.41"); !ok || err != nil {
		c.Errorf("FTP dillon with the key's secret: %v, %v; want accepted", ok, err)
	}
	if who, err := sftpLogin("dillon", "203.0.113.42", "dillon"); who != "ldap" || err != nil {
		c.Errorf("SFTP dillon with his LDAP password: %q, %v; want the LDAP user", who, err)
	}
	if who, err := sftpLogin("dillon", "203.0.113.43", collisionKeySecret); who != "dillon" || err != nil {
		c.Errorf("SFTP dillon with the key's secret: %q, %v; want the access key", who, err)
	}
	// "=ldap" is an LDAP login only (D53), "=svc" the built-in one.
	if who, err := sftpLogin("dillon=ldap", "203.0.113.44", collisionKeySecret); err == nil {
		c.Errorf("SFTP dillon=ldap with the key's secret: accepted as %q; want refused", who)
	}
	// Another address: the LDAP login limits (note 30) may hold dillon back
	// after the wrong password above.
	if who, err := sftpLogin("dillon=ldap", "203.0.113.49", "dillon"); who != "ldap" || err != nil {
		c.Errorf("SFTP dillon=ldap with his LDAP password: %q, %v; want the LDAP user", who, err)
	}
	if who, err := sftpLogin("dillon=svc", "203.0.113.45", collisionKeySecret); who != "dillon" || err != nil {
		c.Errorf("SFTP dillon=svc with the key's secret: %q, %v; want the access key", who, err)
	}

	// dillon's own logins do not count against liza's key: after more of
	// them than login_max_failures, the key still logs in from there.
	const shared = "203.0.113.46"
	for i := 1; i <= 4; i++ {
		if ok, _ := checkFTPPassword("dillon", "dillon", shared); !ok {
			c.Errorf("FTP dillon with his LDAP password, login %d: refused", i)
		}
		if who, _ := sftpLogin("dillon", shared, "dillon"); who != "ldap" {
			c.Errorf("SFTP dillon with his LDAP password, login %d: %q", i, who)
		}
	}
	if ok, _ := checkFTPPassword("dillon", collisionKeySecret, shared); !ok {
		c.Error("FTP with the key's secret after dillon's own logins: refused; want accepted")
	}
	if who, _ := sftpLogin("dillon", shared, collisionKeySecret); who != "dillon" {
		c.Errorf("SFTP with the key's secret after dillon's own logins: %q; want the access key", who)
	}

	// A password that is neither still counts against the key, once per
	// login: three lock it out at that address, not elsewhere.
	const guesser = "203.0.113.47"
	for i := 1; i <= 3; i++ {
		if ok, _ := checkFTPPassword("dillon", "wrong-password", guesser); ok {
			c.Fatalf("FTP wrong password %d accepted", i)
		}
	}
	if ok, _ := checkFTPPassword("dillon", collisionKeySecret, guesser); ok {
		c.Error("FTP with the key's secret after three wrong passwords: accepted; want the lockout")
	}
	if ok, _ := checkFTPPassword("dillon", collisionKeySecret, "203.0.113.48"); !ok {
		c.Error("FTP with the key's secret from another address: refused; want accepted")
	}
}
