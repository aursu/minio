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
	"strings"
	"sync"
)

// Parallel logins of one LDAP account from one address all go through:
// each waits for the result of the login in flight (login_max_waiting,
// login_max_wait) instead of being refused, as it was while the first
// login reserved the wait that would follow a failure.
func (s *TestSuiteIAM) TestLDAPParallelLogins(c *check) {
	const client, logins = "203.0.113.40", 8
	bodies := make([]string, logins)
	errs := make([]error, logins)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range logins {
		wg.Go(func() {
			<-start
			bodies[i], errs[i] = s.ldapLoginBody(client, "dillon", "dillon")
		})
	}
	close(start)
	wg.Wait()

	// The answer to a wrong password, and to a login refused by the limits.
	// dillon may have no policy at this point of the suite; a later refusal
	// for that is not this answer, and the password check passed.
	const failed = "LDAP authentication failed: user not found or invalid password"
	refused := 0
	for i := range logins {
		if errs[i] != nil {
			c.Fatalf("login %d: %v", i+1, errs[i])
		}
		if strings.Contains(bodies[i], failed) {
			refused++
			c.Logf("login %d refused: %s", i+1, bodies[i])
		}
	}
	if refused != 0 {
		c.Fatalf("%d of %d parallel logins with the right password refused", refused, logins)
	}
}
