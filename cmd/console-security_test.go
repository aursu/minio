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
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/minio/minio/internal/config"

	consoleauth "github.com/minio/console/pkg/auth"
	consoleoauth2 "github.com/minio/console/pkg/auth/idp/oauth2"
	consoleutils "github.com/minio/console/pkg/auth/utils"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio/internal/auth"
)

// setConsoleTestState installs synthetic root credentials and deployment ID
// and restores globals and the PBKDF environment after the test.
func setConsoleTestState(t *testing.T, accessKey, secretKey, deploymentID string) {
	t.Helper()
	oldCred, oldID, oldIAM := globalActiveCred, globalDeploymentID, globalIAMSys
	oldPass, hadPass := os.LookupEnv("CONSOLE_PBKDF_PASSPHRASE")
	oldSalt, hadSalt := os.LookupEnv("CONSOLE_PBKDF_SALT")
	t.Cleanup(func() {
		globalActiveCred, globalDeploymentID, globalIAMSys = oldCred, oldID, oldIAM
		restoreEnv("CONSOLE_PBKDF_PASSPHRASE", oldPass, hadPass)
		restoreEnv("CONSOLE_PBKDF_SALT", oldSalt, hadSalt)
	})
	globalActiveCred = auth.Credentials{AccessKey: accessKey, SecretKey: secretKey}
	globalDeploymentID = func() string { return deploymentID }
	globalIAMSys = &IAMSys{}
}

func restoreEnv(key, val string, had bool) {
	if had {
		os.Setenv(key, val)
	} else {
		os.Unsetenv(key)
	}
}

func consoleToken(t *testing.T) string {
	t.Helper()
	tok, err := consoleauth.NewEncryptedTokenForClient(&credentials.Value{AccessKeyID: "sts-ak", SecretAccessKey: "sts-sk", SessionToken: "sts-st"}, "acct", nil)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func consoleTokenValid(tok string) bool {
	return consoleauth.IsSessionTokenValid(tok)
}

func TestConsoleSessionKeyNotFromDeploymentID(t *testing.T) {
	const dep = "dep-id-0001"
	setConsoleTestState(t, "rootuser", "synthetic-secret-1", dep)
	if err := minioConfigToConsoleFeatures(); err != nil {
		t.Fatal(err)
	}
	tok := consoleToken(t)
	if !consoleTokenValid(tok) {
		t.Fatal("token does not round trip under the new key")
	}
	// Legacy key: passphrase = salt = deployment ID.
	t.Setenv("CONSOLE_PBKDF_PASSPHRASE", dep)
	t.Setenv("CONSOLE_PBKDF_SALT", dep)
	if consoleTokenValid(tok) {
		t.Fatal("token decrypts under the legacy key")
	}
	legacy := consoleToken(t)
	if err := minioConfigToConsoleFeatures(); err != nil {
		t.Fatal(err)
	}
	if consoleTokenValid(legacy) {
		t.Fatal("legacy session accepted under the new key")
	}
	if os.Getenv("CONSOLE_PBKDF_PASSPHRASE") == dep || os.Getenv("CONSOLE_PBKDF_SALT") == dep ||
		strings.Contains(os.Getenv("CONSOLE_PBKDF_PASSPHRASE"), "synthetic-secret-1") {
		t.Fatal("key material is the deployment ID or contains the root secret")
	}
}

func TestConsoleSessionKeyRestartAndSecondNode(t *testing.T) {
	setConsoleTestState(t, "rootuser", "synthetic-secret-1", "dep-id-0001")
	resetConsoleMasterCache()
	if err := minioConfigToConsoleFeatures(); err != nil {
		t.Fatal(err)
	}
	tok := consoleToken(t)
	firstPass := os.Getenv("CONSOLE_PBKDF_PASSPHRASE")
	for range 2 { // restart, then a second node: empty environment, cold Argon2
		os.Unsetenv("CONSOLE_PBKDF_PASSPHRASE")
		os.Unsetenv("CONSOLE_PBKDF_SALT")
		resetConsoleMasterCache()
		if err := minioConfigToConsoleFeatures(); err != nil {
			t.Fatal(err)
		}
		if os.Getenv("CONSOLE_PBKDF_PASSPHRASE") != firstPass {
			t.Fatal("cold derivation gives another key")
		}
		if !consoleTokenValid(tok) {
			t.Fatal("session lost after re-initialization with same inputs")
		}
	}
}

func TestConsoleSessionKeyDiffersPerInput(t *testing.T) {
	cases := []struct {
		name         string
		ak, sk, dep2 string
	}{
		{"deployment", "rootuser", "synthetic-secret-1", "dep-id-0002"},
		{"secret", "rootuser", "synthetic-secret-2", "dep-id-0001"},
		{"access key", "rootuser2", "synthetic-secret-1", "dep-id-0001"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setConsoleTestState(t, "rootuser", "synthetic-secret-1", "dep-id-0001")
			if err := minioConfigToConsoleFeatures(); err != nil {
				t.Fatal(err)
			}
			tok := consoleToken(t)
			globalActiveCred = auth.Credentials{AccessKey: c.ak, SecretKey: c.sk}
			globalDeploymentID = func() string { return c.dep2 }
			if err := minioConfigToConsoleFeatures(); err != nil {
				t.Fatal(err)
			}
			if consoleTokenValid(tok) {
				t.Fatalf("token from before the %s change is still accepted", c.name)
			}
		})
	}
}

