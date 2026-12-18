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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"time"

	"github.com/minio/madmin-go/v3"
	xnet "github.com/minio/pkg/v3/net"
)

// updatePeer is what an admin update needs from a remote node. The real
// implementation is *peerRESTClient; tests stub it.
type updatePeer interface {
	String() string
	NetHost() xnet.Host
	VerifyBinary(ctx context.Context, opID string, u *url.URL, sha256Sum []byte, releaseInfo string, reader io.Reader) error
	CommitBinary(ctx context.Context, opID, releaseInfo string, sha256Sum []byte) error
	AbortBinary(ctx context.Context, opID string) error
	SignalService(sig serviceSignal, subSys string, dryRun bool, execAt *time.Time) error
}

// updatePeersOf lists the reachable-by-config peers, skipping nil clients.
func updatePeersOf(clients []*peerRESTClient) []updatePeer {
	peers := make([]updatePeer, 0, len(clients))
	for _, c := range clients {
		if c != nil {
			peers = append(peers, c)
		}
	}
	return peers
}

// updatePeersFn returns the peers an admin update operates on. A variable
// only so that tests can stub the peers.
var updatePeersFn = func() []updatePeer {
	return updatePeersOf(globalNotificationSys.peerClients)
}

const (
	// updateTTLMargin is the part of stagedUpdateTTL kept back when deciding
	// whether a verification is still fresh enough to commit.
	updateTTLMargin = time.Minute

	// updateFinishTimeout bounds the commit and abort calls to the peers.
	// They run detached from the admin request, so a client that goes away
	// cannot leave some nodes committed and others not.
	updateFinishTimeout = 2 * time.Minute

	updateVerificationTooSlow = "verification took longer than the staged-update lifetime"
)

// updateOp is one admin update operation: the release it installs and the
// nodes it touches. Its id binds every verify, commit and abort together.
type updateOp struct {
	id          string
	tag         string
	releaseInfo string
	mode        string
	u           *url.URL
	sha256Sum   []byte
	bin         []byte // the binary, as downloaded
	binC        []byte // the binary, zstd compressed, for the peers
	lrTime      time.Time
	peers       []updatePeer
}

// fanOutUpdate calls f on every peer and returns the errors by peer name.
// Retries is the attempt count per peer; a throttled run limits parallelism.
func fanOutUpdate(ctx context.Context, peers []updatePeer, throttled bool, retries int, f func(updatePeer) error) map[string]error {
	errs := make(map[string]error)
	if len(peers) == 0 {
		return errs
	}
	var ng *NotificationGroup
	if throttled {
		// Verification pushes the whole binary to every peer, so it is
		// throttled to bound the coordinator's internode bandwidth.
		ng = WithNPeersThrottled(len(peers), runtime.GOMAXPROCS(0)/2)
	} else {
		ng = WithNPeers(len(peers))
	}
	ng.WithRetries(retries)
	for idx, p := range peers {
		ng.Go(ctx, func() error { return f(p) }, idx, p.NetHost())
	}
	for idx, nerr := range ng.Wait() {
		if idx < len(peers) && nerr.Err != nil {
			errs[peers[idx].String()] = nerr.Err
		}
	}
	return errs
}

func (op *updateOp) verifyPeers(ctx context.Context) map[string]error {
	return fanOutUpdate(ctx, op.peers, true, 3, func(p updatePeer) error {
		return p.VerifyBinary(ctx, op.id, op.u, op.sha256Sum, op.releaseInfo, bytes.NewReader(op.binC))
	})
}

// commitPeers makes one attempt per peer: a retry would find the staged
// record already consumed.
func (op *updateOp) commitPeers(ctx context.Context) map[string]error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), updateFinishTimeout)
	defer cancel()
	return fanOutUpdate(ctx, op.peers, false, 1, func(p updatePeer) error {
		return p.CommitBinary(ctx, op.id, op.releaseInfo, op.sha256Sum)
	})
}

// abort forgets this operation's staged record on this node and on EVERY
// peer, also on those whose verification reported a failure: a lost response
// does not prove that nothing is staged there. Only the records go. The
// staged files stay on disk, uncommittable.
func (op *updateOp) abort(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), updateFinishTimeout)
	defer cancel()
	abortStagedUpdate(op.id)
	errs := fanOutUpdate(ctx, op.peers, false, 3, func(p updatePeer) error {
		return p.AbortBinary(ctx, op.id)
	})
	for host, err := range errs {
		adminLogIf(ctx, fmt.Errorf("aborting the staged update on %s failed: %w", host, err))
	}
}

// verificationStale reports whether the verification that began at start has
// run so long that the staged records are about to expire (or have), so that
// committing now could find some nodes without a fresh record.
func verificationStale(start time.Time) bool {
	return updateNow().Sub(start) > stagedUpdateTTL-updateTTLMargin
}

// restartUpdatePeers asks the peers to restart and returns the errors by peer name.
func restartUpdatePeers(peers []updatePeer, dryRun bool, execAt *time.Time) map[string]error {
	return fanOutUpdate(context.Background(), peers, false, 3, func(p updatePeer) error {
		return p.SignalService(serviceRestart, "", dryRun, execAt)
	})
}

