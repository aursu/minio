// Copyright (c) 2015-2021 MinIO, Inc.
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
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aead.dev/minisign"
	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio/internal/auth"
	"github.com/minio/selfupdate"
)

const (
	testNewTag = "RELEASE.2026-06-01T00-00-00Z.aursu.9"
	testOldTag = "RELEASE.2025-06-01T00-00-00Z.aursu.1"
	testOpID   = "00112233445566778899aabbccddeeff"
	testOpID2  = "ffeeddccbbaa99887766554433221100"
)

// resetStagedUpdateState drops the staged record and the canceled operations.
func resetStagedUpdateState() {
	staged.mu.Lock()
	staged.s, staged.canceled = nil, nil
	staged.mu.Unlock()
}

// updateTestEnv is a signed release feed on a local TLS server plus a second
// server that must never be contacted. It stubs staging and committing, so
// no test touches the test executable.
type updateTestEnv struct {
	t        *testing.T
	pub      minisign.PublicKey
	priv     minisign.PrivateKey
	srv      *httptest.Server
	other    *httptest.Server
	srvHits  atomic.Int64
	oHits    atomic.Int64
	mu       sync.Mutex
	routes   map[string]http.HandlerFunc
	pathHits map[string]int
	prepares atomic.Int64
	commits  atomic.Int64
	now      time.Time
	target   string
	lastTag  string
	lastSum  []byte
}

const testOldBinary = "old binary"

func newUpdateTestEnv(t *testing.T) *updateTestEnv {
	t.Helper()
	e := &updateTestEnv{
		t:        t,
		routes:   map[string]http.HandlerFunc{},
		pathHits: map[string]int{},
		now:      time.Now(),
	}
	var err error
	e.pub, e.priv, err = minisign.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	e.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.srvHits.Add(1)
		e.mu.Lock()
		e.pathHits[r.URL.Path]++
		h := e.routes[r.URL.Path]
		e.mu.Unlock()
		if h == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	e.other = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.oHits.Add(1)
		w.Write([]byte("other"))
	}))
	t.Cleanup(e.srv.Close)
	t.Cleanup(e.other.Close)

	pool := x509.NewCertPool()
	pool.AddCert(e.srv.Certificate())
	pool.AddCert(e.other.Certificate())

	oldRoot, oldDisabled, oldCur := globalRootCAs, globalInplaceUpdateDisabled, currentReleaseTime
	oldInfo, oldWinInfo, oldBase := minioReleaseInfoURL, minioReleaseWindowsInfoURL, updateDownloadBaseURL
	oldHosts, oldPrep, oldCommit, oldNow := updateGitHubHosts, updatePrepareFn, updateCommitFn, updateNow
	oldOrigin := updateOriginPaths
	oldCred := globalActiveCred
	oldTarget, oldMax := updateTargetPath, maxUpdateBinarySize
	t.Cleanup(func() {
		globalRootCAs, globalInplaceUpdateDisabled, currentReleaseTime = oldRoot, oldDisabled, oldCur
		minioReleaseInfoURL, minioReleaseWindowsInfoURL, updateDownloadBaseURL = oldInfo, oldWinInfo, oldBase
		updateGitHubHosts, updatePrepareFn, updateCommitFn, updateNow = oldHosts, oldPrep, oldCommit, oldNow
		updateOriginPaths = oldOrigin
		globalActiveCred = oldCred
		updateTargetPath, maxUpdateBinarySize = oldTarget, oldMax
		resetStagedUpdateState()
	})
	resetStagedUpdateState()

	// The real selfupdate runs against a temp file, never the test binary.
	e.target = filepath.Join(t.TempDir(), "minio-target")
	if err := os.WriteFile(e.target, []byte(testOldBinary), 0o755); err != nil {
		t.Fatal(err)
	}
	updateTargetPath = e.target

	globalRootCAs = pool
	globalInplaceUpdateDisabled = false
	currentReleaseTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	minioReleaseInfoURL = e.srv.URL + "/feed/minio.sha256sum"
	minioReleaseWindowsInfoURL = e.srv.URL + "/feed/minio.exe.sha256sum"
	updateDownloadBaseURL = e.srv.URL + "/dl/"
	updateGitHubHosts = map[string]string{}
	updateOriginPaths = []string{"/feed/", "/dl/"}
	updatePrepareFn = func(r io.Reader, o selfupdate.Options) error {
		e.prepares.Add(1)
		return selfupdate.PrepareAndCheckBinary(r, o)
	}
	updateCommitFn = func(o selfupdate.Options) error {
		e.commits.Add(1)
		return selfupdate.CommitBinary(o)
	}
	updateNow = func() time.Time { return e.now }

	t.Setenv(envMinisignPubKey, e.pub.String())
	t.Setenv(envUpdateMirrorURLs, "")
	return e
}