func TestConsoleKeyRequiresSecretAndDeploymentID(t *testing.T) {
	for name, c := range map[string]struct{ sk, dep string }{
		"empty deployment": {"synthetic-secret-1", ""},
		"empty secret":     {"", "dep-id-0001"},
	} {
		t.Run(name, func(t *testing.T) {
			setConsoleTestState(t, "rootuser", c.sk, c.dep)
			os.Unsetenv("CONSOLE_PBKDF_PASSPHRASE")
			os.Unsetenv("CONSOLE_PBKDF_SALT")
			if err := minioConfigToConsoleFeatures(); err == nil {
				t.Fatal("expected an error")
			}
			if _, err := initConsoleServer(); err == nil {
				t.Fatal("initConsoleServer proceeded without key material")
			}
			if os.Getenv("CONSOLE_PBKDF_PASSPHRASE") != "" || os.Getenv("CONSOLE_PBKDF_SALT") != "" {
				t.Fatal("key variables set despite the error")
			}
		})
	}
}

func TestConsoleStaleEnvOverwritten(t *testing.T) {
	setConsoleTestState(t, "rootuser", "synthetic-secret-1", "dep-id-0001")
	t.Setenv("CONSOLE_PBKDF_PASSPHRASE", " stale ")
	t.Setenv("CONSOLE_PBKDF_SALT", "\t")
	if err := minioConfigToConsoleFeatures(); err != nil {
		t.Fatal(err)
	}
	want, wantSalt, _ := consoleSessionKeys("rootuser", "synthetic-secret-1", "dep-id-0001")
	if os.Getenv("CONSOLE_PBKDF_PASSPHRASE") != want || os.Getenv("CONSOLE_PBKDF_SALT") != wantSalt {
		t.Fatal("stale values were not overwritten")
	}
}

