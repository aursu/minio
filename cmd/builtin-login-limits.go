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
	"fmt"
	"sync"

	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/config/identity/builtin"
	"github.com/minio/minio/internal/logger"
	"github.com/minio/minio/internal/loginlimit"
)

// builtinLoginLimiter holds the limiter of password guessing against the
// built-in accounts (IAM users, service accounts, the root user) on SFTP
// and FTP. The identity_builtin subsystem sets its limits, at startup and
// whenever it changes.
type builtinLoginLimiter struct {
	mu      sync.RWMutex
	limits  loginlimit.Limits
	limiter *loginlimit.Limiter
	// publish shares the limiter's results with the other servers of a
	// cluster; nil on a single server.
	publish func(loginlimit.Event)
	// logOverflow reports a full table of the limiter.
	logOverflow func(error)
}

// globalBuiltinLoginLimiter starts with the defaults, so that no login is
// unlimited before the configuration is applied.
var globalBuiltinLoginLimiter = newBuiltinLoginLimiter()

func newBuiltinLoginLimiter() *builtinLoginLimiter {
	// The defaults always parse; loginlimit's TestParseDefaults checks them.
	limits, _ := loginlimit.Parse(builtin.DefaultKVS.Get)
	return &builtinLoginLimiter{limits: limits, limiter: loginlimit.New(limits)}
}

// set applies limits. Changed limits start afresh, as a change of
// identity_ldap does; the same limits keep the state, so that applying an
// unchanged configuration again does not forget the failures.
func (b *builtinLoginLimiter) set(limits loginlimit.Limits) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if limits == b.limits {
		return
	}
	b.limits, b.limiter = limits, loginlimit.New(limits)
	if b.publish != nil {
		b.limiter.SetPublisher(b.publish)
	}
	b.limiter.SetOverflowLogger(b.logOverflow)
}

// setOverflowLogger makes the limiter in force, and every one that
// replaces it, report a full table through log.
func (b *builtinLoginLimiter) setOverflowLogger(log func(error)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.logOverflow = log
	b.limiter.SetOverflowLogger(log)
}

// setPublisher makes the limiter in force, and every one that replaces it,
// share its results through publish.
func (b *builtinLoginLimiter) setPublisher(publish func(loginlimit.Event)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.publish = publish
	b.limiter.SetPublisher(publish)
}

// current returns the limits in force.
func (b *builtinLoginLimiter) current() loginlimit.Limits {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.limits
}

// get returns the limiter in force.
func (b *builtinLoginLimiter) get() *loginlimit.Limiter {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.limiter
}

// checkBuiltinSecret checks a password against the secret key of a built-in
// account, under the identity_builtin login limits. The account counts by
// its access key; clientAddr is the connection peer. Only a known account
// gets here, so an unknown one keeps no state. protocol ("SFTP" or "FTP")
// names the server in the log.
//
// The comparison runs inside Limiter.Check, under the limiter's lock: the
// parallel logins of one client (rclone, lftp, sshfs open several
// connections at once) are then never refused only because another of them
// is being checked.
//
// A refused attempt fails like a wrong password: a distinct answer would
// tell that the account exists, since only existing accounts are locked
// out. The start of a lockout is logged once on each server where it
// starts (cmd/login-limit-share.go for the failures of other servers);
// refusals are not logged.
func checkBuiltinSecret(ctx context.Context, protocol string, cred auth.Credentials, password []byte, clientAddr string) bool {
	ok, lockout := globalBuiltinLoginLimiter.get().Check(cred.AccessKey, clientAddr, func() bool {
		return subtle.ConstantTimeCompare([]byte(cred.SecretKey), password) == 1
	})
	if lockout != "" {
		authNLogIf(ctx, fmt.Errorf("%s login limits: %s", protocol, lockout), logger.WarningKind)
	}
	return ok
}
