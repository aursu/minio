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
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/minio/madmin-go/v3"
	cr "github.com/minio/minio-go/v7/pkg/credentials"
	xldap "github.com/minio/minio/internal/config/identity/ldap"
	"golang.org/x/crypto/ssh"
)

// TestIAMBuiltinLoginLimits tests the identity_builtin login limits over
// SFTP and FTP, without and with LDAP. Its name starts with TestIAM so that
// the IAM integration workflow, which has an LDAP server, runs it.
func TestIAMBuiltinLoginLimits(t *testing.T) {
	for i, testCase := range iamTestSuites {
		t.Run(
			fmt.Sprintf("Test: %d, ServerType: %s", i+1, testCase.ServerTypeDescription),
			func(t *testing.T) {
				c := &check{t, testCase.serverType}
				suite := testCase

				suite.SetUpSuite(c)
				defer suite.TearDownSuite(c) // also when a test skips or fails

				suite.SFTPBuiltinLoginLimits(c)
				suite.FTPBuiltinLoginLimits(c)
				suite.SFTPRootAndPlainUserLoginLimits(c)
				suite.BuiltinLoginLimitsInvalidValue(c)
				suite.FTPRefusesTemporaryCredentials(c)

				ldapServer := os.Getenv(EnvTestLDAPServer)
				if ldapServer == "" {
					c.Skipf("Skipping LDAP test as no LDAP server is provided via %s", EnvTestLDAPServer)
				}
				suite.SetUpLDAP(c, ldapServer)

				suite.SFTPServiceAccountLoginLimitsWithLDAP(c)
				suite.FTPServiceAccountLoginLimitsWithLDAP(c)
				suite.SFTPServiceAccountLDAPSuffixLoginLimits(c)
				suite.FTPLDAPUserLogin(c)
			},
		)
	}
}

// The addresses of a guesser and of another client.
const attackerAddr, otherAddr = "203.0.113.20", "203.0.113.21"

// testLoginLimits are the limits of these tests: three failures in a row
// lock out, without waits between them.
const testLoginLimits = "login_backoff=0s login_max_failures=3 login_lockout=1h"

// setBuiltinLoginLimits sets identity_builtin through the admin API. The
// subsystem is dynamic, so no restart follows: the tests also prove that
// the new limits apply at once. It returns a function that resets the
// subsystem (mc admin config reset), and checks that the defaults apply.
func (s *TestSuiteIAM) setBuiltinLoginLimits(c *check, kvs string) (reset func()) {
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()
	if _, err := s.adm.SetConfigKV(ctx, "identity_builtin "+kvs); err != nil {
		c.Fatalf("unable to set the login limits: %v", err)
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
		defer cancel()
		if _, err := s.adm.DelConfigKV(ctx, "identity_builtin"); err != nil {
			c.Fatalf("unable to reset the login limits: %v", err)
		}
		if got, want := globalBuiltinLoginLimiter.current(), newBuiltinLoginLimiter().limits; got != want {
			c.Fatalf("after the reset the limits are %+v, want the defaults %+v", got, want)
		}
	}
}

// newBuiltinUser adds a built-in user with the readwrite policy.
func (s *TestSuiteIAM) newBuiltinUser(c *check) (accessKey, secretKey string) {
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()
	accessKey, secretKey = mustGenerateCredentials(c)
	if err := s.adm.SetUser(ctx, accessKey, secretKey, madmin.AccountEnabled); err != nil {
		c.Fatalf("Unable to set user: %v", err)
	}
	req := madmin.PolicyAssociationReq{Policies: []string{"readwrite"}, User: accessKey}
	if _, err := s.adm.AttachPolicy(ctx, req); err != nil {
		c.Fatalf("Unable to attach policy: %v", err)
	}
	return accessKey, secretKey
}

// newLDAPServiceAccount adds a service account of the LDAP user dillon.
func (s *TestSuiteIAM) newLDAPServiceAccount(c *check) (accessKey, secretKey string) {
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()
	accessKey, secretKey = mustGenerateCredentials(c)
	if _, err := s.adm.AddServiceAccount(ctx, madmin.AddServiceAccountReq{
		TargetUser: "dillon", // the LDAP username; the server looks up its DN
		AccessKey:  accessKey,
		SecretKey:  secretKey,
	}); err != nil {
		c.Fatalf("Unable to add a service account: %v", err)
	}
	return accessKey, secretKey
}

// testPublicKey returns a new public key that no trusted CA signed.
func testPublicKey(c *check) ssh.PublicKey {
	c.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		c.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		c.Fatal(err)
	}
	return key
}

// sftpPassword makes one SFTP password login of user from ip.
func sftpPassword(user, ip, password string) error {
	_, err := sshPasswordAuth(newSSHConnMockFrom(user, ip), []byte(password))
	return err
}

// ftpPassword makes one FTP password login of user from ip.
func ftpPassword(c *check, user, ip, password string) bool {
	c.Helper()
	ok, err := checkFTPPassword(user, password, ip)
	if err != nil {
		c.Fatalf("FTP login of %s: %v", user, err)
	}
	return ok
}