func (e *updateTestEnv) route(p string, h http.HandlerFunc) {
	e.mu.Lock()
	e.routes[p] = h
	e.mu.Unlock()
}

func (e *updateTestEnv) hitsOn(p string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pathHits[p]
}

func (e *updateTestEnv) serveBody(p string, body []byte) {
	e.route(p, func(w http.ResponseWriter, r *http.Request) { w.Write(body) })
}

func (e *updateTestEnv) redirect(p, target string) {
	e.route(p, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target, http.StatusFound)
	})
}

func (e *updateTestEnv) sign(bin []byte, comment string) []byte {
	return minisign.SignWithComments(e.priv, bin, comment, "untrusted")
}

func goodComment(tag string) string { return "minio-" + minioOSARCH + " " + tag }

func (e *updateTestEnv) defaultBinaryPath(tag string) string {
	return "/dl/" + tag + "/minio-" + minioOSARCH
}

func (e *updateTestEnv) defaultBinaryURL(tag string) *url.URL {
	u, err := url.Parse(e.srv.URL + e.defaultBinaryPath(tag))
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (e *updateTestEnv) verify(u *url.URL, bin []byte, tag string) error {
	sum := sha256.Sum256(bin)
	err := verifyBinary(testOpID, u, sum[:], "minio."+tag, "", bytes.NewReader(bin))
	if err == nil {
		// commit() retries the last SUCCESSFUL verification, so that a test
		// of a failed verify tries to commit the original tuple.
		e.lastTag, e.lastSum = tag, sum[:]
	}
	return err
}

// peekStaged returns the staged record, if any, without consuming it.
func peekStaged() *stagedUpdate {
	staged.mu.Lock()
	defer staged.mu.Unlock()
	return staged.s
}

// commit commits what the last verify call was about.
func (e *updateTestEnv) commit() error {
	if e.lastSum == nil {
		sum := sha256.Sum256([]byte("never verified"))
		return commitBinary(testOpID, testNewTag, sum[:])
	}
	return commitBinary(testOpID, e.lastTag, e.lastSum)
}

func (e *updateTestEnv) targetContent() string {
	b, err := os.ReadFile(e.target)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

// stageGood serves a valid signature for the default feed and verifies it.
func (e *updateTestEnv) stageGood(bin []byte) {
	e.t.Helper()
	e.serveBody(e.defaultBinaryPath(testNewTag)+".minisig", e.sign(bin, goodComment(testNewTag)))
	if err := e.verify(e.defaultBinaryURL(testNewTag), bin, testNewTag); err != nil {
		e.t.Fatalf("verification of a good release failed: %v", err)
	}
}

func (e *updateTestEnv) expectNoStagedCommit() {
	e.t.Helper()
	before := e.commits.Load()
	if err := e.commit(); err == nil {
		e.t.Error("commitBinary succeeded, want a refusal")
	}
	if e.commits.Load() != before {
		e.t.Error("the binary was committed")
	}
	if got := e.targetContent(); got != testOldBinary && e.commits.Load() == 0 {
		e.t.Errorf("the target changed to %q without a commit", got)
	}
}

func TestUpdateSignatureAcceptsDefaultFeed(t *testing.T) {
	e := newUpdateTestEnv(t)
	e.stageGood([]byte("new binary"))
	if e.prepares.Load() != 1 {
		t.Fatalf("expected the binary to be staged once, got %d", e.prepares.Load())
	}
	if err := e.commit(); err != nil {
		t.Fatalf("commit after a good verification: %v", err)
	}
	if e.commits.Load() != 1 {
		t.Fatalf("expected one commit, got %d", e.commits.Load())
	}
	e.expectNoStagedCommit()
}

// A mirror whose information file sits at the host root must give
// /minio.<tag>, not //minio.<tag>.
func TestMirrorAtHostRoot(t *testing.T) {
	t.Setenv(envUpdateMirrorURLs, "https://mirror.example/")
	info, err := parseUpdateURL("https://mirror.example/minio.sha256sum")
	if err != nil {
		t.Fatalf("host-root mirror refused: %v", err)
	}
	bu, err := releaseBinaryURL(info, "minio."+testNewTag)
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://mirror.example/minio." + testNewTag; bu.String() != want {
		t.Fatalf("binary URL %s, want %s", bu, want)
	}
	if err := validateUpdateBinaryURL(bu); err != nil {
		t.Fatalf("binary URL refused: %v", err)
	}
}

func TestVerifyBinaryAcceptsApprovedMirror(t *testing.T) {
	e := newUpdateTestEnv(t)
	t.Setenv(envUpdateMirrorURLs, e.srv.URL+"/mirror/")
	info, err := parseUpdateURL(e.srv.URL + "/mirror/linux/minio.sha256sum")
	if err != nil {
		t.Fatalf("approved mirror refused: %v", err)
	}
	bu, err := releaseBinaryURL(info, "minio."+testNewTag)
	if err != nil {
		t.Fatal(err)
	}
	bin := []byte("mirror binary")
	e.serveBody(bu.Path+".minisig", e.sign(bin, goodComment(testNewTag)))
	if err := e.verify(bu, bin, testNewTag); err != nil {
		t.Fatalf("mirror verification failed: %v", err)
	}
	if e.prepares.Load() != 1 {
		t.Fatalf("expected the binary to be staged, got %d", e.prepares.Load())
	}
}

func TestUpdateSignatureRejects(t *testing.T) {
	bin := []byte("some binary")
	newInfo := func(e *updateTestEnv) (*url.URL, string) { return e.defaultBinaryURL(testNewTag), testNewTag }
	cases := []struct {
		name  string
		setup func(e *updateTestEnv) (u *url.URL, tag string, payload []byte)
	}{
		{"absent signature", func(e *updateTestEnv) (*url.URL, string, []byte) {
			u, tag := newInfo(e)
			return u, tag, bin
		}},
		{"garbage signature", func(e *updateTestEnv) (*url.URL, string, []byte) {
			u, tag := newInfo(e)
			e.serveBody(u.Path+".minisig", []byte("nonsense"))
			return u, tag, bin
		}},
		{"signature by another key", func(e *updateTestEnv) (*url.URL, string, []byte) {
			_, other, _ := minisign.GenerateKey(rand.Reader)
			u, tag := newInfo(e)
			e.serveBody(u.Path+".minisig", minisign.SignWithComments(other, bin, goodComment(tag), "x"))
			return u, tag, bin
		}},
		{"altered bytes", func(e *updateTestEnv) (*url.URL, string, []byte) {
			u, tag := newInfo(e)
			e.serveBody(u.Path+".minisig", e.sign(bin, goodComment(tag)))
			return u, tag, append([]byte("evil "), bin...)
		}},
		{"signed for another platform", func(e *updateTestEnv) (*url.URL, string, []byte) {
			u, tag := newInfo(e)
			e.serveBody(u.Path+".minisig", e.sign(bin, "minio-plan9-mips64 "+tag))
			return u, tag, bin
		}},
		{"signed for another tag", func(e *updateTestEnv) (*url.URL, string, []byte) {
			u, tag := newInfo(e)
			e.serveBody(u.Path+".minisig", e.sign(bin, goodComment(testOldTag)))
			return u, tag, bin
		}},
		{"comment without asset", func(e *updateTestEnv) (*url.URL, string, []byte) {
			u, tag := newInfo(e)
			e.serveBody(u.Path+".minisig", e.sign(bin, tag))
			return u, tag, bin
		}},
		{"older release", func(e *updateTestEnv) (*url.URL, string, []byte) {
			u := e.defaultBinaryURL(testOldTag)
			e.serveBody(u.Path+".minisig", e.sign(bin, goodComment(testOldTag)))
			return u, testOldTag, bin
		}},
		{"current release", func(e *updateTestEnv) (*url.URL, string, []byte) {
			tag := "RELEASE.2026-01-01T00-00-00Z"
			u := e.defaultBinaryURL(tag)
			e.serveBody(u.Path+".minisig", e.sign(bin, goodComment(tag)))
			return u, tag, bin
		}},
		{"tag that is no release tag", func(e *updateTestEnv) (*url.URL, string, []byte) {
			tag := "RELEASE.2026-06-01T00-00-00Z.aursu/../x"
			u := e.defaultBinaryURL(testNewTag)
			e.serveBody(u.Path+".minisig", e.sign(bin, goodComment(tag)))
			return u, tag, bin
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newUpdateTestEnv(t)
			u, tag, payload := tc.setup(e)
			if err := e.verify(u, payload, tag); err == nil {
				t.Fatal("verification succeeded, want an error")
			}
			if e.prepares.Load() != 0 {
				t.Fatal("a rejected binary was staged")
			}
			e.expectNoStagedCommit()
		})
	}
}

func TestUpdateSignatureKeyFailsClosed(t *testing.T) {
	_, otherPriv, _ := minisign.GenerateKey(rand.Reader)
	otherPub := otherPriv.Public().(minisign.PublicKey)
	for _, key := range []string{" ", "\t\n", "not-a-key", "RWTooShort", otherPub.String()} {
		t.Run(strconv.Quote(key), func(t *testing.T) {
			e := newUpdateTestEnv(t)
			t.Setenv(envMinisignPubKey, key)
			bin := []byte("bin")
			e.serveBody(e.defaultBinaryPath(testNewTag)+".minisig", e.sign(bin, goodComment(testNewTag)))
			if err := e.verify(e.defaultBinaryURL(testNewTag), bin, testNewTag); err == nil {
				t.Fatalf("verification passed with key %q", key)
			}
			if e.prepares.Load() != 0 {
				t.Fatal("binary staged without a valid key")
			}
			e.expectNoStagedCommit()
		})
	}
}

func TestCommitBinaryStaging(t *testing.T) {
	bin := []byte("staged")
	t.Run("never verified", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.expectNoStagedCommit()
	})
	t.Run("failed verify clears the earlier one", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		if err := e.verify(e.defaultBinaryURL(testNewTag), []byte("tampered"), testNewTag); err == nil {
			t.Fatal("tampered binary verified")
		}
		e.expectNoStagedCommit()
	})
	t.Run("refused verify clears the earlier one", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		if err := e.verify(e.defaultBinaryURL(testOldTag), bin, testOldTag); err == nil {
			t.Fatal("older release verified")
		}
		e.expectNoStagedCommit()
	})
	t.Run("expired", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		e.now = e.now.Add(11 * time.Minute)
		e.expectNoStagedCommit()
	})
	t.Run("fresh", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		e.now = e.now.Add(9 * time.Minute)
		if err := e.commit(); err != nil {
			t.Fatalf("commit within the window: %v", err)
		}
	})
	t.Run("twice", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		if err := e.commit(); err != nil {
			t.Fatal(err)
		}
		e.expectNoStagedCommit()
	})
	t.Run("refused after the window clears it", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		e.now = e.now.Add(11 * time.Minute)
		e.expectNoStagedCommit()
		e.now = e.now.Add(-10 * time.Minute)
		e.expectNoStagedCommit()
	})
}