func TestConsoleSSOStateKey(t *testing.T) {
	setConsoleTestState(t, "rootuser", "synthetic-secret-1", "dep-id-0001")
	const dep = "dep-id-0001"
	key := func(ak, sk, d, prov, cid, csec string) string {
		k, err := consoleStateKey(ak, sk, d, prov, cid, csec)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	base := key("rootuser", "synthetic-secret-1", dep, "prov", "client-1", "csecret-1")
	if base == "client-1" || base == dep {
		t.Fatal("state key is a public input")
	}
	variants := map[string]string{
		"provider":      key("rootuser", "synthetic-secret-1", dep, "prov2", "client-1", "csecret-1"),
		"client id":     key("rootuser", "synthetic-secret-1", dep, "prov", "client-2", "csecret-1"),
		"client secret": key("rootuser", "synthetic-secret-1", dep, "prov", "client-1", "csecret-2"),
		"deployment":    key("rootuser", "synthetic-secret-1", "dep-id-0002", "prov", "client-1", "csecret-1"),
		"root secret":   key("rootuser", "synthetic-secret-2", dep, "prov", "client-1", "csecret-1"),
		"field shift":   key("rootuser", "synthetic-secret-1", dep, "pro", "vclient-1", "csecret-1"),
	}
	for name, v := range variants {
		if v == base {
			t.Errorf("state key does not change with %s", name)
		}
	}
	if base != key("rootuser", "synthetic-secret-1", dep, "prov", "client-1", "csecret-1") {
		t.Error("derivation is not deterministic")
	}

	// A state issued under one configuration fails the HMAC check of another.
	cfg := func(pass string) consoleoauth2.ProviderConfig {
		return consoleoauth2.ProviderConfig{HMACSalt: dep, HMACPassphrase: pass}
	}
	state := consoleoauth2.GetRandomStateWithHMAC(16, cfg(base).GetStateKeyFunc(), "nonce", time.Now())
	raw, err := base64.StdEncoding.DecodeString(state)
	if err != nil {
		t.Fatal(err)
	}
	msg, mac, _ := strings.Cut(string(raw), ":")
	if consoleutils.ComputeHmac256(msg, cfg(base).GetStateKeyFunc()()) != mac {
		t.Fatal("state does not verify under its own key")
	}
	for name, v := range variants {
		if consoleutils.ComputeHmac256(msg, cfg(v).GetStateKeyFunc()()) == mac {
			t.Errorf("state verifies under a key that differs by %s", name)
		}
	}
	legacy := consoleoauth2.ProviderConfig{HMACSalt: dep, HMACPassphrase: "client-1"}
	if consoleutils.ComputeHmac256(msg, legacy.GetStateKeyFunc()()) == mac {
		t.Fatal("state verifies under the legacy key")
	}
}

func TestConsoleRestartEnvStripsOnlyKeys(t *testing.T) {
	in := []string{"A=1", "CONSOLE_PBKDF_PASSPHRASE=x", "CONSOLE_PBKDF_SALT=y", "CONSOLE_PBKDF_SALTY=z", "CONSOLE_MINIO_SERVER=s", "B="}
	got := envWithoutConsoleKeys(in)
	want := []string{"A=1", "CONSOLE_PBKDF_SALTY=z", "CONSOLE_MINIO_SERVER=s", "B="}
	if !slices.Equal(got, want) {
		t.Fatalf("restart environment differs: got %d entries, want %d", len(got), len(want))
	}
	t.Setenv("CONSOLE_PBKDF_PASSPHRASE", "x")
	t.Setenv("CONSOLE_PBKDF_SALT", "y")
	t.Setenv("CONSOLE_TEST_KEEP", "1")
	env := restartEnviron()
	if !slices.Contains(env, "CONSOLE_TEST_KEEP=1") {
		t.Error("unrelated variable dropped")
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "CONSOLE_PBKDF_PASSPHRASE=") || strings.HasPrefix(kv, "CONSOLE_PBKDF_SALT=") {
			t.Error("key variable passed to the restarted process")
		}
	}
}

func TestConsoleKeyDerivationCostAndDeterminism(t *testing.T) {
	resetConsoleMasterCache()
	start := time.Now()
	p1, s1, err := consoleSessionKeys("rootuser", "synthetic-secret-1", "dep-id-0001")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("argon2id master derivation took %v", time.Since(start))

	// The cost parameters are fixed here as literals: weakening the
	// constants must fail this test.
	want := argon2.IDKey([]byte("rootuser\x00synthetic-secret-1"), []byte("minio-console-v1|dep-id-0001"), 3, 64*1024, 4, 32)
	consoleMasterCache.Lock()
	got := slices.Clone(consoleMasterCache.master)
	consoleMasterCache.Unlock()
	if !slices.Equal(got, want) {
		t.Fatal("master key is not Argon2id(ak||0x00||sk, salt prefix+deployment ID, t=3, m=64MiB, p=4, 32)")
	}

	resetConsoleMasterCache() // force a recompute
	p2, s2, _ := consoleSessionKeys("rootuser", "synthetic-secret-1", "dep-id-0001")
	if p1 != p2 || s1 != s2 {
		t.Fatal("derivation is not deterministic")
	}
	if p1 == s1 {
		t.Fatal("passphrase and salt are equal")
	}
}

func resetConsoleMasterCache() {
	consoleMasterCache.Lock()
	consoleMasterCache.master = nil
	consoleMasterCache.id = [sha256.Size]byte{}
	consoleMasterCache.Unlock()
}

