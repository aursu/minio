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
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"aead.dev/mtls"
	"github.com/minio/kms-go/kes"
	"golang.org/x/crypto/ssh"
)

// writeFiles writes name → content into dir and returns dir.
func writeFiles(t *testing.T, dir string, files map[string][]byte) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestCheckConfigFatalAtStart: settings that --check-config passed and a real
// start refuses, so that every server of a restart exits (review 09 of
// #185-#190, note 146). Each case has a control that must stay valid.
func TestCheckConfigFatalAtStart(t *testing.T) {
	tmp := t.TempDir()
	cert, key, err := generateTLSCertKey("localhost")
	if err != nil {
		t.Fatal(err)
	}
	certsDir := writeFiles(t, filepath.Join(tmp, "certs"), map[string][]byte{"public.crt": cert, "private.key": key})
	_, sshKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPEM, err := ssh.MarshalPrivateKey(sshKey, "")
	if err != nil {
		t.Fatal(err)
	}
	sftpKey := filepath.Join(writeFiles(t, filepath.Join(tmp, "sftp"), map[string][]byte{"id_ed25519": pem.EncodeToMemory(sshPEM)}), "id_ed25519")
	kesKey, err := kes.GenerateAPIKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kmsKey, err := mtls.GenerateKeyEdDSA(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(tmp, "missing")

	const (
		pools84  = "/tmp/a{1...8} /tmp/b{1...4}"
		pools48  = "/tmp/a{1...4} /tmp/b{1...8}"
		httpsTwo = "https://minio-{0...1}.minio-hl.ns.svc.cluster.local:9000/export{0...1}"
		httpTwo  = "http://minio-{0...1}.minio-hl.ns.svc.cluster.local:9000/export{0...1}"
		httpOne  = "http://minio-0.minio-hl.ns.svc.cluster.local:9000/export{0...3}"
	)
	kesEnv := func(extra map[string]string) map[string]string {
		m := map[string]string{
			"MINIO_KMS_KES_ENDPOINT": "https://kes.example.invalid:7373",
			"MINIO_KMS_KES_KEY_NAME": "minio-key",
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	kmsEnv := func(extra map[string]string) map[string]string {
		m := map[string]string{
			"MINIO_KMS_SERVER":  "https://kms.example.invalid:7373",
			"MINIO_KMS_ENCLAVE": "minio",
			"MINIO_KMS_SSE_KEY": "minio-key",
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	fatal := func(subSys string, keys ...string) []checkConfigFinding {
		if keys == nil {
			keys = []string{}
		}
		return []checkConfigFinding{{subSys, keys, checkConfigEffectFatal}}
	}

	testCases := []struct {
		name    string
		environ map[string]string
		args    []string
		want    []checkConfigFinding // nil: valid
	}{
		// 1.4.2: the parity of the first pool applies to every pool.
		{name: "pools of 8 and 4 drives per set", args: strings.Fields(pools84), want: fatal("storage_class", checkConfigArgsKey)},
		{name: "control: pools of 4 and 8", args: strings.Fields(pools48)},
		{
			name: "control: pools of 8 and 4 with a storage class", args: strings.Fields(pools84),
			environ: map[string]string{"MINIO_STORAGE_CLASS_STANDARD": "EC:2"},
		},
		// 1.4.1: sets of one or two drives.
		{
			name: "two drives, parity 2", args: []string{"/tmp/c{1...2}"},
			environ: map[string]string{"MINIO_STORAGE_CLASS_STANDARD": "EC:2"},
			want:    fatal("storage_class", "MINIO_STORAGE_CLASS_STANDARD"),
		},
		{
			name: "control: two drives, parity 1", args: []string{"/tmp/c{1...2}"},
			environ: map[string]string{"MINIO_STORAGE_CLASS_STANDARD": "EC:1"},
		},
		// 2.1: the scheme of distributed endpoints against TLS.
		{name: "https endpoints without certificates", args: []string{httpsTwo}, want: fatal("", "--certs-dir")},
		{name: "http endpoints with certificates", args: []string{"--certs-dir", certsDir, httpTwo}, want: fatal("", "--certs-dir")},
		{name: "control: https endpoints with certificates", args: []string{"--certs-dir", certsDir, httpsTwo}},
		{name: "control: http endpoints, one server, with certificates", args: []string{"--certs-dir", certsDir, httpOne}},
		// 2.2: port 0 in a distributed setup.
		{name: "address port 0, distributed", args: []string{httpTwo}, environ: map[string]string{"MINIO_ADDRESS": ":0"}, want: fatal("", "MINIO_ADDRESS")},
		{name: "control: address port 0, one server", args: []string{"/tmp/d{1...4}"}, environ: map[string]string{"MINIO_ADDRESS": ":0"}},
		// 2.3: KES and MinIO KMS values.
		{name: "KES API key that does not parse", args: []string{"/tmp/d{1...4}"}, environ: kesEnv(map[string]string{"MINIO_KMS_KES_API_KEY": "kes:v1:" + checkConfigSentinel}), want: fatal("", "MINIO_KMS_KES_API_KEY", "MINIO_KMS_KES_ENDPOINT", "MINIO_KMS_KES_KEY_NAME")},
		{name: "KES client certificate missing", args: []string{"/tmp/d{1...4}"}, environ: kesEnv(map[string]string{"MINIO_KMS_KES_CERT_FILE": missing + ".crt", "MINIO_KMS_KES_KEY_FILE": missing + ".key"}), want: fatal("", "MINIO_KMS_KES_CERT_FILE", "MINIO_KMS_KES_ENDPOINT", "MINIO_KMS_KES_KEY_FILE", "MINIO_KMS_KES_KEY_NAME")},
		{name: "KES empty endpoint", args: []string{"/tmp/d{1...4}"}, environ: kesEnv(map[string]string{"MINIO_KMS_KES_ENDPOINT": "", "MINIO_KMS_KES_API_KEY": kesKey.String()}), want: fatal("", "MINIO_KMS_KES_API_KEY", "MINIO_KMS_KES_KEY_NAME")},
		{name: "control: KES well formed, unreachable", args: []string{"/tmp/d{1...4}"}, environ: kesEnv(map[string]string{"MINIO_KMS_KES_API_KEY": kesKey.String()})},
		{name: "MinIO KMS API key that does not parse", args: []string{"/tmp/d{1...4}"}, environ: kmsEnv(map[string]string{"MINIO_KMS_API_KEY": "k1:" + checkConfigSentinel}), want: fatal("", "MINIO_KMS_API_KEY", "MINIO_KMS_ENCLAVE", "MINIO_KMS_SERVER", "MINIO_KMS_SSE_KEY")},
		{name: "control: MinIO KMS well formed, unreachable", args: []string{"/tmp/d{1...4}"}, environ: kmsEnv(map[string]string{"MINIO_KMS_API_KEY": kmsKey.String()})},
		// 2.4: --ftp and --sftp.
		{name: "sftp private key missing", args: []string{"--sftp", "address=:8022", "--sftp", "ssh-private-key=" + missing, "/tmp/d{1...4}"}, want: fatal("", "--sftp")},
		{name: "sftp private key not given", args: []string{"--sftp", "address=:8022", "/tmp/d{1...4}"}, want: fatal("", "--sftp")},
		{name: "control: sftp private key present", args: []string{"--sftp", "address=:8022", "--sftp", "ssh-private-key=" + sftpKey, "/tmp/d{1...4}"}},
		{name: "ftp argument that is no key=value", args: []string{"--ftp", "bogus", "/tmp/d{1...4}"}, want: fatal("", "--ftp")},
		{name: "ftp TLS pair missing", args: []string{"--ftp", "tls-private-key=" + missing + ".key", "--ftp", "tls-public-cert=" + missing + ".crt", "/tmp/d{1...4}"}, want: fatal("", "--ftp")},
		{name: "control: ftp with the server's certificates", args: []string{"--certs-dir", certsDir, "--ftp", "address=:8021", "/tmp/d{1...4}"}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			code, out := runCheckConfig(t, tc.environ, tc.args...)
			if strings.Contains(out, checkConfigSentinel) {
				t.Errorf("a value is in the output: %q", out)
			}
			wantCode := checkConfigExitValid
			if tc.want != nil {
				wantCode = checkConfigExitInvalid
			}
			if code != wantCode {
				t.Errorf("exit code %d, want %d; output %q", code, wantCode, out)
			}
			result := decodeCheckConfigLine(t, out)
			if !reflect.DeepEqual(result.Findings, tc.want) {
				t.Errorf("findings %+v, want %+v", result.Findings, tc.want)
			}
		})
	}
}