func TestInplaceUpdateDisabledHelpers(t *testing.T) {
	e := newUpdateTestEnv(t)
	bin := []byte("bin")
	e.stageGood(bin)
	hits := e.srvHits.Load()
	prepares := e.prepares.Load()

	globalInplaceUpdateDisabled = true
	if err := e.verify(e.defaultBinaryURL(testNewTag), bin, testNewTag); err == nil {
		t.Error("verifyBinary ran with updates disabled")
	}
	if err := e.commit(); err == nil {
		t.Error("commitBinary ran with updates disabled")
	}
	if e.srvHits.Load() != hits || e.prepares.Load() != prepares {
		t.Error("a disabled verifyBinary did I/O")
	}
	if e.commits.Load() != 0 {
		t.Error("a disabled commitBinary committed")
	}
}

func TestInplaceUpdateDisabledPeerHandlers(t *testing.T) {
	e := newUpdateTestEnv(t)
	globalActiveCred = auth.Credentials{AccessKey: "updtestaccess", SecretKey: "updtestsecretkey1"}
	token, err := authenticateNode(globalActiveCred.AccessKey, globalActiveCred.SecretKey)
	if err != nil {
		t.Fatal(err)
	}
	call := func(h func(http.ResponseWriter, *http.Request), target string, body io.Reader) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, target, body)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Minio-Time", strconv.FormatInt(time.Now().UnixNano(), 10))
		if err := req.ParseForm(); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		h(rec, req)
		return rec
	}
	s := &peerRESTServer{}

	e.stageGood([]byte("bin"))
	globalInplaceUpdateDisabled = true
	hits, prepares := e.srvHits.Load(), e.prepares.Load()

	q := url.Values{
		peerRESTURL:         {e.defaultBinaryURL(testNewTag).String()},
		peerRESTSha256Sum:   {"00"},
		peerRESTReleaseInfo: {"minio." + testNewTag},
	}
	rec := call(s.VerifyBinaryHandler, "/verifybinary?"+q.Encode(), strings.NewReader("not zstd"))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "disabled") {
		t.Errorf("VerifyBinaryHandler: want a refusal naming the setting, got %d %q", rec.Code, rec.Body.String())
	}
	if e.srvHits.Load() != hits || e.prepares.Load() != prepares {
		t.Error("VerifyBinaryHandler did I/O while updates are disabled")
	}

	rec = call(s.CommitBinaryHandler, "/commitbinary", nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "disabled") {
		t.Errorf("CommitBinaryHandler: want a refusal naming the setting, got %d %q", rec.Code, rec.Body.String())
	}
	if e.commits.Load() != 0 {
		t.Error("CommitBinaryHandler committed while updates are disabled")
	}

	// The abort handler refuses too, and leaves the record alone.
	rec = call(s.AbortBinaryHandler, "/abortbinary?"+url.Values{peerRESTOpID: {testOpID}}.Encode(), nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "disabled") {
		t.Errorf("AbortBinaryHandler: want a refusal naming the setting, got %d %q", rec.Code, rec.Body.String())
	}
	if peekStaged() == nil {
		t.Error("AbortBinaryHandler dropped the record while updates are disabled")
	}
}

