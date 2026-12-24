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
	"crypto/subtle"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/logger"
	xldap "github.com/minio/pkg/v3/ldap"
)

// loginDirectory is the part of the LDAP configuration the FTP and SFTP
// logins use; tests replace it (fork note 210).
type loginDirectory interface {
	Enabled() bool
	Bind(username, password, clientAddr string) (*xldap.DNSearchResult, []string, error)
	LookupUserDN(username string) (*xldap.DNSearchResult, []string, error)
	GetExpiryDuration(dsecs string) (time.Duration, error)
}

// loginLDAP returns the LDAP configuration in force; the IAM system
// replaces it on a configuration change.
var loginLDAP = func() loginDirectory { return &globalIAMSys.LDAPConfig }

// passwordLoginLDAP decides an FTP or SFTP password login named user, with
// LDAP on, between the service account with that access key and the LDAP
// user with that name, which any user can make collide by creating an
// access key for himself (fork note 210):
//   - the password is the service account's secret: the service account,
//     if the login limits allow it (note 82); if they do not, the login
//     is refused after the same LDAP bind a wrong secret runs, so that its
//     time does not tell the secret is right (note 241);
//   - otherwise the LDAP bind decides; the service account's limits count
//     a failure only when the bind fails too, so an LDAP user's logins do
//     not slow down or lock another user's key, and a key in lockout does
//     not lock the LDAP user out.
//
// It returns the service account's credentials, or the LDAP lookup result
// and groups. errSFTPServiceAccountRefused means a service account had the
// name and neither check passed.
func passwordLoginLDAP(ctx context.Context, protocol, user string, pass []byte, clientAddr string) (*auth.Credentials, *xldap.DNSearchResult, []string, error) {
	sa, _, err := globalIAMSys.getServiceAccount(ctx, user)
	if err != nil && !errors.Is(err, errNoSuchServiceAccount) {
		return nil, nil, nil, err
	}
	hasServiceAccount := err == nil
	if hasServiceAccount && subtle.ConstantTimeCompare([]byte(sa.Credentials.SecretKey), pass) == 1 {
		if !checkBuiltinSecret(ctx, protocol, sa.Credentials, pass, clientAddr) {
			// The bind's result does not matter: the name is the
			// service account's, whose limits refused it.
			if _, _, err := loginLDAP().Bind(user, string(pass), clientAddr); err != nil {
				logLDAPLoginFailure(ctx, err)
			}
			return nil, nil, nil, errSFTPServiceAccountRefused
		}
		return &sa.Credentials, nil, nil, nil
	}
	lookup, groups, err := loginLDAP().Bind(user, string(pass), clientAddr)
	if err == nil {
		return nil, lookup, groups, nil
	}
	logLDAPLoginFailure(ctx, err)
	if hasServiceAccount {
		builtinLoginFailed(ctx, protocol, sa.Credentials.AccessKey, clientAddr)
		return nil, nil, nil, errSFTPServiceAccountRefused
	}
	return nil, nil, nil, err
}

// builtinLoginFailed counts a failed login of a built-in account in the
// login limits (note 82), as checkBuiltinSecret does for a wrong secret.
func builtinLoginFailed(ctx context.Context, protocol, accessKey, clientAddr string) {
	_, lockout := globalBuiltinLoginLimiter.get().Check(accessKey, clientAddr, func() bool { return false })
	if lockout != "" {
		authNLogIf(ctx, fmt.Errorf("%s login limits: %s", protocol, lockout), logger.WarningKind)
	}
}

// ftpLoginKey is the ftp.Session.Data key of the identity the FTP login
// proved (fork note 210).
const ftpLoginKey = "aursu.ftpLogin"

// ftpLogin is the identity an FTP login proved. The session's operations
// run as it, checked again each time, never as whatever the login name
// means later: an access key with that name may appear, or be deleted and
// created again by another user.
type ftpLogin struct {
	// An access key: a built-in user, or a service account of parent.
	accessKey      string
	serviceAccount bool
	parent         string
	// An LDAP user, by the DN the login bound as.
	ldapDN string
	// The temporary credentials an LDAP user's session made (note 258).
	sts *ftpSessionSTS
}

// ftpSessionSTS holds the temporary credentials an LDAP user's FTP session
// made, and the directory lookup they were made from, so that the session
// does not make new ones (and a site replication message) for every
// command (note 258). A nil *ftpSessionSTS keeps nothing.
type ftpSessionSTS struct {
	mu         sync.Mutex
	accessKey  string
	creds      *credentials.Credentials
	renewAfter time.Time
	actualDN   string
	groups     []string
	attributes map[string][]string
}

// reuse returns the kept credentials if the directory lookup is the one
// they were made from, they are not yet halfway to their expiry, and the
// server still knows them; nil otherwise.
func (s *ftpSessionSTS) reuse(ctx context.Context, lookup *xldap.DNSearchResult, groups []string) *credentials.Credentials {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.creds == nil || !UTCNow().Before(s.renewAfter) || lookup.ActualDN != s.actualDN ||
		!slices.Equal(groups, s.groups) || !maps.EqualFunc(lookup.Attributes, s.attributes, slices.Equal[[]string]) {
		return nil
	}
	if _, ok := globalIAMSys.GetUser(ctx, s.accessKey); !ok {
		return nil
	}
	return s.creds
}

// keep stores new credentials and the lookup they were made from.
func (s *ftpSessionSTS) keep(accessKey string, creds *credentials.Credentials, renewAfter time.Time, lookup *xldap.DNSearchResult, groups []string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accessKey, s.creds, s.renewAfter = accessKey, creds, renewAfter
	s.actualDN, s.groups, s.attributes = lookup.ActualDN, slices.Clone(groups), maps.Clone(lookup.Attributes)
}

// loginFromCredentials is the identity of a login with an access key.
func loginFromCredentials(cred auth.Credentials) ftpLogin {
	return ftpLogin{accessKey: cred.AccessKey, serviceAccount: cred.IsServiceAccount(), parent: cred.ParentUser}
}

// current returns the access key's credentials if it is still the account
// the login proved.
func (l ftpLogin) current(ctx context.Context) (auth.Credentials, error) {
	ui, ok := globalIAMSys.GetUser(ctx, l.accessKey)
	if !ok {
		return auth.Credentials{}, errNoSuchUser
	}
	cred := ui.Credentials
	if cred.IsTemp() || cred.IsServiceAccount() != l.serviceAccount || cred.ParentUser != l.parent {
		return auth.Credentials{}, errAuthentication
	}
	return cred, nil
}
