# 110 - A peer's drives join the sets when its grid connection comes up

Date: 2026-12-07. Found in the measurements of aursu/operator issue #31
(restarting every server of a tenant at once).

## Problem

When every server of a deployment restarts at once, some servers keep
answering `503 SlowDownRead` / `SlowDownWrite` for 13-18 s, although write
quorum is back within 0-3 s and `/minio/health/cluster` already returns 200.

The cause, at `RELEASE.2026-12-06T05-43-55Z.aursu.9`:

1. A server that starts while a peer is not listening yet has its first
   grid dial to that peer refused, and retries 1-2 s later
   (`internal/grid/connection.go`, the dial loop).
2. It does not wait for every peer. The configuration check needs half of
   them (`cmd/bootstrap-peer-server.go`). The format load needs half of the
   pool's drives (`cmd/prepare-storage.go`, `cmd/format-erasure.go`). A
   drive behind a link that is not up fails at once with `errDiskNotFound`.
3. `newErasureSets` keeps only the drives it could identify. The others
   stay nil slots in `erasureDisks` (`cmd/erasure-sets.go`).
4. Only `connectDisks` fills a nil slot. `monitorAndConnectEndpoints` calls
   it once, after a random sleep of up to 1 s, and then every
   `defaultMonitorConnectEndpointInterval` = 15 s. A grid connection that
   comes up does not trigger it.
5. Until that tick, the server sees fewer drives of a set than an object's
   quorum. It answers 503 for that object in a few milliseconds. Clients
   retry the 503, so from outside a request looks held for seconds. The
   cluster health and `waitForQuorum` add up the drives each server reports
   for itself, so they report the cluster healthy.

An upload through such a server is acknowledged, but gets its parity
raised for the drives the server does not see (`AvailabilityOptimized`,
`putObject`), and no copy on them until heal writes it. Note 61 measured
this on a fresh cluster's first start. There the resiliency set-up checks
the objects, rather than waiting for the server to see every drive.

Which servers are affected is a race: a server is stuck when two or more of
its peer links were still down at its first `connectDisks`. It happened in
roughly a quarter to two thirds of the restarts on a 4-server bench, and in
3 of 4 restarts of a 12-server, two-pool deployment. A rolling restart is
not affected: the restarting server finds its peers listening, and the
peers keep their clients to it.

## Change

`watchPeerConnects` (`cmd/erasure-sets-peer-connect.go`) starts one
goroutine per other server of the pool, when the monitoring loop starts.
Each goroutine waits for the grid connection to that server
(`Connection.WaitForConnect`). Then, while a drive of that server is
missing from the sets (`anyDriveMissing`: no online drive for its endpoint
in `getDiskMap`), it asks the monitoring loop for a `connectDisks`, at most
10 times, 1 s apart. After that it ends.

The request goes through a channel of one slot, and a send never blocks.
`connectDisks` keeps running only in `monitorAndConnectEndpoints`, the one
goroutine that runs it today, so it never runs twice at once. The regular
15 s tick is unchanged.

The retries cover a peer that accepts grid connections a moment before its
drives answer. After them, a drive that is still missing waits for the
regular tick, as before.

## Why not the obvious alternatives

- **A shorter interval** (`defaultMonitorConnectEndpointInterval`): it must
  stay above `defaultMonitorNewDiskInterval`, per its comment. It applies
  for the whole life of the server and every pool, so it means more work on
  every tick. It still leaves up to one interval of 503s.
- **Retry `connectDisks` every second for the first minute after start**:
  it polls whether or not a slot is empty, and still waits up to a second
  after the link is up. The connection event says exactly when.
- **Wait at start-up for every peer**, or for all drives, before
  initializing: a server could not start with a peer down, which MinIO
  allows on purpose (half the peers, half the drives).
- **A hook in `internal/grid` on every state change**: the grid package
  would need a callback list. `WaitForConnect` already exists and is enough
  for the one transition that matters here.
- **Report such a server as not ready** (the Operator's readiness): it
  would keep the Service from sending requests to it, but direct clients
  and peers would still get 503s. It hides the problem and does not fix it.

## Tests

- `TestRequestConnectOnPeerConnect` (`cmd/erasure-sets-peer-connect_test.go`)
  covers:
  - requests continue until the drive is in, then stop at the first
    complete check;
  - no request when nothing is missing;
  - at most `retries` requests;
  - a send never blocks while one request is pending;
  - no request without a connection;
  - the goroutine stops when the context ends.
- `gofmt`, `go vet ./cmd/`, and the test under `-race`, on the build
  server.
- Bench, 2026-12-07:
  - Set-up: kind 1.33.1, 4 servers x 2 drives, EC:2. The load reads and
    writes through the Service and reads from each server directly, every
    ~200 ms each. A request fails on an error or after 3 s.
  - The images were `aursu.9`, and this branch built into the `aursu.9`
    image twice, with different version strings, so that the image could
    change between runs.
  - Every run reset the servers' uptime.
  - The last failed request is counted from the restart:

  | Runs | Image | Servers stuck ~15 s | Last failed request, Service read / write |
  |---|---|---|---|
  | 12 `mc admin service restart` | `aursu.9` | in 8 of 12 runs | up to 16.5 / 16.6 s |
  | 12 `mc admin service restart` | this branch | none | 0.5-2.4 / 0-3.3 s |
  | 5 `minio` containers patched on all pods at once | this branch | none | 0-1.0 / 0-1.0 s |
  | 4 all pods deleted at once | this branch | none | 0.1-4.9 / 0-4.4 s |

  The remaining window is the time to quorum plus one grid dial retry.