func TestUpdateMirrorURLPolicy(t *testing.T) {
	t.Setenv(envUpdateMirrorURLs, " https://mirror.example.com/minio/release , https://other.example.org:9443/dl/ ,")
	allowed := []string{
		minioReleaseInfoURL,
		"https://mirror.example.com/minio/release/linux-amd64/minio.sha256sum",
		"https://MIRROR.example.com/minio/release/minio.sha256sum",
		"https://other.example.org:9443/dl/x",
	}
	for _, s := range allowed {
		if _, err := parseUpdateURL(s); err != nil {
			t.Errorf("%s refused: %v", s, err)
		}
	}
	refused := []string{
		minioReleaseWindowsInfoURL,
		minioReleaseInfoURL + "?x=1",
		"http://mirror.example.com/minio/release/x",
		"https://user:pw@mirror.example.com/minio/release/x",
		"https://mirror.example.com/minio/release/x?a=b",
		"https://mirror.example.com/minio/release/x#f",
		"https://mirror.example.com/minio/releasex/x",
		"https://mirror.example.com/minio/release/../evil",
		"https://mirror.example.com/minio/release/%2e%2e/evil",
		"https://mirror.example.com/minio/release/..%2fevil",
		"https://mirror.example.com/minio/release/..%5C..%5Cevil/minio.sha256sum",
		"https://mirror.example.com/minio/release/a%5Cb",
		"https://mirror.example.com/minio",
		"https://mirror.example.com:8443/minio/release/x",
		"https://evil.example.com/minio/release/x",
		"https://other.example.org/dl/x",
		"https://mirror.example.com.evil.com/minio/release/x",
		"ftp://mirror.example.com/minio/release/x",
		"file:///etc/passwd",
		"https://github.com/aursu/minio/releases/download/x",
		"not a url \x7f",
	}
	for _, s := range refused {
		if u, err := parseUpdateURL(s); err == nil {
			t.Errorf("%q accepted as %v", s, u)
		}
	}

	t.Setenv(envUpdateMirrorURLs, "")
	if _, err := parseUpdateURL("https://mirror.example.com/minio/release/x"); err == nil {
		t.Error("an arbitrary https URL was accepted without a configured mirror")
	}
}

