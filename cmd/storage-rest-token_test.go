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
	"testing"
	"time"

	jwtgo "github.com/golang-jwt/jwt/v4"
	"github.com/minio/minio/internal/auth"
)

// TestValidateStorageRequestToken checks that only a node token opens the
// internode RPC: an STS session token is signed with the same root secret,
// and its "sub" can equal the root access key (fork note 182).
func TestValidateStorageRequestToken(t *testing.T) {
	saved := globalActiveCred
	t.Cleanup(func() { globalActiveCred = saved })
	globalActiveCred = auth.Credentials{AccessKey: "rootadmin", SecretKey: "rootsecret-token-test"}
	root := globalActiveCred

	node, err := authenticateNode(root.AccessKey, root.SecretKey)
	if err != nil {
		t.Fatal(err)
	}
	foreignNode, err := authenticateNode(root.AccessKey, "another-secret-key")
	if err != nil {
		t.Fatal(err)
	}
	// A WebIdentity, certificate or custom-token STS session: "sub" comes
	// from the IdP, the certificate's CN or the plugin's user name.
	stsSub, err := auth.GetNewCredentialsWithMetadata(map[string]any{
		"sub": root.AccessKey,
		"exp": time.Now().Add(time.Hour).Unix(),
	}, root.SecretKey)
	if err != nil {
		t.Fatal(err)
	}
	onlySub, err := jwtgo.NewWithClaims(jwtgo.SigningMethodHS512, jwtgo.MapClaims{
		"sub": root.AccessKey,
		"exp": time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte(root.SecretKey))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name  string
		token string
		ok    bool
	}{
		{"node token", node, true},
		{"node token of another deployment", foreignNode, false},
		{"STS session token with sub = root access key", stsSub.SessionToken, false},
		{"token with only sub = root access key", onlySub, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateStorageRequestToken(tc.token)
			if tc.ok && err != nil {
				t.Fatalf("refused: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("accepted")
			}
		})
	}
}
