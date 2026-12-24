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

package target

import (
	"testing"
	"time"

	xnet "github.com/minio/pkg/v3/net"
	natsserver "github.com/nats-io/nats-server/v2/test"
)

// TestNatsConnPingInterval: ping_interval reaches the NATS client; zero
// keeps the client's default (fork note 254).
func TestNatsConnPingInterval(t *testing.T) {
	opts := natsserver.DefaultTestOptions
	opts.Port = 14226
	s := natsserver.RunServer(&opts)
	defer s.Shutdown()

	for _, c := range []struct {
		seconds int64
		want    time.Duration
	}{{7, 7 * time.Second}, {0, 2 * time.Minute}} {
		args := &NATSArgs{
			Enable:       true,
			Address:      xnet.Host{Name: "localhost", Port: xnet.Port(opts.Port), IsPortSet: true},
			Subject:      "test",
			PingInterval: c.seconds,
		}
		con, err := args.connectNats()
		if err != nil {
			t.Fatal(err)
		}
		if got := con.Opts.PingInterval; got != c.want {
			t.Errorf("ping_interval %d s: the client pings every %v, want %v", c.seconds, got, c.want)
		}
		con.Close()
	}
}
