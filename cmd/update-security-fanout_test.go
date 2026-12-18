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
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	"github.com/minio/pkg/v3/env"
	xnet "github.com/minio/pkg/v3/net"
)

// stubUpdatePeer records the update calls a coordinator makes to one peer.
type stubUpdatePeer struct {
	name      string
	verifyErr error
	commitErr error
	abortErr  error

	mu          sync.Mutex
	verifies    int
	commits     int
	aborts      int
	restarts    int
	dryRestarts int
	opIDs       map[string]bool
	ctxErrs     int    // commit/abort calls that got a dead context
	onVerify    func() // runs inside VerifyBinary
}

func (s *stubUpdatePeer) String() string { return s.name }

func (s *stubUpdatePeer) NetHost() xnet.Host {
	return xnet.Host{Name: s.name, Port: 9000, IsPortSet: true}
}

func (s *stubUpdatePeer) seen(opID string) {
	if s.opIDs == nil {
		s.opIDs = map[string]bool{}
	}
	s.opIDs[opID] = true
}

func (s *stubUpdatePeer) VerifyBinary(ctx context.Context, opID string, u *url.URL, sha256Sum []byte, releaseInfo string, r io.Reader) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.verifies++
	s.seen(opID)
	io.Copy(io.Discard, r)
	if s.onVerify != nil {
		s.onVerify()
	}
	return s.verifyErr
}

func (s *stubUpdatePeer) CommitBinary(ctx context.Context, opID, releaseInfo string, sha256Sum []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commits++
	s.seen(opID)
	if ctx.Err() != nil {
		s.ctxErrs++
		return ctx.Err()
	}
	return s.commitErr
}

func (s *stubUpdatePeer) AbortBinary(ctx context.Context, opID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aborts++
	s.seen(opID)
	if ctx.Err() != nil {
		s.ctxErrs++
		return ctx.Err()
	}
	return s.abortErr
}

func (s *stubUpdatePeer) SignalService(sig serviceSignal, subSys string, dryRun bool, execAt *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dryRun {
		s.dryRestarts++
	} else {
		s.restarts++
	}
	return nil
}

// updateFanoutEnv is the signed feed of updateTestEnv behind the real admin
// router, with stub peers and a signal channel that does not block.
type updateFanoutEnv struct {
	*updateTestEnv
	atb   *adminErasureTestBed
	peers []*stubUpdatePeer
	bin   []byte
}

