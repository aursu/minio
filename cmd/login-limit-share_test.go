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
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/minio/internal/grid"
	"github.com/minio/minio/internal/loginlimit"
	xnet "github.com/minio/pkg/v3/net"
	"github.com/tinylib/msgp/msgp"
)

// The queue keeps at most loginLimitShareMaxQueue events of each limiter,
// counts the ones it drops, and take empties it. A limiter with a full
// queue does not drop the events of the other, and a full batch is one a
// server applies.
func TestLoginLimitShareQueue(t *testing.T) {
	var s loginLimitShare
	e := loginlimit.Event{Kind: loginlimit.EventFailed, Account: "user", Addr: "192.0.2.1"}
	for range loginLimitShareMaxQueue + 2 {
		s.publishBuiltin(e)
	}
	s.publishLDAP(e)
	batch, dropped := s.take()
	if len(batch.Builtin) != loginLimitShareMaxQueue || len(batch.LDAP) != 1 || dropped != 2 {
		t.Fatalf("queued %d built-in and %d LDAP, dropped %d; want %d, 1, 2", len(batch.Builtin), len(batch.LDAP), dropped, loginLimitShareMaxQueue)
	}
	for range loginLimitShareMaxQueue {
		s.publishBuiltin(e)
		s.publishLDAP(e)
	}
	if batch, _ = s.take(); batch.len() > loginLimitShareMaxEvents {
		t.Fatalf("a full batch holds %d events, more than the %d a server applies", batch.len(), loginLimitShareMaxEvents)
	}
	if batch, dropped = s.take(); batch.len() != 0 || dropped != 0 {
		t.Fatalf("after take: %d queued, %d dropped", batch.len(), dropped)
	}
}

// A batch survives the trip through grid's JSON payload.
func TestLoginLimitBatchPayload(t *testing.T) {
	in := loginLimitBatch{
		LDAP:    []loginlimit.Event{{Kind: loginlimit.EventFailed, Account: "uid=dillon,ou=people,dc=min,dc=io", Addr: "2001:db8::/64"}},
		Builtin: []loginlimit.Event{{Kind: loginlimit.EventSucceeded, Account: "user", Addr: "192.0.2.1"}},
	}
	b, err := loginLimitBatchPool.NewJSONWith(&in).MarshalMsg(nil)
	if err != nil {
		t.Fatal(err)
	}
	out := loginLimitBatchPool.NewJSON()
	if _, err = out.UnmarshalMsg(b); err != nil {
		t.Fatal(err)
	}
	got := out.Value()
	if len(got.LDAP) != 1 || got.LDAP[0] != in.LDAP[0] || len(got.Builtin) != 1 || got.Builtin[0] != in.Builtin[0] {
		t.Fatalf("got %+v, want %+v", *got, in)
	}
}

