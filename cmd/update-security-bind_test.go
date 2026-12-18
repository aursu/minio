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
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aead.dev/minisign"
	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio/internal/auth"
	"github.com/minio/pkg/v3/env"
	xnet "github.com/minio/pkg/v3/net"
)

func sum256(b []byte) []byte {
	s := sha256.Sum256(b)
	return s[:]
}

func (e *updateTestEnv) stagedFile() string {
	return filepath.Join(filepath.Dir(e.target), "."+filepath.Base(e.target)+".new")
}

func TestCommitBinaryBinding(t *testing.T) {
	bin := []byte("the verified binary")

	t.Run("end to end with the real selfupdate", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		if got := e.targetContent(); got != testOldBinary {
			t.Fatalf("verification touched the target: %q", got)
		}
		if err := commitBinary(testOpID, testNewTag, sum256(bin)); err != nil {
			t.Fatalf("commit of the verified binary: %v", err)
		}
		if got := e.targetContent(); got != string(bin) {
			t.Fatalf("target holds %q, want the verified binary", got)
		}
	})
	t.Run("mismatched tag", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		if err := commitBinary(testOpID, testOldTag, sum256(bin)); err == nil {
			t.Fatal("committed under another tag")
		}
		if e.commits.Load() != 0 || e.targetContent() != testOldBinary {
			t.Fatal("the target changed")
		}
		// The failed attempt consumed the record.
		if err := commitBinary(testOpID, testNewTag, sum256(bin)); err == nil {
			t.Fatal("a refused attempt left the record committable")
		}
	})
	t.Run("mismatched checksum", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		if err := commitBinary(testOpID, testNewTag, sum256([]byte("another binary"))); err == nil {
			t.Fatal("committed under another checksum")
		}
		if e.commits.Load() != 0 || e.targetContent() != testOldBinary {
			t.Fatal("the target changed")
		}
		if err := commitBinary(testOpID, testNewTag, sum256(bin)); err == nil {
			t.Fatal("a refused attempt left the record committable")
		}
	})
	t.Run("staged file replaced after verification", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		if err := os.WriteFile(e.stagedFile(), []byte("evil"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := commitBinary(testOpID, testNewTag, sum256(bin)); err == nil {
			t.Fatal("committed a staged file that changed after verification")
		}
		if e.commits.Load() != 0 || e.targetContent() != testOldBinary {
			t.Fatal("the target changed")
		}
	})
	t.Run("staged file removed", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		if err := os.Remove(e.stagedFile()); err != nil {
			t.Fatal(err)
		}
		if err := commitBinary(testOpID, testNewTag, sum256(bin)); err == nil {
			t.Fatal("committed without a staged file")
		}
	})
}

func TestVerifyBinaryChecksumMismatchReal(t *testing.T) {
	e := newUpdateTestEnv(t)
	bin := []byte("signed binary")
	e.serveBody(e.defaultBinaryPath(testNewTag)+".minisig", e.sign(bin, goodComment(testNewTag)))
	// The signature is valid; the metadata promises other bytes.
	wrong := sum256([]byte("what the metadata says"))
	err := verifyBinary(testOpID, e.defaultBinaryURL(testNewTag), wrong, "minio."+testNewTag, "", bytes.NewReader(bin))
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("want a checksum failure, got %v", err)
	}
	if e.prepares.Load() != 1 {
		t.Fatalf("the real PrepareAndCheckBinary must have run, ran %d times", e.prepares.Load())
	}
	if _, err := os.Stat(e.stagedFile()); err == nil {
		t.Fatal("a binary with a wrong checksum was staged")
	}
	if err := commitBinary(testOpID, testNewTag, wrong); err == nil {
		t.Fatal("commit succeeded after a failed verification")
	}
}

