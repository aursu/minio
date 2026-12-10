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
	"bytes"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/minio/cli"
	"github.com/minio/minio/internal/config"
	"github.com/minio/minio/internal/logger"
)

// checkConfigSentinel is put into every value a test sets: it must never
// appear in the output.
const checkConfigSentinel = "SENTINELvalue"

// runCheckConfig runs minio server --check-config with args and the given
// environment, and returns the exit code and stdout. The config and certs
// directories are paths that do not exist and must not be created.
func runCheckConfig(t *testing.T, environ map[string]string, args ...string) (int, string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	args = append([]string{
		"--config-dir", filepath.Join(home, ".minio"),
		"--certs-dir", filepath.Join(home, ".minio", "certs"),
	}, args...)
	for key, value := range environ {
		t.Setenv(key, value)
	}

	savedCtxt, savedDomains, savedRootCAs := globalServerCtxt, globalDomainNames, globalRootCAs
	savedBrowser, savedSite := globalBrowserEnabled, globalSite
	globalServerCtxt, globalDomainNames = serverCtxt{}, nil
	t.Cleanup(func() {
		globalServerCtxt, globalDomainNames, globalRootCAs = savedCtxt, savedDomains, savedRootCAs
		globalBrowserEnabled, globalSite = savedBrowser, savedSite
	})

	// Where the start-up code would log if the check did not capture it.
	var logged bytes.Buffer
	savedOutput := logger.Output
	logger.Output = &logged
	defer func() { logger.Output = savedOutput }()

	var out bytes.Buffer
	code := -1
	app := cli.NewApp()
	app.Commands = []cli.Command{{
		Name:  "server",
		Flags: append(ServerFlags, GlobalFlags...),
		Action: func(ctx *cli.Context) error {
			code = serverCheckConfig(ctx, &out)
			return nil
		},
	}}
	if err := app.Run(append([]string{"minio", "server", "--check-config"}, args...)); err != nil {
		t.Fatalf("app.Run: %v", err)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("the check created or touched %s (stat: %v)", home, err)
	}
	if logged.Len() > 0 {
		t.Errorf("the start-up code logged past the check: %q", logged.String())
	}
	return code, out.String()
}

// unsetAfter makes keys that a config.env sets with os.Setenv go away when
// the test ends.
func unsetAfter(t *testing.T, keys ...string) {
	for _, key := range keys {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
}

func decodeCheckConfigLine(t *testing.T, out string) checkConfigResult {
	t.Helper()
	if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
		t.Fatalf("want exactly one line, got %q", out)
	}
	if len(out) > checkConfigLineLimit+1 {
		t.Fatalf("line of %d bytes, limit %d", len(out)-1, checkConfigLineLimit)
	}
	var result checkConfigResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("not JSON: %v: %q", err, out)
	}
	return result
}