// After login_max_failures wrong SFTP passwords from one address, a built-in
// account is refused there even with the right password, with the answer
// of a wrong password; another address is not affected. Public keys that
// no trusted CA signed do not count.
func (s *TestSuiteIAM) SFTPBuiltinLoginLimits(c *check) {
	defer s.setBuiltinLoginLimits(c, testLoginLimits)()

	user, secret := s.newBuiltinUser(c)
	for i := 1; i <= 3; i++ {
		if err := sftpPassword(user+"=svc", attackerAddr, "wrong-password"); !errors.Is(err, errAuthentication) {
			c.Fatalf("wrong password %d: %v", i, err)
		}
	}
	if err := sftpPassword(user+"=svc", attackerAddr, secret); !errors.Is(err, errAuthentication) {
		c.Fatalf("right password during the lockout was not refused alike: %v", err)
	}
	if err := sftpPassword(user+"=svc", otherAddr, secret); err != nil {
		c.Fatalf("right password from another address was refused: %v", err)
	}

	// Clients offer their keys before a password: more key attempts than
	// login_max_failures leave the password login open.
	user, secret = s.newBuiltinUser(c)
	key := testPublicKey(c)
	for i := 1; i <= 5; i++ {
		if _, err := sshPubKeyAuth(newSSHConnMockFrom(user+"=svc", attackerAddr), key); err == nil {
			c.Fatalf("public key %d accepted without a trusted CA", i)
		}
	}
	if err := sftpPassword(user+"=svc", attackerAddr, secret); err != nil {
		c.Fatalf("right password after public key attempts was refused: %v", err)
	}
}

// The same over FTP with LDAP off: a built-in user.
func (s *TestSuiteIAM) FTPBuiltinLoginLimits(c *check) {
	defer s.setBuiltinLoginLimits(c, testLoginLimits)()

	user, secret := s.newBuiltinUser(c)
	for i := 1; i <= 3; i++ {
		if ftpPassword(c, user, attackerAddr, "wrong-password") {
			c.Fatalf("wrong password %d accepted", i)
		}
	}
	if ftpPassword(c, user, attackerAddr, secret) {
		c.Fatal("right password during the lockout was accepted")
	}
	if !ftpPassword(c, user, otherAddr, secret) {
		c.Fatal("right password from another address was refused")
	}
}

// With LDAP on, an SFTP login without a suffix checks a service account's
// secret on the LDAP path first; a refusal there must not be checked again
// on the internal path, or one wrong password would count twice.
func (s *TestSuiteIAM) SFTPServiceAccountLoginLimitsWithLDAP(c *check) {
	defer s.setBuiltinLoginLimits(c, testLoginLimits)()

	accessKey, secretKey := s.newLDAPServiceAccount(c)
	// Public keys, offered first by clients, pass the LDAP path and fall
	// back to the internal one: they count nowhere.
	key := testPublicKey(c)
	for i := 1; i <= 5; i++ {
		if _, err := sshPubKeyAuth(newSSHConnMockFrom(accessKey, attackerAddr), key); err == nil {
			c.Fatalf("public key %d accepted without a trusted CA", i)
		}
	}
	for i := 1; i <= 2; i++ {
		if err := sftpPassword(accessKey, attackerAddr, "wrong-password"); !errors.Is(err, errAuthentication) {
			c.Fatalf("wrong password %d: %v", i, err)
		}
	}
	// Two failures of three: counted twice, or with the public keys, they
	// would lock the account out.
	if err := sftpPassword(accessKey, attackerAddr, secretKey); err != nil {
		c.Fatalf("right password after two failures was refused: %v", err)
	}
}

// With LDAP on, FTP checks a service account's secret under the limits.
func (s *TestSuiteIAM) FTPServiceAccountLoginLimitsWithLDAP(c *check) {
	defer s.setBuiltinLoginLimits(c, testLoginLimits)()

	accessKey, secretKey := s.newLDAPServiceAccount(c)
	for i := 1; i <= 3; i++ {
		if ftpPassword(c, accessKey, attackerAddr, "wrong-password") {
			c.Fatalf("wrong password %d accepted", i)
		}
	}
	if ftpPassword(c, accessKey, attackerAddr, secretKey) {
		c.Fatal("right password during the lockout was accepted")
	}
	if !ftpPassword(c, accessKey, otherAddr, secretKey) {
		c.Fatal("right password from another address was refused")
	}
}

// lockedOut makes three wrong SFTP passwords of login from attackerAddr and
// checks that the right one is then refused there with exactly
// errAuthentication, the answer to a wrong password, and accepted from
// otherAddr.
func lockedOut(c *check, login, secret string) {
	c.Helper()
	for i := 1; i <= 3; i++ {
		if err := sftpPassword(login, attackerAddr, "wrong-password"); err != errAuthentication {
			c.Fatalf("%s: wrong password %d: %v, want exactly errAuthentication", login, i, err)
		}
	}
	if err := sftpPassword(login, attackerAddr, secret); err != errAuthentication {
		c.Fatalf("%s: right password during the lockout: %v, want exactly errAuthentication", login, err)
	}
	if err := sftpPassword(login, otherAddr, secret); err != nil {
		c.Fatalf("%s: right password from another address was refused: %v", login, err)
	}
}