func newUpdateFanoutEnv(t *testing.T, nPeers int) *updateFanoutEnv {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	atb, err := prepareAdminErasureTestBed(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(atb.TearDown)
	e := newUpdateTestEnv(t)
	f := &updateFanoutEnv{updateTestEnv: e, atb: atb, bin: []byte("fanout binary")}

	oldPeersFn, oldDist, oldCh := updatePeersFn, globalIsDistErasure, globalServiceSignalCh
	t.Cleanup(func() {
		updatePeersFn, globalIsDistErasure, globalServiceSignalCh = oldPeersFn, oldDist, oldCh
		adminUpdateBusy.Store(false)
	})
	globalServiceSignalCh = make(chan serviceSignal, 8)
	globalIsDistErasure = nPeers > 0
	var all []updatePeer
	for i := range nPeers {
		p := &stubUpdatePeer{name: "peer" + string(rune('1'+i)) + ":9000"}
		f.peers = append(f.peers, p)
		all = append(all, p)
	}
	updatePeersFn = func() []updatePeer { return all }

	e.serveBody("/feed/minio.sha256sum", []byte(hex.EncodeToString(sum256(f.bin))+" minio."+testNewTag+"\n"))
	e.serveBody(e.defaultBinaryPath(testNewTag), f.bin)
	e.serveBody(e.defaultBinaryPath(testNewTag)+".minisig", e.sign(f.bin, goodComment(testNewTag)))
	return f
}

// update sends the update request and returns the V2 results, if any.
func (f *updateFanoutEnv) update(t *testing.T, v2, dryRun bool) (*httptest.ResponseRecorder, map[string]madmin.ServerPeerUpdateStatus) {
	t.Helper()
	q := url.Values{"updateURL": {minioReleaseInfoURL}}
	if v2 {
		q.Set("type", "2")
	}
	if dryRun {
		q.Set("dry-run", "true")
	}
	req, err := buildAdminRequest(q, http.MethodPost, "/update", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	f.atb.router.ServeHTTP(rec, req)

	results := map[string]madmin.ServerPeerUpdateStatus{}
	if v2 && rec.Code == http.StatusOK {
		var st madmin.ServerUpdateStatusV2
		if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
			t.Fatal(err)
		}
		for _, r := range st.Results {
			results[r.Host] = r
		}
	}
	return rec, results
}

func (f *updateFanoutEnv) restartSignals() int { return len(globalServiceSignalCh) }

// expect checks the per-peer call counts and that every call carried the same
// well-formed operation id.
func (f *updateFanoutEnv) expect(t *testing.T, verifies, commits, aborts, restarts int) {
	t.Helper()
	ids := map[string]bool{}
	for _, p := range f.peers {
		p.mu.Lock()
		if p.verifies == 0 || p.commits != commits || p.aborts != aborts || p.restarts != restarts {
			t.Errorf("%s: verifies=%d commits=%d aborts=%d restarts=%d; want commits=%d aborts=%d restarts=%d",
				p.name, p.verifies, p.commits, p.aborts, p.restarts, commits, aborts, restarts)
		}
		if verifies > 0 && p.verifies == 0 {
			t.Errorf("%s was not asked to verify", p.name)
		}
		for id := range p.opIDs {
			ids[id] = true
		}
		p.mu.Unlock()
	}
	if len(ids) != 1 {
		t.Errorf("calls carried %d different operation ids, want 1", len(ids))
	}
	for id := range ids {
		if _, err := parseUpdateOpID(id); err != nil {
			t.Errorf("malformed operation id: %v", err)
		}
	}
}

func TestServerUpdateV2FanOut(t *testing.T) {
	t.Run("everyone verifies: commit everywhere, restart everywhere", func(t *testing.T) {
		f := newUpdateFanoutEnv(t, 2)
		rec, results := f.update(t, true, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %q", rec.Code, rec.Body.String())
		}
		f.expect(t, 1, 1, 0, 1)
		if f.commits.Load() != 1 || f.restartSignals() != 1 {
			t.Fatalf("local commits=%d restarts=%d, want 1 and 1", f.commits.Load(), f.restartSignals())
		}
		for h, r := range results {
			if r.Err != "" {
				t.Errorf("%s: %s", h, r.Err)
			}
		}
	})

	t.Run("a verification failure: no commit, abort to every peer, no restart", func(t *testing.T) {
		f := newUpdateFanoutEnv(t, 3)
		f.peers[1].verifyErr = errors.New("bad signature")
		rec, results := f.update(t, true, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %q", rec.Code, rec.Body.String())
		}
		// The failed peer is told to abort as well: its response may be lost.
		f.expect(t, 1, 0, 1, 0)
		if f.commits.Load() != 0 || f.restartSignals() != 0 || f.prepares.Load() != 1 {
			t.Fatalf("local commits=%d restarts=%d", f.commits.Load(), f.restartSignals())
		}
		if peekStaged() != nil {
			t.Fatal("the local record is still staged after the abort")
		}
		for h, r := range results {
			if r.Err == "" {
				t.Errorf("%s looks successful", h)
			}
		}
	})

	t.Run("dry run: no commit, abort to every peer, no real restart", func(t *testing.T) {
		f := newUpdateFanoutEnv(t, 2)
		rec, _ := f.update(t, true, true)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %q", rec.Code, rec.Body.String())
		}
		f.expect(t, 1, 0, 1, 0)
		if f.commits.Load() != 0 || f.restartSignals() != 0 {
			t.Fatalf("local commits=%d restarts=%d", f.commits.Load(), f.restartSignals())
		}
		if peekStaged() != nil {
			t.Fatal("the local record is still staged after a dry run")
		}
	})

	t.Run("a peer commit failure: no local commit, no restart", func(t *testing.T) {
		f := newUpdateFanoutEnv(t, 3)
		f.peers[0].commitErr = errors.New("disk full")
		rec, results := f.update(t, true, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %q", rec.Code, rec.Body.String())
		}
		for _, p := range f.peers {
			p.mu.Lock()
			if p.restarts != 0 {
				t.Errorf("%s was restarted", p.name)
			}
			p.mu.Unlock()
		}
		if f.commits.Load() != 0 || f.restartSignals() != 0 {
			t.Fatalf("local commits=%d restarts=%d", f.commits.Load(), f.restartSignals())
		}
		if !strings.Contains(results[f.peers[1].name].Err, "committed but not restarted") {
			t.Errorf("a committed peer is not told: %q", results[f.peers[1].name].Err)
		}
		if !strings.Contains(results[f.peers[0].name].Err, "disk full") {
			t.Errorf("the failing peer lost its error: %q", results[f.peers[0].name].Err)
		}
		if f.targetContent() != testOldBinary {
			t.Fatal("this node committed")
		}
	})

	t.Run("single node commits and restarts", func(t *testing.T) {
		f := newUpdateFanoutEnv(t, 0)
		rec, _ := f.update(t, true, false)
		if rec.Code != http.StatusOK || f.commits.Load() != 1 || f.restartSignals() != 1 {
			t.Fatalf("%d commits=%d restarts=%d", rec.Code, f.commits.Load(), f.restartSignals())
		}
	})
}