// A batch from another server is decoded event by event and refused at the
// event past loginLimitShareMaxEvents, before the rest is decoded: a frame
// of empty events costs about its own size, not 77 times it (note 107).
func TestLoginLimitBatchEventCount(t *testing.T) {
	decode := func(data []byte) (*loginLimitBatch, error) {
		j := loginLimitBatchPool.NewJSON()
		_, err := j.UnmarshalMsg(msgp.AppendBytes(nil, data))
		return j.Value(), err
	}
	events := func(n int) []loginlimit.Event {
		ev := make([]loginlimit.Event, n)
		for i := range ev {
			ev[i] = loginlimit.Event{Kind: loginlimit.EventFailed, Account: fmt.Sprint("user", i), Addr: "192.0.2.1"}
		}
		return ev
	}
	half := loginLimitShareMaxEvents / 2
	full, err := json.Marshal(loginLimitBatch{LDAP: events(half), Builtin: events(half)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := decode(full)
	if err != nil || got.len() != loginLimitShareMaxEvents || got.Builtin[half-1].Account != fmt.Sprint("user", half-1) {
		t.Fatalf("%d events: %v, %d decoded", loginLimitShareMaxEvents, err, got.len())
	}
	over, err := json.Marshal(loginLimitBatch{LDAP: events(half), Builtin: events(half + 1)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = decode(over); !errors.Is(err, errLoginLimitBatch) {
		t.Fatalf("%d events: %v, want %v", loginLimitShareMaxEvents+1, err, errLoginLimitBatch)
	}

	for _, c := range []struct {
		name, data    string
		ldap, builtin int
	}{
		{"empty", `{}`, 0, 0},
		{"null lists", `{"ldap":null,"builtin":null}`, 0, 0},
		{"a field of a later version", `{"later":{"x":[1,2]},"builtin":[{"Kind":1,"Account":"a","Addr":"b"}]}`, 0, 1},
	} {
		got, err := decode([]byte(c.data))
		if err != nil || len(got.LDAP) != c.ldap || len(got.Builtin) != c.builtin {
			t.Errorf("%s: %v, %+v", c.name, err, got)
		}
	}
	for _, bad := range []string{`[]`, `{"ldap":{}}`, `{"ldap":[{}`, `{"ldap":[1]}`} {
		if _, err := decode([]byte(bad)); err == nil {
			t.Errorf("%s: decoded, want an error", bad)
		}
	}

	var flood bytes.Buffer
	flood.WriteString(`{"builtin":[{}`)
	for flood.Len() < 16<<20 {
		flood.WriteString(`,{}`)
	}
	flood.WriteString(`]}`)
	frame := msgp.AppendBytes(nil, flood.Bytes())
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	j := loginLimitBatchPool.NewJSON()
	_, err = j.UnmarshalMsg(frame)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, errLoginLimitBatch) {
		t.Fatalf("16 MiB of empty events: %v, want %v", err, errLoginLimitBatch)
	}
	if total := after.TotalAlloc - before.TotalAlloc; total > 4<<20 {
		t.Errorf("16 MiB of empty events: %d bytes allocated, want at most 4 MiB", total)
	}
}

// A received batch is applied to the limiters; one larger than any server
// sends is refused whole, and an invalid event is skipped.
func TestApplyLoginLimitBatch(t *testing.T) {
	saved := globalBuiltinLoginLimiter
	defer func() { globalBuiltinLoginLimiter = saved }()
	globalBuiltinLoginLimiter = newBuiltinLoginLimiter()
	ctx := context.Background()

	if err := applyLoginLimitBatch(ctx, nil); !errors.Is(err, errLoginLimitBatch) {
		t.Fatalf("nil batch: %v", err)
	}
	huge := loginLimitBatch{Builtin: make([]loginlimit.Event, loginLimitShareMaxEvents+1)}
	if err := applyLoginLimitBatch(ctx, &huge); !errors.Is(err, errLoginLimitBatch) {
		t.Fatalf("oversized batch: %v", err)
	}

	batch := loginLimitBatch{Builtin: []loginlimit.Event{
		{Kind: loginlimit.EventFailed, Account: "user", Addr: "192.0.2.1"},
		{Kind: 0, Account: "user", Addr: "192.0.2.1"}, // invalid, skipped
	}}
	if err := applyLoginLimitBatch(ctx, &batch); err != nil {
		t.Fatal(err)
	}
	ok, wait := globalBuiltinLoginLimiter.get().Attempt("user", "192.0.2.1")
	if ok || wait <= 0 || wait > time.Second {
		t.Fatalf("after a shared failure: ok %v, wait %v; want the first wait", ok, wait)
	}
}

// A limiter that replaces the one in force keeps sharing its results.
func TestBuiltinLoginLimiterPublisherKept(t *testing.T) {
	b := newBuiltinLoginLimiter()
	var events []loginlimit.Event
	b.setPublisher(func(e loginlimit.Event) { events = append(events, e) })
	limits := b.current()
	limits.MaxFailures = 3
	b.set(limits)
	if ok, _ := b.get().Attempt("user", "192.0.2.1"); !ok {
		t.Fatal("attempt refused")
	}
	b.get().Failed("user", "192.0.2.1")
	if len(events) != 1 {
		t.Fatalf("the new limiter published %d events, want 1", len(events))
	}
}

// A count is logged at once, then only collected until the interval has
// passed, so that a different count does not make a new line each time;
// the tick logs what was collected once the interval has passed.
func TestCountLog(t *testing.T) {
	c := countLog{format: "test: %d"}
	ctx := context.Background()
	c.add(ctx, 0)
	if !c.loggedAt.IsZero() {
		t.Fatal("logged with nothing counted")
	}
	c.add(ctx, 5)
	if c.total != 0 || c.loggedAt.IsZero() {
		t.Fatalf("first count: total %d, logged at %v; want logged at once", c.total, c.loggedAt)
	}
	c.add(ctx, 7)
	c.add(ctx, 9)
	c.add(ctx, 0)
	if c.total != 16 {
		t.Fatalf("within the interval: total %d, want 16 collected", c.total)
	}
	c.loggedAt = c.loggedAt.Add(-countLogInterval)
	c.add(ctx, 0) // the tick after the interval, with no new count
	if c.total != 0 {
		t.Fatalf("after the interval: total %d, want the tail logged", c.total)
	}
}

// A batch taken from the pool after another holds none of its events,
// although its JSON leaves an empty field out.
func TestLoginLimitBatchPoolReuse(t *testing.T) {
	first := loginLimitBatch{
		LDAP:    []loginlimit.Event{{Kind: loginlimit.EventFailed, Account: "uid=a,dc=min,dc=io", Addr: "192.0.2.1"}},
		Builtin: []loginlimit.Event{{Kind: loginlimit.EventFailed, Account: "user", Addr: "192.0.2.1"}},
	}
	second := loginLimitBatch{Builtin: []loginlimit.Event{{Kind: loginlimit.EventFailed, Account: "other", Addr: "192.0.2.2"}}}
	for range 100 { // sync.Pool may or may not hand the same value back
		for i, in := range []*loginLimitBatch{&first, &second} {
			b, err := loginLimitBatchPool.NewJSONWith(in).MarshalMsg(nil)
			if err != nil {
				t.Fatal(err)
			}
			out := loginLimitBatchPool.NewJSON()
			if _, err = out.UnmarshalMsg(b); err != nil {
				t.Fatal(err)
			}
			if got := out.Value(); i == 1 && (len(got.LDAP) != 0 || len(got.Builtin) != 1) {
				t.Fatalf("second batch: %+v; want only its own event", *got)
			}
			out.Recycle()
		}
	}
}

// A Call returns the batch it sent to nobody: send passes one batch to a
// Call per peer in parallel, and a batch put into the pool would be taken,
// zeroed and filled by a batch another server sends while other Calls
// still read it.
func TestLoginLimitCallKeepsBatch(t *testing.T) {
	g, err := grid.SetupTestGrid(2)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Cleanup()
	if err = loginLimitEventsRPC.Register(g.Managers[1], func(*grid.JSON[loginLimitBatch]) (grid.NoPayload, *grid.RemoteErr) {
		return grid.NewNoPayload(), nil
	}); err != nil {
		t.Fatal(err)
	}
	conn := g.Managers[0].Connection(g.Hosts[1])
	batch := &loginLimitBatch{Builtin: []loginlimit.Event{{Kind: loginlimit.EventFailed, Account: "user", Addr: "192.0.2.1"}}}
	for range 20 {
		if _, err = loginLimitEventsRPC.Call(t.Context(), conn, loginLimitBatchPool.NewJSONWith(batch)); err != nil {
			t.Fatal(err)
		}
		if loginLimitBatchPool.NewJSON().Value() == batch {
			t.Fatal("the batch sent was put into the pool and handed out again")
		}
		if batch.len() != 1 {
			t.Fatalf("the batch sent changed: %+v", *batch)
		}
	}
}

// loginLimitTestBatch is a batch of n failures of account, as one server
// queues them in an interval.
func loginLimitTestBatch(account string, n int) *loginLimitBatch {
	b := &loginLimitBatch{}
	for i := range n {
		b.Builtin = append(b.Builtin, loginlimit.Event{Kind: loginlimit.EventFailed, Account: account, Addr: fmt.Sprintf("192.0.2.%d", i%250+1)})
	}
	return b
}

// send passes one batch to a Call per peer, in parallel, while the peers'
// own batches arrive and are decoded from the same pool. Every batch must
// arrive whole and as sent, and the batch being sent must not change. Run
// with -race: on a Call that recycles the shared batch, the race detector
// reports a decode writing into it while another Call marshals it.
func TestLoginLimitShareSendConcurrent(t *testing.T) {
	g, err := grid.SetupTestGrid(3)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Cleanup()

	const events = 50
	var bad atomic.Int64
	for _, m := range g.Managers {
		if err = loginLimitEventsRPC.Register(m, func(req *grid.JSON[loginLimitBatch]) (grid.NoPayload, *grid.RemoteErr) {
			b := req.Value()
			if len(b.LDAP) != 0 || len(b.Builtin) != events {
				bad.Add(1)
				return grid.NewNoPayload(), nil
			}
			for _, e := range b.Builtin[1:] {
				if e.Account != b.Builtin[0].Account {
					bad.Add(1)
					break
				}
			}
			return grid.NewNoPayload(), nil
		}); err != nil {
			t.Fatal(err)
		}
	}

	saved := globalNotificationSys
	defer func() { globalNotificationSys = saved }()
	var peers []*peerRESTClient
	for _, host := range g.Hosts[1:] {
		conn := g.Managers[0].Connection(host)
		peers = append(peers, &peerRESTClient{host: &xnet.Host{Name: host}, gridConn: func() *grid.Connection { return conn }})
	}
	globalNotificationSys = &NotificationSys{peerClients: peers}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wg sync.WaitGroup
	for i, m := range g.Managers[1:] {
		conn := m.Connection(g.Hosts[0])
		account := fmt.Sprintf("peer-%d", i+1)
		wg.Go(func() {
			for ctx.Err() == nil {
				_, _ = loginLimitEventsRPC.Call(ctx, conn, loginLimitBatchPool.NewJSONWith(loginLimitTestBatch(account, events)))
			}
		})
	}

	for range 200 {
		batch := loginLimitTestBatch("self", events)
		globalLoginLimitShare.send(ctx, batch)
		if batch.len() != events || batch.Builtin[0].Account != "self" {
			t.Fatalf("the batch sent changed: %d events", batch.len())
		}
	}
	cancel()
	wg.Wait()
	if n := bad.Load(); n > 0 {
		t.Fatalf("%d batches arrived with other events than were sent", n)
	}
}
