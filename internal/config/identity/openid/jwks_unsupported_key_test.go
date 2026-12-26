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

package openid

import (
	"testing"
	"time"

	"github.com/minio/minio/internal/arn"
)

// A JWKS may hold keys of types the server does not verify with; they are
// left out instead of refusing the set (fork note 260).

// unsupportedJWKs are keys a provider may publish for other clients: an
// ML-DSA-65 key (RFC 9964, "AKP"), an EC key on secp256k1 and an X25519
// encryption key.
var unsupportedJWKs = map[string]map[string]string{
	"akp":    {"kty": "AKP", "kid": "akp", "alg": "ML-DSA-65", "use": "sig", "pub": "AAAA"},
	"k256":   {"kty": "EC", "kid": "k256", "crv": "secp256k1", "x": "AA", "y": "AA"},
	"x25519": {"kty": "OKP", "kid": "x25519", "crv": "X25519", "use": "enc", "x": "AA"},
}

func TestJWKSUnsupportedKeysIgnored(t *testing.T) {
	// At start: rotConfig fails the test if the first fetch is refused.
	idp := newRotIDP(t, "akp", "k1", "k256", "x25519")
	cfg := rotConfig(t, map[arn.ARN]*rotIDP{DummyRoleARN: idp})
	if err := login(t, cfg, DummyRoleARN, idp.token("k1", "k1", time.Hour)); err != nil {
		t.Fatalf("k1 rejected beside unsupported keys: %v", err)
	}
	for kid := range unsupportedJWKs {
		if cfg.pubKeys.get(DummyRoleARN, kid) != nil {
			t.Fatalf("unsupported key %s kept", kid)
		}
	}

	// On a refresh: the provider rotates to k2 and adds an unsupported key.
	idp.publish("k2", "akp")
	if err := login(t, cfg, DummyRoleARN, idp.token("k2", "k2", time.Hour)); err != nil {
		t.Fatalf("k2 rejected after a rotation beside an unsupported key: %v", err)
	}
	if err := login(t, cfg, DummyRoleARN, idp.token("k1", "k1", time.Hour)); err == nil {
		t.Fatal("retired key k1 still accepted")
	}
}

func TestJWKSOnlyUnsupportedKeysKeepsLastGoodSet(t *testing.T) {
	idp := newRotIDP(t, "k2")
	cfg := rotConfig(t, map[arn.ARN]*rotIDP{DummyRoleARN: idp})
	idp.publish("akp", "x25519")
	if err := login(t, cfg, DummyRoleARN, idp.token("kx", "k3", time.Hour)); err == nil {
		t.Fatal("unknown kid accepted")
	}
	if err := login(t, cfg, DummyRoleARN, idp.token("k2", "k2", time.Hour)); err != nil {
		t.Fatalf("last good set lost to a JWKS of unsupported keys only: %v", err)
	}
}

func TestJWKSMalformedSupportedKeyStillRefused(t *testing.T) {
	idp := newRotIDP(t, "k2")
	cfg := rotConfig(t, map[arn.ARN]*rotIDP{DummyRoleARN: idp})
	idp.publish("k3", "akp", "bad")
	if err := login(t, cfg, DummyRoleARN, idp.token("k3", "k3", time.Hour)); err == nil {
		t.Fatal("a key from a JWKS with a malformed RSA key was added")
	}
	if err := login(t, cfg, DummyRoleARN, idp.token("k2", "k2", time.Hour)); err != nil {
		t.Fatalf("last good set lost: %v", err)
	}
}