func TestServerUpdateV1FanOut(t *testing.T) {
	t.Run("everyone verifies: commit and restart", func(t *testing.T) {
		f := newUpdateFanoutEnv(t, 2)
		rec, _ := f.update(t, false, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %q", rec.Code, rec.Body.String())
		}
		f.expect(t, 1, 1, 0, 1)
		if f.commits.Load() != 1 || f.restartSignals() != 1 {
			t.Fatalf("local commits=%d restarts=%d", f.commits.Load(), f.restartSignals())
		}
	})

	t.Run("a verification failure: no commit, abort to every peer, no restart", func(t *testing.T) {
		f := newUpdateFanoutEnv(t, 3)
		f.peers[2].verifyErr = errors.New("bad signature")
		rec, _ := f.update(t, false, false)
		if rec.Code == http.StatusOK {
			t.Fatal("the update was accepted")
		}
		f.expect(t, 1, 0, 1, 0)
		if f.commits.Load() != 0 || f.restartSignals() != 0 {
			t.Fatalf("local commits=%d restarts=%d", f.commits.Load(), f.restartSignals())
		}
	})

	t.Run("a peer commit failure: no local commit, no restart", func(t *testing.T) {
		f := newUpdateFanoutEnv(t, 2)
		f.peers[1].commitErr = errors.New("disk full")
		rec, _ := f.update(t, false, false)
		if rec.Code == http.StatusOK {
			t.Fatal("the update was accepted")
		}
		if !strings.Contains(rec.Body.String(), "committed but not restarted") {
			t.Errorf("the response does not say that peers committed: %q", rec.Body.String())
		}
		for _, p := range f.peers {
			p.mu.Lock()
			if p.restarts != 0 {
				t.Errorf("%s was restarted", p.name)
			}
			p.mu.Unlock()
		}
		if f.commits.Load() != 0 || f.restartSignals() != 0 {
			t.Fatalf("local commits=%d restarts=%d", f.commits.Load(), f.restartSignals())
		}
	})
}

func TestAbortBinaryPeerHandler(t *testing.T) {
	e := newUpdateTestEnv(t)
	setPeerTestCred()
	s := &peerRESTServer{}
	bin := []byte("peer binary")
	abortReq := func(q url.Values) *httptest.ResponseRecorder {
		return peerCall(t, s.AbortBinaryHandler, "", httptest.NewRequest(http.MethodPost, "/abortbinary?"+q.Encode(), nil))
	}

	t.Run("refuses a request without a valid operation id", func(t *testing.T) {
		e.stageGood(bin)
		for _, q := range []url.Values{{}, {peerRESTOpID: {"zz"}}} {
			if rec := abortReq(q); rec.Code != http.StatusForbidden {
				t.Fatalf("want a refusal, got %d", rec.Code)
			}
		}
		if !stagedUpdateMatches(testOpID, testNewTag, sum256(bin)) {
			t.Fatal("a malformed abort dropped the record")
		}
	})

	t.Run("drops the record of its operation and commits nothing", func(t *testing.T) {
		e.stageGood(bin)
		if rec := abortReq(url.Values{peerRESTOpID: {testOpID}}); rec.Code != http.StatusOK {
			t.Fatalf("abort: %d %q", rec.Code, rec.Body.String())
		}
		if stagedUpdateMatches(testOpID, testNewTag, sum256(bin)) {
			t.Fatal("the record survived the abort")
		}
		if err := e.commit(); err == nil {
			t.Fatal("commit after an abort succeeded")
		}
		if e.commits.Load() != 0 || e.targetContent() != testOldBinary {
			t.Fatal("the binary was committed")
		}
	})

	t.Run("a record of another operation survives", func(t *testing.T) {
		resetStagedUpdateState() // the previous case canceled testOpID
		e.stageGood(bin)
		if rec := abortReq(url.Values{peerRESTOpID: {testOpID2}}); rec.Code != http.StatusOK {
			t.Fatalf("abort: %d %q", rec.Code, rec.Body.String())
		}
		if !stagedUpdateMatches(testOpID, testNewTag, sum256(bin)) {
			t.Fatal("the abort of operation B dropped the record of operation A")
		}
		if err := e.commit(); err != nil {
			t.Fatalf("operation A can no longer commit: %v", err)
		}
	})
}