func TestCheckConfigResults(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), "config.env")
	if err := os.WriteFile(envFile, []byte(
		"MINIO_STORAGE_CLASS_STANDARD=EC:7"+checkConfigSentinel+"\n"+
			"MINIO_ROOT_USER=minioadmin\nMINIO_ROOT_PASSWORD=minioadmin\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const local = "/tmp/d{1...4}"
	const distributed = "http://minio-{0...3}.minio-hl.ns.svc.cluster.local:9000/export{0...1}"

	testCases := []struct {
		name     string
		environ  map[string]string
		args     []string
		unset    []string
		wantCode int
		want     []checkConfigFinding
	}{
		{name: "valid", args: []string{local}, wantCode: checkConfigExitValid},
		{
			name: "storage class parity too high", args: []string{local},
			environ:  map[string]string{"MINIO_STORAGE_CLASS_STANDARD": "EC:3"},
			wantCode: checkConfigExitInvalid,
			want:     []checkConfigFinding{{"storage_class", []string{"MINIO_STORAGE_CLASS_STANDARD"}, checkConfigEffectFatal}},
		},
		{
			name: "storage class valid for the distributed sets", args: []string{distributed},
			environ:  map[string]string{"MINIO_STORAGE_CLASS_STANDARD": "EC:4"},
			wantCode: checkConfigExitValid,
		},
		{
			name: "storage class too high for the distributed sets", args: []string{distributed},
			environ:  map[string]string{"MINIO_STORAGE_CLASS_STANDARD": "EC:5"},
			wantCode: checkConfigExitInvalid,
			want:     []checkConfigFinding{{"storage_class", []string{"MINIO_STORAGE_CLASS_STANDARD"}, checkConfigEffectFatal}},
		},
		{
			name: "api value", args: []string{local},
			environ:  map[string]string{"MINIO_API_REQUESTS_MAX": checkConfigSentinel},
			wantCode: checkConfigExitInvalid,
			want:     []checkConfigFinding{{"api", []string{"MINIO_API_REQUESTS_MAX"}, checkConfigEffectIgnored}},
		},
		{
			name: "overlapping domains", args: []string{local},
			// The step reads both; its message names only the domain.
			environ:  map[string]string{"MINIO_DOMAIN": "example.com,s3.example.com", "MINIO_FS_OSYNC": "off"},
			wantCode: checkConfigExitInvalid,
			want:     []checkConfigFinding{{"", []string{"MINIO_DOMAIN"}, checkConfigEffectFatal}},
		},
		{
			name: "short root user", args: []string{local},
			environ:  map[string]string{"MINIO_ROOT_USER": "a", "MINIO_ROOT_PASSWORD": checkConfigSentinel},
			wantCode: checkConfigExitInvalid,
			want:     []checkConfigFinding{{"", []string{"MINIO_ROOT_USER", "MINIO_ROOT_PASSWORD"}, checkConfigEffectFatal}},
		},
		{
			name: "root user without password", args: []string{local},
			environ:  map[string]string{"MINIO_ROOT_USER": checkConfigSentinel},
			wantCode: checkConfigExitInvalid,
			want:     []checkConfigFinding{{"", []string{"MINIO_ROOT_USER"}, checkConfigEffectFatal}},
		},
		{
			name: "auto-encryption without KMS", args: []string{local},
			environ:  map[string]string{"MINIO_KMS_AUTO_ENCRYPTION": "on"},
			wantCode: checkConfigExitInvalid,
			want:     []checkConfigFinding{{"", []string{"MINIO_KMS_AUTO_ENCRYPTION"}, checkConfigEffectFatal}},
		},
		{
			name: "public IP entry that is no host name", args: []string{local},
			environ:  map[string]string{"MINIO_PUBLIC_IPS": "bad name " + checkConfigSentinel},
			wantCode: checkConfigExitInvalid,
			want:     []checkConfigFinding{{"", []string{"MINIO_PUBLIC_IPS"}, checkConfigEffectFatal}},
		},
		{
			// A real start resolves it and requires it to be this host.
			name: "public IP host name and address host name are not resolved", args: []string{local},
			environ: map[string]string{
				"MINIO_PUBLIC_IPS": "minio.example.invalid",
				"MINIO_ADDRESS":    "minio-0.other-pod.example.invalid:9000",
			},
			wantCode: checkConfigExitValid,
		},
		{
			name: "address that is no host:port", args: []string{local},
			environ:  map[string]string{"MINIO_ADDRESS": "bad_host!:9000"},
			wantCode: checkConfigExitInvalid,
			want:     []checkConfigFinding{{"", []string{"MINIO_ADDRESS"}, checkConfigEffectFatal}},
		},
		{
			name: "address flag that is no host:port", args: []string{"--address", "bad_host!:9000", local},
			wantCode: checkConfigExitInvalid,
			want:     []checkConfigFinding{{"", []string{"--address"}, checkConfigEffectFatal}},
		},
		{
			name: "console address that is no host:port", args: []string{local},
			environ:  map[string]string{"MINIO_CONSOLE_ADDRESS": "bad_host!:9001"},
			wantCode: checkConfigExitInvalid,
			want:     []checkConfigFinding{{"", []string{"MINIO_CONSOLE_ADDRESS"}, checkConfigEffectFatal}},
		},
		{
			name: "drive arguments", args: []string{"/tmp/d{1...3}x/y{"},
			wantCode: checkConfigExitInvalid,
			want:     []checkConfigFinding{{"", []string{checkConfigArgsKey}, checkConfigEffectFatal}},
		},
		{
			name: "storage class from the config.env file", args: []string{local},
			environ:  map[string]string{config.EnvConfigEnvFile: envFile},
			unset:    []string{"MINIO_STORAGE_CLASS_STANDARD", "MINIO_ROOT_USER", "MINIO_ROOT_PASSWORD"},
			wantCode: checkConfigExitInvalid,
			want:     []checkConfigFinding{{"storage_class", []string{"MINIO_STORAGE_CLASS_STANDARD"}, checkConfigEffectFatal}},
		},
		{
			name: "role policy and claim name", args: []string{local},
			environ: map[string]string{
				"MINIO_IDENTITY_OPENID_CONFIG_URL":  "http://192.0.2.1:9/x",
				"MINIO_IDENTITY_OPENID_CLIENT_ID":   checkConfigSentinel,
				"MINIO_IDENTITY_OPENID_CLAIM_NAME":  "groups",
				"MINIO_IDENTITY_OPENID_ROLE_POLICY": "readonly",
			},
			wantCode: checkConfigExitInvalid,
			want: []checkConfigFinding{{"identity_openid", []string{
				"MINIO_IDENTITY_OPENID_CLAIM_NAME", "MINIO_IDENTITY_OPENID_CLIENT_ID",
				"MINIO_IDENTITY_OPENID_CONFIG_URL", "MINIO_IDENTITY_OPENID_ROLE_POLICY",
			}, checkConfigEffectIgnored}},
		},
		{
			name: "two findings in subsystem order", args: []string{local},
			environ: map[string]string{
				"MINIO_SCANNER_SPEED":          checkConfigSentinel,
				"MINIO_STORAGE_CLASS_STANDARD": "EC:9",
				"MINIO_SITE_REGION":            "bad region " + checkConfigSentinel,
			},
			wantCode: checkConfigExitInvalid,
			want: []checkConfigFinding{
				{"site", []string{"MINIO_SITE_REGION"}, checkConfigEffectIgnored},
				{"scanner", []string{"MINIO_SCANNER_SPEED"}, checkConfigEffectIgnored},
				{"storage_class", []string{"MINIO_STORAGE_CLASS_STANDARD"}, checkConfigEffectFatal},
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			unsetAfter(t, tc.unset...)
			code, out := runCheckConfig(t, tc.environ, tc.args...)
			if strings.Contains(out, checkConfigSentinel) {
				t.Errorf("a value is in the output: %q", out)
			}
			if code != tc.wantCode {
				t.Errorf("exit code %d, want %d; output %q", code, tc.wantCode, out)
			}
			result := decodeCheckConfigLine(t, out)
			if !reflect.DeepEqual(result.Findings, tc.want) {
				t.Errorf("findings %+v, want %+v", result.Findings, tc.want)
			}
			wantResult := "valid"
			if tc.wantCode == checkConfigExitInvalid {
				wantResult = "invalid"
			}
			if result.Check != "config" || result.Result != wantResult || result.Truncated {
				t.Errorf("result %+v, want check config, %s, not truncated", result, wantResult)
			}
		})
	}
}

// TestCheckConfigNoConnection points every endpoint the subsystems would
// test at a listener: the check must not connect to it, and an endpoint it
// cannot reach is no finding.
func TestCheckConfigNoConnection(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var connections atomic.Int32
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			connections.Add(1)
			conn.Close()
		}
	}()
	addr := listener.Addr().String()
	url := "http://" + addr + "/x"

	code, out := runCheckConfig(t, map[string]string{
		"MINIO_IDENTITY_OPENID_CONFIG_URL":    url,
		"MINIO_IDENTITY_OPENID_CLIENT_ID":     "client",
		"MINIO_IDENTITY_OPENID_CLIENT_SECRET": checkConfigSentinel,
		"MINIO_IDENTITY_OPENID_CLAIM_NAME":    "policy",

		"MINIO_IDENTITY_LDAP_SERVER_ADDR":            addr,
		"MINIO_IDENTITY_LDAP_SERVER_INSECURE":        "on",
		"MINIO_IDENTITY_LDAP_LOOKUP_BIND_DN":         "cn=admin",
		"MINIO_IDENTITY_LDAP_LOOKUP_BIND_PASSWORD":   checkConfigSentinel,
		"MINIO_IDENTITY_LDAP_USER_DN_SEARCH_BASE_DN": "dc=example",
		"MINIO_IDENTITY_LDAP_USER_DN_SEARCH_FILTER":  "(uid=%s)",

		"MINIO_ETCD_ENDPOINTS":    "http://" + addr,
		"MINIO_POLICY_PLUGIN_URL": url,

		"MINIO_NOTIFY_WEBHOOK_ENABLE_PRIMARY":   "on",
		"MINIO_NOTIFY_WEBHOOK_ENDPOINT_PRIMARY": url,
		"MINIO_LAMBDA_WEBHOOK_ENABLE_FN":        "on",
		"MINIO_LAMBDA_WEBHOOK_ENDPOINT_FN":      url,
		"MINIO_LOGGER_WEBHOOK_ENABLE_TARGET":    "on",
		"MINIO_LOGGER_WEBHOOK_ENDPOINT_TARGET":  url,
		"MINIO_AUDIT_WEBHOOK_ENABLE_TARGET":     "on",
		"MINIO_AUDIT_WEBHOOK_ENDPOINT_TARGET":   url,

		"MINIO_PUBLIC_IPS": "minio.example.invalid",
	}, "/tmp/d{1...4}")
	if strings.Contains(out, checkConfigSentinel) {
		t.Errorf("a value is in the output: %q", out)
	}
	if code != checkConfigExitValid {
		t.Errorf("exit code %d, want %d; output %q", code, checkConfigExitValid, out)
	}
	if n := connections.Load(); n != 0 {
		t.Errorf("the check connected %d times", n)
	}
}