func TestVerifyBinaryOverlap(t *testing.T) {
	bin := []byte("first operation")
	t.Run("a verify that loses the race keeps the record", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		updateInProgress.Store(1)
		err := e.verify(e.defaultBinaryURL(testNewTag), []byte("second operation"), testNewTag)
		updateInProgress.Store(0)
		if err == nil || !strings.Contains(err.Error(), "in progress") {
			t.Fatalf("want an in-progress refusal, got %v", err)
		}
		if !stagedUpdateMatches(testOpID, testNewTag, sum256(bin)) {
			t.Fatal("the losing verify wiped the first operation's record")
		}
	})
	t.Run("a commit that loses the race keeps the record", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		updateInProgress.Store(1)
		err := commitBinary(testOpID, testNewTag, sum256(bin))
		updateInProgress.Store(0)
		if err == nil {
			t.Fatal("commit ran while an operation was in progress")
		}
		if !stagedUpdateMatches(testOpID, testNewTag, sum256(bin)) {
			t.Fatal("the losing commit consumed the record")
		}
		if err := commitBinary(testOpID, testNewTag, sum256(bin)); err != nil {
			t.Fatalf("commit after the race: %v", err)
		}
	})
	t.Run("the winning verify replaces the record", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.stageGood(bin)
		other := []byte("replacement")
		e.serveBody(e.defaultBinaryPath(testNewTag)+".minisig", e.sign(other, goodComment(testNewTag)))
		if err := e.verify(e.defaultBinaryURL(testNewTag), other, testNewTag); err != nil {
			t.Fatal(err)
		}
		if stagedUpdateMatches(testOpID, testNewTag, sum256(bin)) || !stagedUpdateMatches(testOpID, testNewTag, sum256(other)) {
			t.Fatal("the record does not follow the last verification")
		}
	})
}

func TestServerUpdateAdminLock(t *testing.T) {
	unlock, ok := tryLockAdminUpdate()
	if !ok {
		t.Fatal("free lock refused")
	}
	if _, ok2 := tryLockAdminUpdate(); ok2 {
		t.Fatal("a second operation got the lock")
	}
	unlock()
	unlock2, ok := tryLockAdminUpdate()
	if !ok {
		t.Fatal("released lock refused")
	}
	unlock2()
}

func TestServerUpdateV2Decision(t *testing.T) {
	const local = "local:9000"
	st := func(host, errMsg string) madmin.ServerPeerUpdateStatus {
		s := madmin.ServerPeerUpdateStatus{Host: host, Err: errMsg, CurrentVersion: "v0"}
		if errMsg == "" {
			s.UpdatedVersion = "2026-06-01T00-00-00Z"
		}
		return s
	}
	cases := []struct {
		name       string
		results    map[string]madmin.ServerPeerUpdateStatus
		dryRun     bool
		localOK    bool
		wantCommit bool
		wantLocal  string
	}{
		{
			name:       "everyone verified",
			results:    map[string]madmin.ServerPeerUpdateStatus{local: st(local, ""), "b:9000": st("b:9000", ""), "c:9000": st("c:9000", "")},
			localOK:    true,
			wantCommit: true,
		},
		{
			name:      "one peer failed: the others are told to abort",
			results:   map[string]madmin.ServerPeerUpdateStatus{local: st(local, ""), "b:9000": st("b:9000", "bad signature"), "c:9000": st("c:9000", "")},
			localOK:   true,
			wantLocal: "update aborted: verification failed on 1 node(s)",
		},
		{
			name:      "local verification failed",
			results:   map[string]madmin.ServerPeerUpdateStatus{local: st(local, "bad signature"), "b:9000": st("b:9000", ""), "c:9000": st("c:9000", "")},
			localOK:   true,
			wantLocal: "bad signature",
		},
		{
			name:    "dry run drops every staged record",
			results: map[string]madmin.ServerPeerUpdateStatus{local: st(local, ""), "b:9000": st("b:9000", ""), "c:9000": st("c:9000", "")},
			dryRun:  true,
			localOK: true,
		},
		{
			name:      "local record no longer matches",
			results:   map[string]madmin.ServerPeerUpdateStatus{local: st(local, ""), "b:9000": st("b:9000", ""), "c:9000": st("c:9000", "")},
			localOK:   false,
			wantLocal: "staged update no longer matches the verified release",
		},
		{
			name:       "single node",
			results:    map[string]madmin.ServerPeerUpdateStatus{local: st(local, "")},
			localOK:    true,
			wantCommit: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := decideUpdateV2(tc.results, local, tc.dryRun, tc.localOK)
			if d.commit != tc.wantCommit {
				t.Errorf("commit = %v, want %v", d.commit, tc.wantCommit)
			}
			if tc.wantLocal != "" && tc.results[local].Err != tc.wantLocal {
				t.Errorf("local error = %q, want %q", tc.results[local].Err, tc.wantLocal)
			}
			if tc.wantCommit {
				for h, r := range tc.results {
					if r.Err != "" {
						t.Errorf("%s carries %q although every node verified", h, r.Err)
					}
				}
			} else {
				for h, r := range tc.results {
					if r.Err == "" && !tc.dryRun {
						t.Errorf("%s still looks successful although nothing is committed", h)
					}
				}
			}
		})
	}
}