func TestVerifyBinaryAbortedWhileInFlight(t *testing.T) {
	e := newUpdateTestEnv(t)
	bin := []byte("in flight")
	reached, release := make(chan struct{}), make(chan struct{})
	sig := e.sign(bin, goodComment(testNewTag))
	e.route(e.defaultBinaryPath(testNewTag)+".minisig", func(w http.ResponseWriter, r *http.Request) {
		close(reached)
		<-release
		w.Write(sig)
	})
	done := make(chan error, 1)
	go func() { done <- e.verify(e.defaultBinaryURL(testNewTag), bin, testNewTag) }()

	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the verification never fetched the signature")
	}
	abortStagedUpdate(testOpID)
	close(release)
	if err := <-done; err == nil {
		t.Fatal("a verification published its record after its abort")
	}
	if stagedUpdateMatches(testOpID, testNewTag, sum256(bin)) {
		t.Fatal("the aborted operation has a staged record")
	}
	if err := e.commit(); err == nil || e.commits.Load() != 0 {
		t.Fatal("the aborted operation committed")
	}
	// A verification that starts after the abort is refused as well.
	if err := e.verify(e.defaultBinaryURL(testNewTag), bin, testNewTag); err == nil {
		t.Fatal("an aborted operation verified again")
	}
}

func TestCommitBinaryRefusesAnotherOperation(t *testing.T) {
	e := newUpdateTestEnv(t)
	bin := []byte("bound binary")
	e.stageGood(bin)
	if err := commitBinary(testOpID2, testNewTag, sum256(bin)); err == nil {
		t.Fatal("committed under another operation id")
	}
	if e.commits.Load() != 0 || e.targetContent() != testOldBinary {
		t.Fatal("the binary was committed")
	}
	// The record of operation A is intact and A still commits.
	if peekStaged() == nil {
		t.Fatal("a commit of operation B consumed the record of operation A")
	}
	if err := e.commit(); err != nil {
		t.Fatalf("operation A can no longer commit: %v", err)
	}
	if e.commits.Load() != 1 {
		t.Fatal("operation A did not commit")
	}
	// The matching attempt consumed it: one verification, one attempt.
	if err := e.commit(); err == nil {
		t.Fatal("the record survived a commit attempt")
	}
}

func TestVerifyBinaryKeepsAnotherOperationsRecord(t *testing.T) {
	e := newUpdateTestEnv(t)
	bin := []byte("operation A")
	e.stageGood(bin)

	// Operation B fails early: its tag is not newer than the running version.
	if err := verifyBinary(testOpID2, e.defaultBinaryURL(testOldTag), sum256([]byte("operation B")), "minio."+testOldTag, "", bytes.NewReader(nil)); err == nil {
		t.Fatal("an older release verified")
	}
	if s := peekStaged(); s == nil || s.opID != testOpID {
		t.Fatal("a failed verification of operation B wiped the record of operation A")
	}
	if err := e.commit(); err != nil {
		t.Fatalf("operation A can no longer commit: %v", err)
	}
}

func TestVerifyBinaryRefusalDropsSameOperationsRecord(t *testing.T) {
	e := newUpdateTestEnv(t)
	bin := []byte("operation A")
	e.stageGood(bin)

	if err := verifyBinary(testOpID, e.defaultBinaryURL(testNewTag), sum256(bin), "minio.RELEASE.bad", "", bytes.NewReader(bin)); err == nil {
		t.Fatal("a bad tag verified")
	}
	if peekStaged() != nil {
		t.Fatal("the record survived a refused re-verification of the same operation")
	}
	e.expectNoStagedCommit()
}

// unstablePeer names itself differently on every String call, so a commit
// error cannot be matched back to a peer by name.
type unstablePeer struct {
	*stubUpdatePeer
	calls atomic.Int64
}

func (u *unstablePeer) String() string {
	return u.name + "#" + strconv.FormatInt(u.calls.Add(1), 10)
}

