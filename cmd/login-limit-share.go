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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/minio/minio/internal/grid"
	"github.com/minio/minio/internal/logger"
	"github.com/minio/minio/internal/loginlimit"
)

// The servers of a cluster share the results of logins, so that the login
// limits count for the cluster as one server would: a guesser behind a
// load balancer gets login_max_failures in all, not that many per server.
// Every server sends the failures it records, and the successes that clear
// failures, to the others in batches; the others apply them (Apply).
//
// Sharing is best effort and never stands in the way of a login: events
// are queued without blocking, a full queue (one per limiter) drops them, a peer that is
// down or slow misses them, and each server then counts what it saw, as it
// did before. Errors are logged once per peer and cause.

const (
	// loginLimitShareInterval is how often the queued events are sent.
	loginLimitShareInterval = 100 * time.Millisecond
	// loginLimitShareMaxEvents bounds the events a server applies from
	// one batch.
	loginLimitShareMaxEvents = 10000
	// loginLimitShareMaxQueue bounds the queue of each limiter, so that a
	// flood of failures in one does not drop the events of the other.
	loginLimitShareMaxQueue = loginLimitShareMaxEvents / 2
	// loginLimitShareTimeout bounds the call to one peer.
	loginLimitShareTimeout = 2 * time.Second
)

// loginLimitBatch is the events of one interval, per limiter.
type loginLimitBatch struct {
	LDAP    []loginlimit.Event `json:"ldap,omitempty"`
	Builtin []loginlimit.Event `json:"builtin,omitempty"`
}

func (b *loginLimitBatch) len() int { return len(b.LDAP) + len(b.Builtin) }

// UnmarshalJSON decodes a batch from another server event by event and
// refuses it at the event past loginLimitShareMaxEvents, before decoding
// the rest (note 107). Decoded at once, a frame of empty events ("{}", 3
// bytes for an Event of 40) took 77 times its size before
// applyLoginLimitBatch could count them. A byte limit would not do: events
// carry account names of any length, and 10000 events with 1 KiB names
// take 10.8 MB.
func (b *loginLimitBatch) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := loginLimitBatchDelim(dec, '{'); err != nil {
		return err
	}
	n := 0
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		var dst *[]loginlimit.Event
		switch tok {
		case "ldap":
			dst = &b.LDAP
		case "builtin":
			dst = &b.Builtin
		default:
			// A field of a later version: its bytes, not more.
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return err
			}
			continue
		}
		tok, err = dec.Token()
		if err != nil {
			return err
		}
		if tok == nil {
			continue
		}
		if tok != json.Delim('[') {
			return errLoginLimitBatch
		}
		for dec.More() {
			if n == loginLimitShareMaxEvents {
				return errLoginLimitBatch
			}
			var e loginlimit.Event
			if err := dec.Decode(&e); err != nil {
				return err
			}
			*dst = append(*dst, e)
			n++
		}
		if err := loginLimitBatchDelim(dec, ']'); err != nil {
			return err
		}
	}
	return loginLimitBatchDelim(dec, '}')
}

// loginLimitBatchDelim reads the next token, which must be want.
func loginLimitBatchDelim(dec *json.Decoder, want json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != want {
		return errLoginLimitBatch
	}
	return nil
}

var (
	loginLimitBatchPool = grid.NewJSONPool[loginLimitBatch]()
	// send passes one batch to a Call per peer, in parallel; a Call must not
	// put it into the pool when it returns, which NewSingleHandler sets up
	// for a request that is a grid.Recycler, as *grid.JSON is (note 104).
	loginLimitEventsRPC = grid.NewSingleHandler[*grid.JSON[loginLimitBatch], grid.NoPayload](grid.HandlerLoginLimitEvents, loginLimitBatchPool.NewJSON, grid.NewNoPayload).AllowCallRequestPool(false).IgnoreNilConn()
)

// loginLimitShare queues the events of this server's limiters and sends
// them to the other servers.
type loginLimitShare struct {
	mu      sync.Mutex
	pending loginLimitBatch
	dropped int

	// droppedLog and invalidLog report the events dropped from a full
	// queue and the invalid events received.
	droppedLog, invalidLog countLog
}

// countLogInterval is how often a countLog writes a line at most.
const countLogInterval = time.Minute

// countLog logs a count at most once per countLogInterval, with the total
// since its last line, as a warning. A count in the text of a log-once
// message would make every different count a new line.
type countLog struct {
	format string // the line, which takes the total

	mu       sync.Mutex
	total    int
	loggedAt time.Time
}

// add counts n and, when the interval has passed, logs the total. add with
// n 0 logs what was counted since the last line, if anything was: run
// calls it every interval, so that the count of a burst is logged within
// countLogInterval, not with the next burst.
func (c *countLog) add(ctx context.Context, n int) {
	c.mu.Lock()
	c.total += n
	now := time.Now()
	if c.total == 0 || now.Sub(c.loggedAt) < countLogInterval {
		c.mu.Unlock()
		return
	}
	total := c.total
	c.total, c.loggedAt = 0, now
	c.mu.Unlock()
	peersLogIf(ctx, fmt.Errorf(c.format, total), logger.WarningKind)
}