func TestUpdateMirrorInvalidConfig(t *testing.T) {
	for _, cfg := range []string{
		"http://mirror.example.com/minio/release",
		"mirror.example.com/minio/release",
		"://bad",
		"https://u:p@mirror.example.com/minio",
		"https://mirror.example.com/minio?q=1",
		"https://mirror.example.com/a/../b",
		"https://ok.example.com/a, http://bad.example.com/",
	} {
		t.Setenv(envUpdateMirrorURLs, cfg)
		if _, err := parseUpdateURL("https://ok.example.com/a/x"); err == nil {
			t.Errorf("mirror list %q accepted", cfg)
		}
		if err := validateUpdateBinaryURL(mustParseURL(t, "https://ok.example.com/a/minio."+testNewTag)); err == nil {
			t.Errorf("binary URL accepted with mirror list %q", cfg)
		}
	}
}

func mustParseURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestUpdateMirrorBinaryURLPolicy(t *testing.T) {
	t.Setenv(envUpdateMirrorURLs, "https://mirror.example.com/minio/release")
	good := MinioReleaseDownloadURL + testNewTag + "/minio-" + minioOSARCH
	for _, s := range []string{
		good,
		"https://mirror.example.com/minio/release/linux-amd64/minio." + testNewTag,
	} {
		if err := validateUpdateBinaryURL(mustParseURL(t, s)); err != nil {
			t.Errorf("%s refused: %v", s, err)
		}
	}
	for _, s := range []string{
		MinioReleaseDownloadURL + testNewTag + "/minio-plan9-mips64",
		MinioReleaseDownloadURL + "RELEASE.bad/minio-" + minioOSARCH,
		MinioReleaseDownloadURL + testNewTag + "/extra/minio-" + minioOSARCH,
		MinioReleaseDownloadURL + testNewTag + "/../x/minio-" + minioOSARCH,
		MinioReleaseDownloadURL + testNewTag + "/minio-" + minioOSARCH + "?x=1",
		"http://github.com/aursu/minio/releases/download/" + testNewTag + "/minio-" + minioOSARCH,
		"https://evil.example.com/aursu/minio/releases/download/" + testNewTag + "/minio-" + minioOSARCH,
		"https://mirror.example.com/minio/other/x",
		"https://mirror.example.com/minio/release/../x",
	} {
		if err := validateUpdateBinaryURL(mustParseURL(t, s)); err == nil {
			t.Errorf("%s accepted", s)
		}
	}

	t.Setenv(envUpdateMirrorURLs, "")
	if err := validateUpdateBinaryURL(mustParseURL(t, "https://mirror.example.com/minio/release/x")); err == nil {
		t.Error("binary URL accepted without a configured mirror")
	}
}