// peerCall runs a peer REST handler the way the peer router does.
func peerCall(t *testing.T, h func(http.ResponseWriter, *http.Request), target string, body *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	token, err := authenticateNode(globalActiveCred.AccessKey, globalActiveCred.SecretKey)
	if err != nil {
		t.Fatal(err)
	}
	body.Header.Set("Authorization", "Bearer "+token)
	body.Header.Set("X-Minio-Time", strconv.FormatInt(time.Now().UnixNano(), 10))
	if err := body.ParseForm(); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h(rec, body)
	return rec
}

func setPeerTestCred() {
	globalActiveCred = auth.Credentials{AccessKey: "updtestaccess", SecretKey: "updtestsecretkey1"}
}

func TestCommitBinaryPeerHandler(t *testing.T) {
	e := newUpdateTestEnv(t)
	setPeerTestCred()
	s := &peerRESTServer{}
	bin := []byte("peer binary")
	commitReqRaw := func(q url.Values) *httptest.ResponseRecorder {
		return peerCall(t, s.CommitBinaryHandler, "", httptest.NewRequest(http.MethodPost, "/commitbinary?"+q.Encode(), nil))
	}
	// commitReq names the operation of stageGood unless the case says otherwise.
	commitReq := func(q url.Values) *httptest.ResponseRecorder {
		if q.Get(peerRESTOpID) == "" {
			q = maps.Clone(q)
			q.Set(peerRESTOpID, testOpID)
		}
		return commitReqRaw(q)
	}
	good := url.Values{
		peerRESTReleaseInfo: {"minio." + testNewTag},
		peerRESTSha256Sum:   {hex.EncodeToString(sum256(bin))},
	}

	for name, q := range map[string]url.Values{
		"no parameters (older coordinator)": nil,
		"no operation id":                   {peerRESTReleaseInfo: {"minio." + testNewTag}, peerRESTSha256Sum: {hex.EncodeToString(sum256(bin))}},
		"malformed operation id":            {peerRESTOpID: {"zz"}, peerRESTReleaseInfo: {"minio." + testNewTag}, peerRESTSha256Sum: {hex.EncodeToString(sum256(bin))}},
		"no sha256":                         {peerRESTReleaseInfo: {"minio." + testNewTag}},
		"no release":                        {peerRESTSha256Sum: good[peerRESTSha256Sum]},
		"malformed sha256":                  {peerRESTReleaseInfo: {"minio." + testNewTag}, peerRESTSha256Sum: {"zz"}},
		"short sha256":                      {peerRESTReleaseInfo: {"minio." + testNewTag}, peerRESTSha256Sum: {"00"}},
		"malformed release":                 {peerRESTReleaseInfo: {"minio.RELEASE.x/../y"}, peerRESTSha256Sum: good[peerRESTSha256Sum]},
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			e.stageGood(bin)
			var rec *httptest.ResponseRecorder
			if strings.HasPrefix(name, "no operation id") || strings.HasPrefix(name, "no parameters") || strings.HasPrefix(name, "malformed operation") {
				rec = commitReqRaw(q)
			} else {
				rec = commitReq(q)
			}
			if rec.Code != http.StatusForbidden || rec.Body.Len() == 0 {
				t.Fatalf("want a refusal with a message, got %d %q", rec.Code, rec.Body.String())
			}
			if e.commits.Load() != 0 || e.targetContent() != testOldBinary {
				t.Fatal("the binary was committed")
			}
			if !stagedUpdateMatches(testOpID, testNewTag, sum256(bin)) {
				t.Fatal("a malformed request consumed the staged record")
			}
		})
	}

	t.Run("refuses another release", func(t *testing.T) {
		e.stageGood(bin)
		q := url.Values{peerRESTReleaseInfo: {"minio." + testOldTag}, peerRESTSha256Sum: good[peerRESTSha256Sum]}
		if rec := commitReq(q); rec.Code != http.StatusForbidden {
			t.Fatalf("committed under another tag: %d", rec.Code)
		}
		if e.commits.Load() != 0 {
			t.Fatal("committed")
		}
	})
	t.Run("refuses another checksum", func(t *testing.T) {
		e.stageGood(bin)
		q := url.Values{peerRESTReleaseInfo: good[peerRESTReleaseInfo], peerRESTSha256Sum: {hex.EncodeToString(sum256([]byte("x")))}}
		if rec := commitReq(q); rec.Code != http.StatusForbidden {
			t.Fatalf("committed under another checksum: %d", rec.Code)
		}
		if e.commits.Load() != 0 {
			t.Fatal("committed")
		}
	})
	t.Run("refuses another operation id", func(t *testing.T) {
		e.stageGood(bin)
		if rec := commitReq(url.Values{peerRESTOpID: {testOpID2}, peerRESTReleaseInfo: good[peerRESTReleaseInfo], peerRESTSha256Sum: good[peerRESTSha256Sum]}); rec.Code != http.StatusForbidden {
			t.Fatalf("committed under another operation: %d", rec.Code)
		}
		if e.commits.Load() != 0 || e.targetContent() != testOldBinary {
			t.Fatal("the binary was committed")
		}
	})
	t.Run("the abort-shaped request never commits", func(t *testing.T) {
		// What a peer still on the previous version would do with an abort
		// is not reproducible here; this pins the new contract instead: the
		// abort has a route of its own and carries nothing a commit accepts.
		if peerRESTMethodAbortBinary == peerRESTMethodCommitBinary {
			t.Fatal("abort and commit share a route")
		}
		e.stageGood(bin)
		if rec := commitReqRaw(url.Values{peerRESTOpID: {testOpID}}); rec.Code != http.StatusForbidden {
			t.Fatalf("commit handler accepted an abort-shaped request: %d", rec.Code)
		}
		if e.commits.Load() != 0 || e.targetContent() != testOldBinary {
			t.Fatal("the binary was committed")
		}
	})
	t.Run("the matching request commits", func(t *testing.T) {
		e.stageGood(bin)
		if rec := commitReq(good); rec.Code != http.StatusOK {
			t.Fatalf("commit: %d %q", rec.Code, rec.Body.String())
		}
		if e.targetContent() != string(bin) {
			t.Fatal("the verified binary is not in place")
		}
	})
}

