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

	"github.com/minio/madmin-go/v3"
	"golang.org/x/crypto/ssh"
)

// setBuiltinLoginLimits sets identity_builtin through the admin API. The
// subsystem is dynamic, so no restart follows: the test also proves that
// the new limits apply at once. It returns a function that restores the
// defaults.
func (s *TestSuiteIAM) setBuiltinLoginLimits(c *check, kvs string) (restore func()) {
	set := func(kvs string) {
		ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
		defer cancel()
		if _, err := s.adm.SetConfigKV(ctx, "identity_builtin "+kvs); err != nil {
			c.Fatalf("unable to set the login limits: %v", err)
		}
	}
	set(kvs)
	return func() { set("login_backoff=1s login_max_failures=10 login_lockout=15m") }
}

// sftpPassword makes one password login of user from ip.
func sftpPassword(user, ip, password string) error {
	_, err := sshPasswordAuth(newSSHConnMockFrom(user, ip), []byte(password))
	return err
}

// After login_max_failures wrong passwords from one address, a built-in
// account is refused there even with the right password, with the answer
// of a wrong password; another address is not affected. Public keys that
// no trusted CA signed do not count.
func (s *TestSuiteIAM) SFTPBuiltinLoginLimits(c *check) {
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()
	defer s.setBuiltinLoginLimits(c, "login_backoff=0s login_max_failures=3 login_lockout=1h")()

	newUser := func() (accessKey, secretKey string) {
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
	const attacker, other = "203.0.113.20", "203.0.113.21"

	user, secret := newUser()
	for i := 1; i <= 3; i++ {
		if err := sftpPassword(user+"=svc", attacker, "wrong-password"); !errors.Is(err, errAuthentication) {
			c.Fatalf("wrong password %d: %v", i, err)
		}
	}
	if err := sftpPassword(user+"=svc", attacker, secret); !errors.Is(err, errAuthentication) {
		c.Fatalf("right password during the lockout was not refused alike: %v", err)
	}
	if err := sftpPassword(user+"=svc", other, secret); err != nil {
		c.Fatalf("right password from another address was refused: %v", err)
	}

	// Clients offer their keys before a password: more key attempts than
	// login_max_failures leave the password login open.
	user, secret = newUser()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		c.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		c.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		if _, err := sshPubKeyAuth(newSSHConnMockFrom(user+"=svc", attacker), key); err == nil {
			c.Fatalf("public key %d accepted without a trusted CA", i)
		}
	}
	if err := sftpPassword(user+"=svc", attacker, secret); err != nil {
		c.Fatalf("right password after public key attempts was refused: %v", err)
	}
}

// With LDAP on, a login without a suffix checks a service account's secret
// on the LDAP path first; a refusal there must not be checked again on the
// internal path, or one wrong password would count twice.
func (s *TestSuiteIAM) SFTPServiceAccountLoginLimitsWithLDAP(c *check) {
	ctx, cancel := context.WithTimeout(context.Background(), testDefaultTimeout)
	defer cancel()
	defer s.setBuiltinLoginLimits(c, "login_backoff=0s login_max_failures=3 login_lockout=1h")()

	accessKey, secretKey := mustGenerateCredentials(c)
	if _, err := s.adm.AddServiceAccount(ctx, madmin.AddServiceAccountReq{
		TargetUser: "dillon", // the LDAP username; the server looks up its DN
		AccessKey:  accessKey,
		SecretKey:  secretKey,
	}); err != nil {
		c.Fatalf("Unable to add a service account: %v", err)
	}
	const attacker = "203.0.113.30"

	for i := 1; i <= 2; i++ {
		if err := sftpPassword(accessKey, attacker, "wrong-password"); !errors.Is(err, errAuthentication) {
			c.Fatalf("wrong password %d: %v", i, err)
		}
	}
	// Two failures of three: counted twice, they would be four.
	if err := sftpPassword(accessKey, attacker, secretKey); err != nil {
		c.Fatalf("right password after two failures was refused: %v", err)
	}
}