func TestUpdateMirrorPeerRefusesForeignBinaryURL(t *testing.T) {
	e := newUpdateTestEnv(t)
	bin := []byte("bin")
	u := mustParseURL(t, e.other.URL+"/dl/"+testNewTag+"/minio-"+minioOSARCH)
	if err := e.verify(u, bin, testNewTag); err == nil {
		t.Fatal("verifyBinary accepted a binary URL outside the allowlist")
	}
	if e.oHits.Load() != 0 {
		t.Fatal("a disallowed host was contacted")
	}
	e.expectNoStagedCommit()
}

func TestUpdateMirrorRedirects(t *testing.T) {
	infoPath := "/feed/minio.sha256sum"
	t.Run("metadata of the default feed", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.redirect(infoPath, e.other.URL+"/x")
		if _, err := downloadReleaseURL(mustParseURL(t, minioReleaseInfoURL), time.Second, ""); err == nil {
			t.Fatal("redirect to a foreign host followed")
		}
		if e.oHits.Load() != 0 {
			t.Fatal("foreign host contacted")
		}
	})
	t.Run("binary of the default feed", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.redirect(e.defaultBinaryPath(testNewTag), e.other.URL+"/x")
		if _, _, err := downloadBinary(e.defaultBinaryURL(testNewTag), ""); err == nil {
			t.Fatal("redirect to a foreign host followed")
		}
		if e.oHits.Load() != 0 {
			t.Fatal("foreign host contacted")
		}
	})
	t.Run("signature of the default feed", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		bin := []byte("bin")
		e.redirect(e.defaultBinaryPath(testNewTag)+".minisig", e.other.URL+"/sig")
		if err := e.verify(e.defaultBinaryURL(testNewTag), bin, testNewTag); err == nil {
			t.Fatal("verification followed a foreign redirect")
		}
		if e.oHits.Load() != 0 {
			t.Fatal("foreign host contacted")
		}
	})
	t.Run("signature redirected to a plain http server", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		var plainHits atomic.Int64
		plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { plainHits.Add(1) }))
		defer plain.Close()
		e.redirect(e.defaultBinaryPath(testNewTag)+".minisig", plain.URL+"/sig")
		if err := e.verify(e.defaultBinaryURL(testNewTag), []byte("bin"), testNewTag); err == nil {
			t.Fatal("verification followed a redirect to http")
		}
		if plainHits.Load() != 0 {
			t.Fatal("plain http host contacted")
		}
	})
	t.Run("mirror leaves its prefix", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		t.Setenv(envUpdateMirrorURLs, e.srv.URL+"/mirror/")
		e.redirect("/mirror/info", e.other.URL+"/x")
		if _, err := downloadReleaseURL(mustParseURL(t, e.srv.URL+"/mirror/info"), time.Second, ""); err == nil {
			t.Fatal("mirror redirect to a foreign host followed")
		}
		e.redirect("/mirror/info2", e.srv.URL+"/elsewhere")
		if _, err := downloadReleaseURL(mustParseURL(t, e.srv.URL+"/mirror/info2"), time.Second, ""); err == nil {
			t.Fatal("mirror redirect outside the prefix followed")
		}
		if e.oHits.Load() != 0 || e.hitsOn("/elsewhere") != 0 {
			t.Fatal("a target outside the mirror was contacted")
		}
	})
	t.Run("redirect cap", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		t.Setenv(envUpdateMirrorURLs, e.srv.URL+"/mirror/")
		e.redirect("/mirror/loop", e.srv.URL+"/mirror/loop")
		if _, err := downloadReleaseURL(mustParseURL(t, e.srv.URL+"/mirror/loop"), time.Second, ""); err == nil {
			t.Fatal("endless redirects followed")
		}
		if n := e.hitsOn("/mirror/loop"); n > 10 {
			t.Fatalf("followed %d requests, cap is 10", n)
		}
	})
	t.Run("same host redirects still work", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.redirect(infoPath, e.srv.URL+"/feed/real")
		e.serveBody("/feed/real", []byte("data"))
		got, err := downloadReleaseURL(mustParseURL(t, minioReleaseInfoURL), time.Second, "")
		if err != nil || got != "data" {
			t.Fatalf("got %q, %v", got, err)
		}
		t.Setenv(envUpdateMirrorURLs, e.srv.URL+"/mirror/")
		e.redirect("/mirror/a", e.srv.URL+"/mirror/b")
		e.serveBody("/mirror/b", []byte("mirrored"))
		got, err = downloadReleaseURL(mustParseURL(t, e.srv.URL+"/mirror/a"), time.Second, "")
		if err != nil || got != "mirrored" {
			t.Fatalf("got %q, %v", got, err)
		}
	})
}