// trackedBody records whether anybody read it.
type trackedBody struct{ read atomic.Bool }

func (b *trackedBody) Read(p []byte) (int, error) {
	b.read.Store(true)
	return 0, os.ErrClosed
}

func TestVerifyBinaryPeerHandlerChecksBeforeDecoding(t *testing.T) {
	e := newUpdateTestEnv(t)
	setPeerTestCred()
	s := &peerRESTServer{}
	foreign := e.other.URL + "/dl/" + testNewTag + "/minio-" + minioOSARCH
	cases := []struct{ name, url, release string }{
		{"foreign URL", foreign, "minio." + testNewTag},
		{"not a release tag", e.defaultBinaryURL(testNewTag).String(), "minio.RELEASE.nope"},
		{"older release", e.defaultBinaryURL(testOldTag).String(), "minio." + testOldTag},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := &trackedBody{}
			q := url.Values{
				peerRESTOpID:        {testOpID},
				peerRESTURL:         {tc.url},
				peerRESTSha256Sum:   {hex.EncodeToString(sum256([]byte("x")))},
				peerRESTReleaseInfo: {tc.release},
			}
			req := httptest.NewRequest(http.MethodPost, "/verifybinary?"+q.Encode(), body)
			req.ContentLength = 16
			rec := peerCall(t, s.VerifyBinaryHandler, "", req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("want a refusal, got %d %q", rec.Code, rec.Body.String())
			}
			time.Sleep(50 * time.Millisecond)
			if body.read.Load() {
				t.Fatal("the request body was read before the refusal")
			}
			if e.oHits.Load() != 0 || e.srvHits.Load() != 0 {
				t.Fatal("a refused request caused network I/O")
			}
		})
	}
}