var globalLoginLimitShare = &loginLimitShare{
	droppedLog: countLog{format: "login limits: %d events not shared, the queue was full"},
	invalidLog: countLog{format: "login limits: %d invalid events received"},
}

// publishLDAP and publishBuiltin queue an event of the identity_ldap or the
// identity_builtin limiter. They are the limiters' publishers, called with
// a limiter's lock held: they take only s.mu, and never block.
func (s *loginLimitShare) publishLDAP(e loginlimit.Event)    { s.queue(&s.pending.LDAP, e) }
func (s *loginLimitShare) publishBuiltin(e loginlimit.Event) { s.queue(&s.pending.Builtin, e) }

func (s *loginLimitShare) queue(events *[]loginlimit.Event, e loginlimit.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(*events) >= loginLimitShareMaxQueue {
		s.dropped++
		return
	}
	*events = append(*events, e)
}

// take returns the queued events and the number dropped since the last
// take, and empties the queue.
func (s *loginLimitShare) take() (batch loginLimitBatch, dropped int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	batch, dropped = s.pending, s.dropped
	s.pending, s.dropped = loginLimitBatch{}, 0
	return batch, dropped
}

// run sends the queued events every interval until ctx ends. A batch is
// sent to all peers at once, and the next one waits for it, so that a slow
// peer does not pile up calls.
func (s *loginLimitShare) run(ctx context.Context) {
	ticker := time.NewTicker(loginLimitShareInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		batch, dropped := s.take()
		s.droppedLog.add(ctx, dropped)
		s.invalidLog.add(ctx, 0)
		if batch.len() > 0 {
			s.send(ctx, &batch)
		}
	}
}

// send sends batch to every peer.
func (s *loginLimitShare) send(ctx context.Context, batch *loginLimitBatch) {
	if globalNotificationSys == nil {
		return
	}
	var wg sync.WaitGroup
	for _, client := range globalNotificationSys.peerClients {
		if client == nil {
			continue
		}
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, loginLimitShareTimeout)
			defer cancel()
			if _, err := loginLimitEventsRPC.Call(ctx, client.gridConn(), loginLimitBatchPool.NewJSONWith(batch)); err != nil {
				peersLogOnceIf(ctx, fmt.Errorf("login limits: sharing with %s: %w", client, err), "login-limit-share-"+client.String(), logger.WarningKind)
			}
		})
	}
	wg.Wait()
}

// errLoginLimitBatch is the answer to a batch that cannot be applied.
var errLoginLimitBatch = errors.New("login limits: invalid batch")

// applyLoginLimitBatch applies the events another server sent. A lockout
// that a shared failure starts here is logged, as a local one is; an event
// the limiters refuse is skipped and counted; a batch larger than any
// server sends is refused whole.
func applyLoginLimitBatch(ctx context.Context, batch *loginLimitBatch) error {
	if batch == nil || batch.len() > loginLimitShareMaxEvents {
		return errLoginLimitBatch
	}
	var ldapLimiter *loginlimit.Limiter
	if globalIAMSys != nil {
		globalIAMSys.Lock()
		ldapLimiter = globalIAMSys.LDAPConfig.LoginLimiter()
		globalIAMSys.Unlock()
	}
	invalid := 0
	apply := func(limiter *loginlimit.Limiter, subsystem string, events []loginlimit.Event) {
		for _, e := range events {
			lockout, err := limiter.Apply(e)
			if err != nil {
				invalid++
			} else if lockout != "" {
				authNLogIf(ctx, fmt.Errorf("%s login limits: %s (failures shared by the other servers)", subsystem, lockout), logger.WarningKind)
			}
		}
	}
	apply(ldapLimiter, "identity_ldap", batch.LDAP)
	apply(globalBuiltinLoginLimiter.get(), "identity_builtin", batch.Builtin)
	if invalid > 0 {
		globalLoginLimitShare.invalidLog.add(ctx, invalid)
	}
	return nil
}

// initLoginLimitLogging logs a full table of the identity_builtin limiter
// (internal/loginlimit/bound.go); the identity_ldap limiter gets its
// logger when IAM loads its configuration. A limiter logs a table at most
// once a minute.
func initLoginLimitLogging(ctx context.Context) {
	globalBuiltinLoginLimiter.setOverflowLogger(loginLimitOverflowLogger(ctx, "identity_builtin"))
}

// loginLimitOverflowLogger logs a full table of the limiter of subsystem
// to the server log, as a warning: logins go on, untracked.
func loginLimitOverflowLogger(ctx context.Context, subsystem string) func(error) {
	return func(err error) {
		logger.LogIf(ctx, "login-limits", fmt.Errorf("%s: %w", subsystem, err), logger.WarningKind)
	}
}

// startLoginLimitShare makes the limiters share their results with the
// other servers of a distributed deployment, and starts sending them. The
// identity_ldap limiter is connected when IAM loads its configuration.
func startLoginLimitShare(ctx context.Context) {
	if !globalIsDistErasure {
		return
	}
	globalBuiltinLoginLimiter.setPublisher(globalLoginLimitShare.publishBuiltin)
	go globalLoginLimitShare.run(ctx)
}