func TestCheckConfigLineLimit(t *testing.T) {
	long := strings.Repeat("K", 100)
	var c configChecker
	for range 40 {
		c.add("subsystem", []string{long}, checkConfigEffectIgnored)
	}
	var out bytes.Buffer
	if code := c.write(&out); code != checkConfigExitInvalid {
		t.Fatalf("exit code %d", code)
	}
	result := decodeCheckConfigLine(t, out.String())
	if !result.Truncated || len(result.Findings) == 0 || len(result.Findings) >= 40 {
		t.Errorf("truncated %v with %d findings", result.Truncated, len(result.Findings))
	}

	c = configChecker{}
	c.add("subsystem", []string{strings.Repeat("K", 2*checkConfigLineLimit)}, checkConfigEffectFatal)
	out.Reset()
	if code := c.write(&out); code != checkConfigExitInvalid {
		t.Fatalf("exit code %d", code)
	}
	result = decodeCheckConfigLine(t, out.String())
	if !result.Truncated || len(result.Findings) != 0 || result.Result != "invalid" {
		t.Errorf("result %+v, want invalid, truncated, no findings", result)
	}
}

func TestContainsName(t *testing.T) {
	for _, tc := range []struct {
		text, name string
		want       bool
	}{
		{"Invalid MINIO_DOMAIN value", "MINIO_DOMAIN", true},
		{"MINIO_DOMAIN", "MINIO_DOMAIN", true},
		{"Invalid MINIO_ROOT_USER_FILE value", "MINIO_ROOT_USER", false},
		{"XMINIO_ROOT_USER and MINIO_ROOT_USER", "MINIO_ROOT_USER", true},
		{"--console-address cannot be same as --address", "--address", true},
		{"--console-address only", "--address", false},
		{"", "MINIO_DOMAIN", false},
	} {
		if got := containsName(tc.text, tc.name); got != tc.want {
			t.Errorf("containsName(%q, %q) = %v, want %v", tc.text, tc.name, got, tc.want)
		}
	}
}