func TestVerifyBinaryRefusesUnrecognizedRunningVersion(t *testing.T) {
	e := newUpdateTestEnv(t)
	currentReleaseTime = timeSentinel
	if err := e.verify(e.defaultBinaryURL(testNewTag), []byte("bin"), testNewTag); err == nil {
		t.Fatal("verifyBinary accepted an update with an unrecognized running version")
	}
	if e.srvHits.Load() != 0 {
		t.Fatal("I/O before the refusal")
	}
}

func TestInplaceUpdateDownloadBinaryDisabled(t *testing.T) {
	e := newUpdateTestEnv(t)
	globalInplaceUpdateDisabled = true
	if _, _, err := downloadBinary(e.defaultBinaryURL(testNewTag), ""); err == nil {
		t.Fatal("downloadBinary ran with updates disabled")
	}
	if e.srvHits.Load() != 0 {
		t.Fatal("downloadBinary did I/O with updates disabled")
	}
}

func TestUpdateMirrorWindowsDefaultFeedRefused(t *testing.T) {
	e := newUpdateTestEnv(t)
	_, err := parseUpdateURL(minioReleaseWindowsInfoURL)
	if err == nil || !strings.Contains(err.Error(), "no signed Windows release binaries") {
		t.Fatalf("want the Windows refusal, got %v", err)
	}
	if e.srvHits.Load() != 0 {
		t.Fatal("I/O before the refusal")
	}
	// A mirror keeps working on every platform.
	t.Setenv(envUpdateMirrorURLs, "https://mirror.example.com/minio")
	if _, err := parseUpdateURL("https://mirror.example.com/minio/windows-amd64/minio.exe.sha256sum"); err != nil {
		t.Fatalf("mirror refused: %v", err)
	}
}

func TestUpdateMirrorRedirectsGitHubHosts(t *testing.T) {
	t.Run("a listed host is followed under its path prefix only", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		otherHost := strings.TrimPrefix(e.other.URL, "https://")
		updateGitHubHosts = map[string]string{otherHost: "/ok/"}
		e.redirect("/feed/minio.sha256sum", e.other.URL+"/bad/x")
		if _, err := downloadReleaseURL(mustParseURL(t, minioReleaseInfoURL), time.Second, ""); err == nil {
			t.Fatal("redirect outside the path prefix followed")
		}
		if e.oHits.Load() != 0 {
			t.Fatal("a path outside the prefix was contacted")
		}
		e.redirect("/feed/minio.sha256sum", e.other.URL+"/ok/x")
		got, err := downloadReleaseURL(mustParseURL(t, minioReleaseInfoURL), time.Second, "")
		if err != nil || got != "other" {
			t.Fatalf("redirect to a listed host: %q, %v", got, err)
		}
	})
	t.Run("an unlisted host is refused", func(t *testing.T) {
		e := newUpdateTestEnv(t)
		e.redirect("/feed/minio.sha256sum", e.other.URL+"/ok/x")
		if _, err := downloadReleaseURL(mustParseURL(t, minioReleaseInfoURL), time.Second, ""); err == nil {
			t.Fatal("redirect to an unlisted host followed")
		}
		if e.oHits.Load() != 0 {
			t.Fatal("an unlisted host was contacted")
		}
	})
}