func TestServerUpdateV2AllOrNone(t *testing.T) {
	st := func(host, errMsg string) madmin.ServerPeerUpdateStatus {
		s := madmin.ServerPeerUpdateStatus{Host: host, Err: errMsg, CurrentVersion: "v0"}
		if errMsg == "" {
			s.UpdatedVersion = "2026-06-01T00-00-00Z"
		}
		return s
	}
	mixed := map[string]madmin.ServerPeerUpdateStatus{
		"local": st("local", ""),
		"peer1": st("peer1", "signature verification failed"),
		"peer2": st("peer2", ""),
	}
	if n := abortUnlessUnanimous(mixed); n != 1 {
		t.Fatalf("expected 1 failed node, got %d", n)
	}
	if mixed["peer1"].Err != "signature verification failed" {
		t.Errorf("the failing node lost its own error: %q", mixed["peer1"].Err)
	}
	for _, h := range []string{"local", "peer2"} {
		if got, want := mixed[h].Err, "update aborted: verification failed on 1 node(s)"; got != want {
			t.Errorf("%s: error %q, want %q", h, got, want)
		}
		if mixed[h].UpdatedVersion != "" {
			t.Errorf("%s still reports an updated version", h)
		}
	}

	ok := map[string]madmin.ServerPeerUpdateStatus{"local": st("local", ""), "peer1": st("peer1", "")}
	if n := abortUnlessUnanimous(ok); n != 0 {
		t.Fatalf("expected no failures, got %d", n)
	}
	for h, r := range ok {
		if r.Err != "" || r.UpdatedVersion == "" {
			t.Errorf("%s changed although every node verified: %+v", h, r)
		}
	}
}