// The root user and a built-in user without the =svc suffix are limited
// too (LDAP off): root comes through CheckKey's own branch, the plain user
// through the internal path without the suffix.
func (s *TestSuiteIAM) SFTPRootAndPlainUserLoginLimits(c *check) {
	defer s.setBuiltinLoginLimits(c, testLoginLimits)()

	lockedOut(c, s.accessKey, s.secretKey)
	user, secret := s.newBuiltinUser(c)
	lockedOut(c, user, secret)
}

// user=ldap is an LDAP login only (D53, fork note 210): a service account's
// access key and secret with the suffix are refused, and those attempts,
// failed LDAP logins, do not count against the key, which still logs in
// with =svc from the same address.
func (s *TestSuiteIAM) SFTPServiceAccountLDAPSuffixLoginLimits(c *check) {
	defer s.setBuiltinLoginLimits(c, testLoginLimits)()

	accessKey, secretKey := s.newLDAPServiceAccount(c)
	for i := 1; i <= 4; i++ {
		if err := sftpPassword(accessKey+"=ldap", attackerAddr, secretKey); err == nil {
			c.Fatalf("%s=ldap with the key's secret, login %d: accepted", accessKey, i)
		}
	}
	if err := sftpPassword(accessKey+"=svc", attackerAddr, secretKey); err != nil {
		c.Fatalf("%s=svc with the key's secret after the =ldap logins: %v", accessKey, err)
	}
}

// An invalid identity_builtin value is refused by mc admin config set, and
// the limits in force stay as they were.
func (s *TestSuiteIAM) BuiltinLoginLimitsInvalidValue(c *check) {
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()
	before := globalBuiltinLoginLimiter.current()
	for _, kvs := range []string{
		"login_max_failures=abc",
		"login_backoff=soon",
		"login_backoff_factor=NaN",
		"login_max_failure=3", // not a key
	} {
		if _, err := s.adm.SetConfigKV(ctx, "identity_builtin "+kvs); err == nil {
			c.Fatalf("identity_builtin %s was accepted", kvs)
		}
		if got := globalBuiltinLoginLimiter.current(); got != before {
			c.Fatalf("after identity_builtin %s the limits are %+v, want %+v", kvs, got, before)
		}
		stored, err := s.adm.GetConfigKV(ctx, "identity_builtin")
		if err != nil {
			c.Fatalf("Unable to get identity_builtin: %v", err)
		}
		if strings.Contains(string(stored), kvs) {
			c.Fatalf("identity_builtin %s was stored: %s", kvs, stored)
		}
	}
}

// An LDAP user logs in over FTP with the right password and is refused
// with a wrong one.
func (s *TestSuiteIAM) FTPLDAPUserLogin(c *check) {
	const client = "203.0.113.30" // not shared with the other tests
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()
	policyReq := madmin.PolicyAssociationReq{
		Policies: []string{"readonly"},
		User:     "uid=dillon,ou=people,ou=swengg,dc=min,dc=io",
	}
	if _, err := s.adm.AttachPolicyLDAP(ctx, policyReq); err != nil {
		c.Fatalf("Unable to attach a policy to dillon: %v", err)
	}
	defer func() {
		if _, err := s.adm.DetachPolicyLDAP(ctx, policyReq); err != nil {
			c.Fatalf("Unable to detach the policy from dillon: %v", err)
		}
	}()

	if ok, err := checkFTPPassword("dillon", "dillon", client); !ok || err != nil {
		c.Fatalf("LDAP user over FTP with the right password: %v, %v", ok, err)
	}
	ok, err := checkFTPPassword("dillon", "wrong-password", client)
	if ok || !errors.Is(err, xldap.ErrLoginFailed) {
		c.Fatalf("LDAP user over FTP with a wrong password: %v, %v; want the LDAP login failure", ok, err)
	}
}

// Temporary (STS) credentials of a built-in user cannot log in over FTP,
// as over SFTP: they are refused before the secret is compared.
func (s *TestSuiteIAM) FTPRefusesTemporaryCredentials(c *check) {
	const client = "203.0.113.31" // not shared with the other tests
	user, secret := s.newBuiltinUser(c)
	assumeRole := cr.STSAssumeRole{
		Client:      s.TestSuiteCommon.client,
		STSEndpoint: s.endPoint,
		Options:     cr.STSAssumeRoleOptions{AccessKey: user, SecretKey: secret},
	}
	value, err := assumeRole.Retrieve()
	if err != nil {
		c.Fatalf("Unable to get STS credentials: %v", err)
	}

	if err := sftpPassword(value.AccessKeyID, client, value.SecretAccessKey); !errors.Is(err, errAuthentication) {
		c.Fatalf("SFTP with temporary credentials: %v, want errAuthentication", err)
	}
	if ok, err := checkFTPPassword(value.AccessKeyID, value.SecretAccessKey, client); ok || err != nil {
		c.Fatalf("FTP with temporary credentials: %v, %v; want refused", ok, err)
	}
}
