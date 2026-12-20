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
	"testing"
	"time"
)

// revoke-tokens revokes the parent's sessions that are on disk only, as
// after a restart of the node, as well as those in its cache (fork note 198).
func TestSTSRevokeUncachedSession(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	e := &ipEnv{s: suite, c: c, t: t}
	e.user(ctx, "revokeuser", "revokeuser-secret-123", "readwrite", "")
	var keys []string
	for range 2 {
		code, body, cr, ok := e.assumeRole("revokeuser", "revokeuser-secret-123", nil)
		if !ok {
			t.Fatalf("assume role: %d %s", code, body)
		}
		keys = append(keys, cr.ak)
	}
	// The first is on disk only, as after a restart; the second is cached.
	cache := globalIAMSys.store.lock()
	delete(cache.iamSTSAccountsMap, keys[0])
	globalIAMSys.store.unlock()

	if err := globalIAMSys.RevokeTokens(ctx, "revokeuser", ""); err != nil {
		t.Fatalf("RevokeTokens: %v", err)
	}
	for i, key := range keys {
		if _, valid, err := globalIAMSys.CheckKey(ctx, key); valid {
			t.Errorf("session %d (%s) is valid after revoke-tokens (CheckKey error %v)", i, []string{"on disk only", "cached"}[i], err)
		}
	}
}