func TestConsoleProviderStateKey(t *testing.T) {
	setConsoleTestState(t, "rootuser", "synthetic-secret-1", "dep-id-0001")
	salt, pass, err := consoleProviderStateKey("prov", "client-1", "csecret-1")
	if err != nil {
		t.Fatal(err)
	}
	want, err := consoleStateKey("rootuser", "synthetic-secret-1", "dep-id-0001", "prov", "client-1", "csecret-1")
	if err != nil {
		t.Fatal(err)
	}
	if salt != "dep-id-0001" || pass != want {
		t.Fatal("provider key is not the derived state key")
	}
	if pass == "client-1" || pass == "dep-id-0001" {
		t.Fatal("passphrase is a public input")
	}

	for name, c := range map[string]struct{ sk, dep string }{
		"empty deployment": {"synthetic-secret-1", ""},
		"empty secret":     {"", "dep-id-0001"},
	} {
		t.Run(name, func(t *testing.T) {
			setConsoleTestState(t, "rootuser", c.sk, c.dep)
			salt, pass, err := consoleProviderStateKey("prov", "client-1", "csecret-1")
			if err == nil {
				t.Fatal("expected an error")
			}
			if salt != "" || pass != "" {
				t.Fatalf("key material returned with the error (salt %d bytes, passphrase %d bytes)", len(salt), len(pass))
			}
		})
	}
}

// consoleTestOpenIDSys returns an IAMSys with one OpenID provider loaded
// from a local discovery endpoint.
func consoleTestOpenIDSys(t *testing.T) *IAMSys {
	t.Helper()

	// An inherited MINIO_IDENTITY_OPENID_* variable (CONFIG_URL above all)
	// would make the test contact a real provider. t.Setenv restores each
	// variable on cleanup.
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "MINIO_IDENTITY_OPENID") {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":"%s/auth","token_endpoint":"%s/token",`+
				`"userinfo_endpoint":"%s/userinfo","jwks_uri":"%s/jwks","scopes_supported":["openid"]}`,
				srv.URL, srv.URL, srv.URL, srv.URL, srv.URL)
		case "/jwks":
			fmt.Fprint(w, `{"keys":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	cfg := newServerConfig()
	kvs := slices.Clone(cfg[config.IdentityOpenIDSubSys][config.Default])
	kvs.Set("config_url", srv.URL+"/.well-known/openid-configuration")
	kvs.Set("client_id", "console-test-client")
	kvs.Set("client_secret", "console-test-csecret")
	kvs.Set("role_policy", "readwrite")
	cfg[config.IdentityOpenIDSubSys][config.Default] = kvs

	sys := &IAMSys{}
	if !sys.loadOpenID(t.Context(), cfg) {
		t.Fatal("OpenID did not load from the local discovery endpoint")
	}
	return sys
}

func TestBuildOpenIDConsoleConfigUsesDerivedKey(t *testing.T) {
	setConsoleTestState(t, "rootuser", "synthetic-secret-1", "dep-id-0001")
	sys := consoleTestOpenIDSys(t)

	got, err := buildOpenIDConsoleConfig(sys)
	if err != nil {
		t.Fatal(err)
	}
	pc, ok := got[config.Default]
	if !ok || len(got) != 1 {
		t.Fatalf("want exactly the default provider, got %d provider(s)", len(got))
	}
	want, err := consoleStateKey("rootuser", "synthetic-secret-1", "dep-id-0001", config.Default, "console-test-client", "console-test-csecret")
	if err != nil {
		t.Fatal(err)
	}
	if pc.HMACPassphrase != want {
		t.Fatal("HMACPassphrase is not the derived state key")
	}
	if pc.HMACPassphrase == pc.ClientID || pc.HMACPassphrase == "dep-id-0001" {
		t.Fatal("HMACPassphrase is a public input")
	}
	if pc.HMACSalt != "dep-id-0001" {
		t.Fatalf("HMACSalt %q", pc.HMACSalt)
	}

	// No key: no providers at all, never a partial set or a public fallback.
	globalDeploymentID = func() string { return "" }
	if got, err := buildOpenIDConsoleConfig(sys); err == nil || got != nil {
		t.Fatalf("no deployment ID: got %d provider(s), error %v; want none and an error", len(got), err)
	}
	globalDeploymentID = func() string { return "dep-id-0001" }
	globalActiveCred = auth.Credentials{AccessKey: "rootuser"}
	if got, err := buildOpenIDConsoleConfig(sys); err == nil || got != nil {
		t.Fatalf("no secret key: got %d provider(s), error %v; want none and an error", len(got), err)
	}
}
