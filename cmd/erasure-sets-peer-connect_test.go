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
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func connected(context.Context) error { return nil }

// drain counts the requests on connectNow until done is closed, emptying
// the channel as the monitoring loop would.
func drain(connectNow chan struct{}, done <-chan struct{}) *atomic.Int32 {
	var n atomic.Int32
	go func() {
		for {
			select {
			case <-connectNow:
				n.Add(1)
			case <-done:
				return
			}
		}
	}()
	return &n
}

func TestRequestConnectOnPeerConnect(t *testing.T) {
	t.Run("requests until the drive is in", func(t *testing.T) {
		connectNow := make(chan struct{}, 1)
		done := make(chan struct{})
		defer close(done)
		got := drain(connectNow, done)

		var checks atomic.Int32
		missing := func() bool { return checks.Add(1) <= 3 }
		requestConnectOnPeerConnect(t.Context(), connected, missing, connectNow, 10, time.Millisecond)

		time.Sleep(10 * time.Millisecond)
		if n := got.Load(); n != 3 {
			t.Fatalf("requests: got %d, want 3", n)
		}
		if n := checks.Load(); n != 4 {
			t.Fatalf("checks: got %d, want 4 (stops at the first complete one)", n)
		}
	})

	t.Run("nothing missing: no request", func(t *testing.T) {
		connectNow := make(chan struct{}, 1)
		requestConnectOnPeerConnect(t.Context(), connected, func() bool { return false }, connectNow, 10, time.Millisecond)
		if len(connectNow) != 0 {
			t.Fatal("a request was sent although no drive was missing")
		}
	})

	t.Run("at most retries requests", func(t *testing.T) {
		connectNow := make(chan struct{}, 1)
		done := make(chan struct{})
		defer close(done)
		got := drain(connectNow, done)

		requestConnectOnPeerConnect(t.Context(), connected, func() bool { return true }, connectNow, 4, time.Millisecond)

		time.Sleep(10 * time.Millisecond)
		if n := got.Load(); n != 4 {
			t.Fatalf("requests: got %d, want 4", n)
		}
	})

	t.Run("never blocks on a pending request", func(t *testing.T) {
		connectNow := make(chan struct{}, 1)
		finished := make(chan struct{})
		go func() {
			requestConnectOnPeerConnect(t.Context(), connected, func() bool { return true }, connectNow, 5, time.Millisecond)
			close(finished)
		}()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Fatal("blocked on connectNow, which nobody reads")
		}
		if len(connectNow) != 1 {
			t.Fatalf("pending requests: got %d, want 1", len(connectNow))
		}
	})

	t.Run("no connection: no request", func(t *testing.T) {
		connectNow := make(chan struct{}, 1)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		wait := func(ctx context.Context) error { return ctx.Err() }
		requestConnectOnPeerConnect(ctx, wait, func() bool { return true }, connectNow, 10, time.Millisecond)
		if len(connectNow) != 0 {
			t.Fatal("a request was sent without a connection")
		}
	})

	t.Run("stops when the server stops", func(t *testing.T) {
		connectNow := make(chan struct{}, 1)
		ctx, cancel := context.WithCancel(t.Context())
		finished := make(chan struct{})
		go func() {
			requestConnectOnPeerConnect(ctx, connected, func() bool { return true }, connectNow, 1000, time.Hour)
			close(finished)
		}()
		cancel()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Fatal("still running after the context was cancelled")
		}
	})
}
