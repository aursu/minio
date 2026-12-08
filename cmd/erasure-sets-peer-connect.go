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
	"time"
)

// After the grid connection to a peer comes up, connectDisks is asked for
// at most peerConnectRetries times, peerConnectRetryInterval apart, while
// a drive of that peer is still missing from the sets. The peer may accept
// connections a moment before its drives answer; after these attempts the
// regular monitoring interval takes over.
const (
	peerConnectRetries       = 10
	peerConnectRetryInterval = time.Second
)

// watchPeerConnects starts, for every other server that holds drives of
// this pool, a goroutine that asks for connectDisks on connectNow as soon as
// the grid connection to that server is up and one of its drives is not in
// the sets.
//
// A server that starts together with its peers builds its sets from the
// drives it reaches at that moment: the drives of a peer whose grid
// connection is not up yet stay out (nil slots), and before this change
// only the next tick of monitorAndConnectEndpoints, 15 s later, put them
// in. Until then the server answered 503 SlowDown for every object whose
// quorum it could not reach, while the drives were healthy on their
// owners.
func (s *erasureSets) watchPeerConnects(ctx context.Context, connectNow chan<- struct{}) {
	gm := globalGrid.Load()
	if gm == nil {
		return
	}
	byHost := make(map[string][]Endpoint)
	for _, endpoint := range s.endpoints.Endpoints {
		if endpoint.IsLocal {
			continue
		}
		host := endpoint.GridHost()
		byHost[host] = append(byHost[host], endpoint)
	}
	for host, endpoints := range byHost {
		conn := gm.Connection(host)
		if conn == nil {
			continue
		}
		go requestConnectOnPeerConnect(ctx, conn.WaitForConnect,
			func() bool { return s.anyDriveMissing(endpoints) },
			connectNow, peerConnectRetries, peerConnectRetryInterval)
	}
}

// requestConnectOnPeerConnect waits until waitConnect returns, then sends
// on connectNow (without blocking: one pending request is enough) as long
// as missing reports a drive of that peer outside the sets, at most retries
// times, interval apart.
func requestConnectOnPeerConnect(ctx context.Context, waitConnect func(context.Context) error,
	missing func() bool, connectNow chan<- struct{}, retries int, interval time.Duration,
) {
	if err := waitConnect(ctx); err != nil {
		return
	}
	for range retries {
		if !missing() {
			return
		}
		select {
		case connectNow <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// anyDriveMissing reports whether one of the endpoints has no online drive
// in the sets.
func (s *erasureSets) anyDriveMissing(endpoints []Endpoint) bool {
	diskMap := s.getDiskMap()
	for _, endpoint := range endpoints {
		if diskMap[endpoint] == nil {
			return true
		}
	}
	return false
}