func TestApplyUpdateV1CommitErrorNeverFallsThrough(t *testing.T) {
	f := newUpdateFanoutEnv(t, 0)
	sp := &stubUpdatePeer{name: "peer1:9000", commitErr: errors.New("disk full")}
	up := &unstablePeer{stubUpdatePeer: sp}
	updatePeersFn = func() []updatePeer { return []updatePeer{up} }

	rec, _ := f.update(t, false, false)
	if rec.Code == http.StatusOK {
		t.Fatal("the update was accepted")
	}
	if f.commits.Load() != 0 || f.restartSignals() != 0 {
		t.Fatalf("local commits=%d restarts=%d", f.commits.Load(), f.restartSignals())
	}
}

// slowVerifyEnv makes the first peer's verification take d of test time.
func slowVerifyEnv(t *testing.T, nPeers int, d time.Duration) *updateFanoutEnv {
	f := newUpdateFanoutEnv(t, nPeers)
	f.peers[0].onVerify = func() { f.now = f.now.Add(d) }
	return f
}

func TestUpdateVerificationLongerThanStagedLifetime(t *testing.T) {
	slow := stagedUpdateTTL - updateTTLMargin + time.Second

	t.Run("V1 aborts everywhere", func(t *testing.T) {
		f := slowVerifyEnv(t, 2, slow)
		rec, _ := f.update(t, false, false)
		if rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), "verification took longer than the staged-update lifetime") {
			t.Fatalf("%d %q", rec.Code, rec.Body.String())
		}
		f.expect(t, 1, 0, 1, 0)
		if f.commits.Load() != 0 || f.restartSignals() != 0 || peekStaged() != nil {
			t.Fatalf("local commits=%d restarts=%d", f.commits.Load(), f.restartSignals())
		}
	})
	t.Run("V2 aborts everywhere and reports every node", func(t *testing.T) {
		f := slowVerifyEnv(t, 2, slow)
		rec, results := f.update(t, true, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %q", rec.Code, rec.Body.String())
		}
		f.expect(t, 1, 0, 1, 0)
		if f.commits.Load() != 0 || f.restartSignals() != 0 || peekStaged() != nil {
			t.Fatalf("local commits=%d restarts=%d", f.commits.Load(), f.restartSignals())
		}
		if len(results) != 3 {
			t.Fatalf("want 3 results, got %d", len(results))
		}
		for h, r := range results {
			if !strings.Contains(r.Err, "verification took longer than the staged-update lifetime") {
				t.Errorf("%s: %q", h, r.Err)
			}
		}
	})
	t.Run("a verification inside the margin still commits", func(t *testing.T) {
		f := slowVerifyEnv(t, 2, stagedUpdateTTL-updateTTLMargin-time.Second)
		rec, _ := f.update(t, true, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %q", rec.Code, rec.Body.String())
		}
		f.expect(t, 1, 1, 0, 1)
		if f.commits.Load() != 1 {
			t.Fatal("this node did not commit")
		}
	})
}

func TestUpdateCommitAndAbortSurviveRequestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := &stubUpdatePeer{name: "peer1:9000"}
	op := &updateOp{id: testOpID, peers: []updatePeer{p}}
	if errs := op.commitPeers(ctx); len(errs) != 0 {
		t.Fatalf("commit died with the request context: %v", errs)
	}
	op.abort(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.commits != 1 || p.aborts != 1 || p.ctxErrs != 0 {
		t.Fatalf("commits=%d aborts=%d dead contexts=%d", p.commits, p.aborts, p.ctxErrs)
	}
}

func TestUpdateMirrorEnvIsLiteral(t *testing.T) {
	t.Run("an env:// value is refused", func(t *testing.T) {
		t.Setenv(envUpdateMirrorURLs, "env://http://127.0.0.1:1/mirrors")
		if _, err := updateMirrorPrefixes(); err == nil {
			t.Fatal("an env:// value was accepted")
		}
		if _, err := parseUpdateURL("https://mirror.example.com/x/minio.sha256sum"); err == nil {
			t.Fatal("an update URL passed with an env:// allowlist")
		}
	})
	t.Run("config validation switching env off changes nothing", func(t *testing.T) {
		unlock := env.LockSetEnv()
		env.SetEnvOff()
		defer func() { env.SetEnvOn(); unlock() }()

		t.Setenv(envUpdateMirrorURLs, "https://mirror.example.com/minio/")
		if _, err := parseUpdateURL("https://mirror.example.com/minio/release/minio.sha256sum"); err != nil {
			t.Fatalf("the configured mirror was ignored: %v", err)
		}
	})
}