func TestUpdateMirrorRedirectPolicy(t *testing.T) {
	const origin = "github.com"
	rel := "/aursu/minio/releases/download/" + testNewTag + "/minio-" + minioOSARCH
	cases := []struct {
		target string
		ok     bool
	}{
		{"https://github.com" + rel, true},
		{"https://github.com:443" + rel, true},
		{"https://GitHub.com" + rel, true},
		{"https://github.com:8443" + rel, false},
		{"https://github.com/other/repo/releases/download/x/minio", false},
		{"https://github.com/aursu/minio-evil/releases/download/x", false},
		{"https://github.com/aursu/minio/releases/download/../../../other/repo/x", false},
		{"https://github.com/aursu/minio/releases/download/%2e%2e/x", false},
		{"https://objects.githubusercontent.com/github-production-release-asset/1", true},
		{"https://release-assets.githubusercontent.com/x/y", true},
		{"https://objects.githubusercontent.com:8443/x", false},
		{"https://evil.example.com" + rel, false},
		{"http://github.com" + rel, false},
		{"https://user:pw@github.com" + rel, false},
	}
	for _, tc := range cases {
		err := checkUpdateRedirect(mustParseURL(t, tc.target), true, origin)
		if (err == nil) != tc.ok {
			t.Errorf("%s: accepted=%v, want %v (%v)", tc.target, err == nil, tc.ok, err)
		}
	}
	// A listed host never falls back to the origin-host rule.
	if err := checkUpdateRedirect(mustParseURL(t, "https://github.com/other/repo/x"), true, "github.com"); err == nil {
		t.Error("github.com origin allowed another repository")
	}
	// The feed's own host may redirect within the feed's path prefix only.
	feedPath := urlPathOf(MinioReleaseBaseURL)
	if feedPath == "" || feedPath == "/" {
		t.Fatalf("default feed has no path prefix: %q", feedPath)
	}
	for target, ok := range map[string]bool{
		"https://feed.example.com" + feedPath + "linux-amd64/minio.sha256sum": true,
		"https://feed.example.com/x":                                          false,
		"https://feed.example.com/":                                           false,
		"https://feed.example.com" + feedPath + "../x":                        false,
		"https://feed.example.com" + feedPath + "%2e%2e/x":                    false,
	} {
		err := checkUpdateRedirect(mustParseURL(t, target), true, "feed.example.com")
		if (err == nil) != ok {
			t.Errorf("same-origin redirect to %s: accepted=%v, want %v", target, err == nil, ok)
		}
	}
}

func TestUpdateSignatureKeyResolution(t *testing.T) {
	_, priv, _ := minisign.GenerateKey(rand.Reader)
	pub := priv.Public().(minisign.PublicKey)

	t.Run("unset means the default key", func(t *testing.T) {
		t.Setenv(envMinisignPubKey, "x")
		os.Unsetenv(envMinisignPubKey)
		pk, err := updateMinisignPubKey()
		if err != nil || pk.String() != defaultMinisignPubkey {
			t.Fatalf("got %v, %v", pk.String(), err)
		}
	})
	for _, v := range []string{"", " ", "\t\n", "garbage", "RWTooShort"} {
		t.Run("set to "+strconv.Quote(v)+" fails closed", func(t *testing.T) {
			t.Setenv(envMinisignPubKey, v)
			if pk, err := updateMinisignPubKey(); err == nil {
				t.Fatalf("accepted %q as %s", v, pk.String())
			}
		})
	}
	t.Run("a valid key is used, padded or not", func(t *testing.T) {
		t.Setenv(envMinisignPubKey, " "+pub.String()+" ")
		pk, err := updateMinisignPubKey()
		if err != nil || pk.String() != pub.String() {
			t.Fatalf("got %v, %v", pk.String(), err)
		}
	})
	t.Run("config validation switching env off changes nothing", func(t *testing.T) {
		unlock := env.LockSetEnv()
		env.SetEnvOff()
		defer func() { env.SetEnvOn(); unlock() }()

		t.Setenv(envMinisignPubKey, pub.String())
		pk, err := updateMinisignPubKey()
		if err != nil || pk.String() != pub.String() {
			t.Fatalf("env off: got %v, %v", pk.String(), err)
		}
		t.Setenv(envMinisignPubKey, "")
		if _, err := updateMinisignPubKey(); err == nil {
			t.Fatal("env off: an empty value fell back to the default key")
		}
	})
}

func TestWithNPeersThrottledSingleWorker(t *testing.T) {
	for _, wks := range []int{0, -3, 1} {
		ng := WithNPeersThrottled(3, wks)
		var ran atomic.Int64
		for i := range 3 {
			ng.Go(context.Background(), func() error {
				ran.Add(1)
				return nil
			}, i, xnet.Host{Name: "h" + strconv.Itoa(i)})
		}
		errs := ng.Wait()
		if len(errs) != 3 || ran.Load() != 3 {
			t.Fatalf("workers=%d: %d results, %d runs", wks, len(errs), ran.Load())
		}
	}
}

