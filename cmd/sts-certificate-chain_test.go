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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/xml"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

// AssumeRoleWithCertificate maps the policy of the certificate whose key the
// TLS handshake proved, the first of the chain, and leaves the connection's
// chain as it is (fork note 207).
func TestAssumeRoleWithCertificateChain(t *testing.T) {
	ctx := t.Context()
	bed, err := prepareAdminErasureTestBed(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer bed.TearDown()

	serial := int64(0)
	issue := func(cn string, isCA bool, parent *x509.Certificate, signer *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
		t.Helper()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		serial++
		tmpl := &x509.Certificate{
			SerialNumber:          big.NewInt(serial),
			Subject:               pkix.Name{CommonName: cn},
			NotBefore:             time.Now().Add(-time.Hour),
			NotAfter:              time.Now().Add(time.Hour),
			BasicConstraintsValid: true,
			IsCA:                  isCA,
		}
		if isCA {
			tmpl.KeyUsage = x509.KeyUsageCertSign
		} else {
			tmpl.KeyUsage = x509.KeyUsageDigitalSignature
			tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		}
		if parent == nil {
			parent, signer = tmpl, key
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, signer)
		if err != nil {
			t.Fatal(err)
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return cert, key
	}
	root, rootKey := issue("root", true, nil, nil)
	inter, interKey := issue("intermediate", true, root, rootKey)
	victim, _ := issue("readonly", false, root, rootKey) // the built-in policy "readonly"
	chained, _ := issue("readonly", false, inter, interKey)
	attackerCA, _ := issue("attacker CA", true, nil, nil) // self-signed, trusted by nobody

	savedRoots, savedTLS := globalRootCAs, globalIAMSys.STSTLSConfig
	defer func() { globalRootCAs, globalIAMSys.STSTLSConfig = savedRoots, savedTLS }()
	globalRootCAs = x509.NewCertPool()
	globalRootCAs.AddCert(root)
	globalIAMSys.STSTLSConfig.Enabled = true

	for _, tc := range []struct {
		name       string
		chain      []*x509.Certificate
		skipVerify bool
		want       STSErrorCode
	}{
		{"leaf issued by the root", []*x509.Certificate{victim}, false, ErrSTSNone},
		{"leaf, then its intermediate", []*x509.Certificate{chained, inter}, false, ErrSTSNone},
		{"another's self-signed CA, then the victim's leaf", []*x509.Certificate{attackerCA, victim}, false, ErrSTSInvalidClientCertificate},
		{"the same without verification", []*x509.Certificate{attackerCA, victim}, true, ErrSTSInvalidClientCertificate},
		{"intermediate before its leaf", []*x509.Certificate{inter, chained}, false, ErrSTSInvalidClientCertificate},
		{"no certificate", nil, false, ErrSTSMissingParameter},
		{"a CA only", []*x509.Certificate{attackerCA}, false, ErrSTSMissingParameter},
		{"two leaves", []*x509.Certificate{victim, chained}, false, ErrSTSInvalidParameterValue},
	} {
		t.Run(tc.name, func(t *testing.T) {
			globalIAMSys.STSTLSConfig.InsecureSkipVerify = tc.skipVerify
			req := httptest.NewRequest(http.MethodPost, "https://127.0.0.1:9000/", nil)
			req.TLS.PeerCertificates = slices.Clone(tc.chain)
			rec := httptest.NewRecorder()
			(&stsAPIHandlers{}).AssumeRoleWithCertificate(rec, req)
			if !slices.Equal(req.TLS.PeerCertificates, tc.chain) {
				t.Error("the handler changed the connection's certificate chain")
			}
			if tc.want == ErrSTSNone {
				var resp AssumeRoleWithCertificateResponse
				if rec.Code != http.StatusOK || xml.Unmarshal(rec.Body.Bytes(), &resp) != nil || !resp.Result.Credentials.IsTemp() {
					t.Fatalf("got HTTP %d %s, want temporary credentials", rec.Code, rec.Body.String())
				}
				return
			}
			var resp STSErrorResponse
			_ = xml.Unmarshal(rec.Body.Bytes(), &resp)
			want := stsErrCodes.ToSTSErr(tc.want)
			if rec.Code != want.HTTPStatusCode || resp.Error.Code != want.Code {
				t.Errorf("got HTTP %d %s, want %d %s", rec.Code, resp.Error.Code, want.HTTPStatusCode, want.Code)
			}
		})
	}
}