// applyUpdateV1 verifies the release on every node, then commits it on every
// node. It never restarts anything: on success the caller restarts the nodes.
//
// All nodes or none: a failed verification on any node aborts everywhere.
// Once commits start there is no rollback. If a peer commit fails, this node
// does not commit and nothing restarts, but the peers that already committed
// keep the new binary on disk until they are restarted by hand.
func applyUpdateV1(ctx context.Context, op *updateOp) (peerHost string, err error) {
	applyFailure := func(msg string) error {
		return AdminError{Code: AdminUpdateApplyFailure, Message: msg, StatusCode: http.StatusInternalServerError}
	}

	start := updateNow()
	verrs := op.verifyPeers(ctx)
	for _, p := range op.peers {
		if verr, failed := verrs[p.String()]; failed {
			op.abort(ctx)
			return p.String(), applyFailure(verr.Error())
		}
	}

	if err = verifyBinary(op.id, op.u, op.sha256Sum, op.releaseInfo, op.mode, bytes.NewReader(op.bin)); err != nil {
		op.abort(ctx)
		return "", err
	}

	if !stagedUpdateMatches(op.id, op.tag, op.sha256Sum) {
		op.abort(ctx)
		return "", applyFailure("staged update no longer matches the verified release, do not restart the servers yet")
	}

	if verificationStale(start) {
		op.abort(ctx)
		return "", applyFailure(updateVerificationTooSlow + ", do not restart the servers yet")
	}

	cerrs := op.commitPeers(ctx)
	if len(cerrs) > 0 {
		op.abort(ctx)
		for _, p := range op.peers {
			if cerr, failed := cerrs[p.String()]; failed {
				return p.String(), applyFailure(fmt.Sprintf("%s; committed but not restarted: commit failed on %d node(s)", cerr, len(cerrs)))
			}
		}
		return "", applyFailure(fmt.Sprintf("commit failed on %d node(s) not known as peers; committed but not restarted", len(cerrs)))
	}

	if err = commitBinary(op.id, op.tag, op.sha256Sum); err != nil {
		op.abort(ctx)
		if len(op.peers) > 0 {
			return "", applyFailure(fmt.Sprintf("%s; the other nodes committed but were not restarted", err))
		}
		return "", err
	}
	return "", nil
}

// applyUpdateV2 runs update type 2 for a coordinator whose own node is named
// local. It returns the per-node results and whether this node restarts.
//
// All nodes or none: nothing commits unless every node, this one included,
// verified its own copy in this operation and this is no dry run. In every
// other case every node is told to abort. If a commit fails after commits
// started, no node commits further and no node restarts; the nodes that
// already committed keep the new binary on disk, as there is no rollback, and
// say so in their result.
func applyUpdateV2(ctx context.Context, op *updateOp, local string, dryRun bool) (results map[string]madmin.ServerPeerUpdateStatus, restartLocal bool) {
	updated := op.lrTime.Format(MinioReleaseTagTimeLayout)
	results = make(map[string]madmin.ServerPeerUpdateStatus, len(op.peers)+1)

	start := updateNow()
	verrs := op.verifyPeers(ctx)
	for _, p := range op.peers {
		st := madmin.ServerPeerUpdateStatus{Host: p.String(), CurrentVersion: Version, UpdatedVersion: updated}
		if verr, failed := verrs[p.String()]; failed {
			st.Err = verr.Error()
			st.UpdatedVersion = ""
		}
		results[p.String()] = st
	}

	if err := verifyBinary(op.id, op.u, op.sha256Sum, op.releaseInfo, op.mode, bytes.NewReader(op.bin)); err != nil {
		results[local] = madmin.ServerPeerUpdateStatus{Host: local, Err: err.Error(), CurrentVersion: Version}
	} else {
		results[local] = madmin.ServerPeerUpdateStatus{Host: local, CurrentVersion: Version, UpdatedVersion: updated}
	}

	if verificationStale(start) {
		// Nothing commits: every node still without an error gets this one.
		for host, st := range results {
			if st.Err == "" {
				st.Err = updateVerificationTooSlow
				st.UpdatedVersion = ""
				results[host] = st
			}
		}
	}

	decision := decideUpdateV2(results, local, dryRun, stagedUpdateMatches(op.id, op.tag, op.sha256Sum))
	if !decision.commit {
		op.abort(ctx)
	} else {
		cerrs := op.commitPeers(ctx)
		localCommitted := false
		if len(cerrs) == 0 {
			if err := commitBinary(op.id, op.tag, op.sha256Sum); err != nil {
				cerrs[local] = err
			} else {
				localCommitted = true
			}
		}
		if len(cerrs) > 0 {
			failed := len(cerrs)
			for host, st := range results {
				switch {
				case cerrs[host] != nil:
					st.Err = cerrs[host].Error()
				case host == local && !localCommitted:
					st.Err = fmt.Sprintf("not committed: commit failed on %d node(s)", failed)
				default:
					st.Err = fmt.Sprintf("committed but not restarted: commit failed on %d node(s)", failed)
				}
				st.UpdatedVersion = ""
				results[host] = st
			}
			op.abort(ctx)
		}
	}

	prs := results[local]
	prs.WaitingDrives = waitingDrivesNode()
	results[local] = prs

	if len(op.peers) > 0 {
		startTime := time.Now().Add(restartUpdateDelay)
		var restart []updatePeer
		for _, p := range op.peers {
			// We restart only on success, not for any failures.
			if results[p.String()].Err == "" {
				restart = append(restart, p)
			}
		}
		for host, nerr := range restartUpdatePeers(restart, dryRun, &startTime) {
			waitingDrives := map[string]madmin.DiskMetrics{}
			if jerr := json.Unmarshal([]byte(nerr.Error()), &waitingDrives); jerr == nil {
				if st, ok := results[host]; ok {
					st.WaitingDrives = waitingDrives
					results[host] = st
				}
			}
		}
	}

	return results, !dryRun && results[local].Err == ""
}