func TestDownloadReleaseDataEndlessBodyIsNotDrained(t *testing.T) {
	e := newUpdateTestEnv(t)
	maxUpdateBinarySize = 1 << 20
	done := make(chan struct{})
	e.route(e.defaultBinaryPath(testNewTag), func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		chunk := bytes.Repeat([]byte{'a'}, 32<<10)
		for {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	})
	start := time.Now()
	_, _, err := downloadBinary(e.defaultBinaryURL(testNewTag), "")
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("want a size refusal, got %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("downloadBinary took %v", d)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the endless response was still being read after the refusal")
	}
}

// adminUpdateRequest builds an update request signed with the root
// credentials, or unsigned.
func adminUpdateRequest(t *testing.T, updateURL string, v2, signed bool) *http.Request {
	t.Helper()
	q := url.Values{}
	q.Set("updateURL", updateURL)
	if v2 {
		q.Set("type", "2")
	}
	if signed {
		req, err := buildAdminRequest(q, http.MethodPost, "/update", 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	return httptest.NewRequest(http.MethodPost, adminPathPrefix+adminAPIVersionPrefix+"/update?"+q.Encode(), nil)
}

func TestServerUpdateHandlersRefuseBeforeIO(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	atb, err := prepareAdminErasureTestBed(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer atb.TearDown()
	e := newUpdateTestEnv(t)
	foreign := e.other.URL + "/feed/minio.sha256sum"

	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		atb.router.ServeHTTP(rec, req)
		return rec
	}
	noIO := func(t *testing.T) {
		t.Helper()
		if e.oHits.Load() != 0 || e.srvHits.Load() != 0 {
			t.Fatalf("network I/O happened: other=%d feed=%d", e.oHits.Load(), e.srvHits.Load())
		}
	}

	for _, v2 := range []bool{false, true} {
		name := map[bool]string{false: "V1", true: "V2"}[v2]
		t.Run(name+" MINIO_UPDATE=off", func(t *testing.T) {
			globalInplaceUpdateDisabled = true
			defer func() { globalInplaceUpdateDisabled = false }()
			rec := serve(adminUpdateRequest(t, foreign, v2, true))
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("want 405, got %d %q", rec.Code, rec.Body.String())
			}
			noIO(t)
		})
		t.Run(name+" disallowed updateURL", func(t *testing.T) {
			rec := serve(adminUpdateRequest(t, foreign, v2, true))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("want 400, got %d %q", rec.Code, rec.Body.String())
			}
			noIO(t)
		})
		t.Run(name+" authorization comes first", func(t *testing.T) {
			// With updates disabled an authorized request would get 405, so
			// a 403 can only come from the authorization check.
			globalInplaceUpdateDisabled = true
			defer func() { globalInplaceUpdateDisabled = false }()
			rec := serve(adminUpdateRequest(t, foreign, v2, false))
			if rec.Code != http.StatusForbidden {
				t.Fatalf("want 403 for an unsigned request, got %d %q", rec.Code, rec.Body.String())
			}
			noIO(t)
		})
		t.Run(name+" unrecognized running version", func(t *testing.T) {
			currentReleaseTime = timeSentinel
			defer func() { currentReleaseTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }()
			rec := serve(adminUpdateRequest(t, minioReleaseInfoURL, v2, true))
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("want 405, got %d %q", rec.Code, rec.Body.String())
			}
			noIO(t)
		})
		t.Run(name+" another update in progress", func(t *testing.T) {
			unlock, ok := tryLockAdminUpdate()
			if !ok {
				t.Fatal("lock not free")
			}
			rec := serve(adminUpdateRequest(t, minioReleaseInfoURL, v2, true))
			unlock()
			if rec.Code != http.StatusConflict {
				t.Fatalf("want 409, got %d %q", rec.Code, rec.Body.String())
			}
			noIO(t)
			// The lock is released by the handler that took it.
			rec = serve(adminUpdateRequest(t, foreign, v2, true))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("the lock leaked: %d %q", rec.Code, rec.Body.String())
			}
			if _, ok := tryLockAdminUpdate(); !ok {
				t.Fatal("the handler did not release the lock")
			}
			adminUpdateBusy.Store(false)
		})
	}
}
