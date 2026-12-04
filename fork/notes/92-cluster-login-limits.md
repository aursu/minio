# 92 — the servers of a cluster count login failures together

Date: 2026-12-03.

## What

The login limits (`identity_ldap`, `identity_builtin`) count for the
cluster as one server would. Each server sends the failures its limiters
record, and the successes that clear failures, to the other servers; they
apply them to their own counts.

1. **`internal/loginlimit`:**
   - `Event` (`EventFailed`, `EventSucceeded`, account, address as the
     limiter counts it).
   - `SetPublisher`: the limiter gives every local failure, and every local
     success of an account and address with failures, to a publisher,
     called under its lock (must not block, must not call a limiter).
   - `Apply`: an event from another server. A failure counts here with its
     waits and lockouts; a success clears the failures. Unlike `Failed` and
     `Succeeded`, it does not end an attempt in flight here (that attempt
     reports its own result and wakes its waiters), does not describe a
     lockout (the server where the failure happened logs it), and does not
     publish (no echo). Invalid events are refused.
   - `failedLocked` = end the attempt + `countFailureLocked` + publish;
     `succeededLocked` = end the attempt + `clearFailuresLocked` + publish
     when there were failures.
2. **`cmd/login-limit-share.go`:** a queue per server (both limiters),
   sent every 100 ms to every peer over the new grid handler
   `HandlerLoginLimitEvents` (peer prefix, JSON payload); received batches
   are applied to the LDAP and built-in limiters.
3. **Wiring:** `startLoginLimitShare` after `initAllSubsystems`, only for a
   distributed deployment; `builtinLoginLimiter.setPublisher` (kept for
   limiters that replace the one in force); the LDAP limiter gets the
   publisher when IAM loads `identity_ldap` (`ldap.Config.LoginLimiter`).
4. `internal/grid/handlers_string.go` regenerated (stringer, x/tools
   v0.53.0): the new ID is 78; the test IDs moved up.
5. Docs: `docs/ftp/README.md`, `docs/sts/ldap.md` (servers count together,
   best effort). Note 82's "Alternatives rejected" points here.

## Why

Each server counted on its own (note 30, note 82), so with N servers
behind a load balancer a guesser got up to N × `login_max_failures`
tries: the case Alexander asked about. Agreed on 2026-12-01 as separate
work, for LDAP and built-in accounts together; planned then as a
broadcast of the start of a lockout only.

**Why every failure and not only lockouts** (Alexander, 2026-12-03,
option B): a lockout broadcast stops a guesser moving from a locked server
to a fresh one, but not the usual case. With a round-robin load balancer
every server sees 1/N of the tries and all reach `login_max_failures` at
about the same time, after N × that many tries in all, as before. Only
shared failures make the cluster count once.

## Best effort, never in the way (Alexander, 2026-12-03)

If sharing fails, a server logs it and carries on with its own count; it
never fails, refuses a login or makes one wait:

- the publisher only appends to a queue under its own mutex; beyond 10000
  queued events it drops them and logs the count once;
- a call to a peer is bounded to 2 s; the next batch waits for all calls
  of the last one, so a slow peer piles up nothing;
- errors are logged once per peer and cause (`peersLogOnceIf`); a
  disconnected peer is not logged, as for every other peer call;
- a received batch larger than any server sends is refused whole; an
  invalid event is skipped and logged;
- a server that is down, restarting or older than this change misses the
  events and counts what it sees (an older server answers the unknown
  handler with an error, logged once).

Clocks do not matter: an event carries no time; the receiver counts it at
its own clock, milliseconds after it happened.

## Costs

One event per failed login to each of N − 1 peers, in batches; honest
logins send nothing (a success is published only when it clears
failures). A guesser's rate per account and address is bounded by the
shared waits. Up to 100 ms of tries can pass before a failure reaches the
peers.

## Prior art (checked 2026-12-03)

How others count login failures across nodes (source code and documentation,
read 2026-12-03):

| Project | Where the count lives | Shared by the cluster | When the store fails |
|---|---|---|---|
| Keycloak 26.8+ (`login-failures:v2`) | database row, `SELECT … FOR UPDATE` inside the login's transaction; per user | yes, synchronously | the login fails with an error; a request to fail open was declined ("might not be a good thing for a security feature", issue #47873) |
| Keycloak ≤ 26.7 (`v1`) | Infinispan distributed cache (`DIST_SYNC`) | yes, synchronously | as above |
| HashiCorp Vault (user lockout) | memory of the active node; standbys forward; only locked users are written to storage | yes, through the active node | fails closed if the lock record cannot be read |
| GitLab | Redis (Rack::Attack, per IP) and the database (Devise, per user) | yes, synchronously | **fails open on purpose** ("so we do not take the site down") |
| SFTPGo (defender) | memory, or the SQL provider | only with SQL, synchronously | fails open, with no local count meanwhile |
| granary (MinIO fork) | memory of each node; LDAP only | **no** | — |
| upstream MinIO, pgsty/silo, Ceph RGW, SeaweedFS, Garage | no failure limiting (RGW's rate limit is per gateway and after authentication) | — | — |

What it means here:

- **Nobody broadcasts asynchronously;** everyone who shares keeps one
  synchronous counter in a shared store. MinIO has no shared transactional
  store or Redis to consult on every login without making logins depend on
  the peers; the broadcast is the mechanism that keeps a login independent.
- **The race window is of the same kind as Keycloak's:** its code states
  that up to one extra attempt per node may pass a race
  (`DefaultLockingBruteForceProtector`). Here it is up to one extra attempt
  per server within the 100 ms before a failure reaches the peers.
- **Serial attempts per user on a node** are Keycloak's answer too, after
  refusing a second concurrent login gave false lockouts (#33527) — the
  queue of note 83.
- **Fail open** is GitLab's deliberate choice and SFTPGo's; Keycloak and
  Vault fail closed. Kept here (Alexander, 2026-12-03): a peer that is down
  must not refuse logins; each server still counts what it sees.
- Lessons already covered: the key is the canonical name after the lookup
  (`AccessKey`, the normalized DN), against Vault's case bypass
  (CVE-2025-6004); directory outages do not count as failures (GitLab;
  `Abandon`, note 83); a success clears only its own account and address.
- Taken from it: the bound on the tables (granary, SFTPGo) — note 96.

## Alternatives rejected

- **Broadcast the start of a lockout only** (the 2026-12-01 plan): see
  Why.
- **A coordinator server holding the counts:** a single point of failure
  on the login path.
- **Synchronous sharing (a login waits for the peers):** a slow or down
  peer would delay or block logins.
- **msgp payload:** JSON through `grid.JSONPool` needs no generated code,
  and its decoding is bounded by the bytes received (the msgp header
  issue of the next note does not apply).

## Tests (media-gw, golang:1.27.4)

- `internal/loginlimit/cluster_test.go`, three limiters wired as servers:
  round robin (3 failures in all lock every server), shared waits, a
  success on one server clears all, address and account limits across
  servers, only failures and clearing successes are published, `Apply`
  keeps a local attempt in flight, invalid events refused. Four mutations
  each caught: failure not published, `Apply` ending the attempt in
  flight, a remote success deleting a state in flight, every success
  published. The package passes 3 runs under `-race`.
- `cmd/login-limit-share_test.go`: queue bound and dropped count, the
  batch through grid's JSON payload, applying a received batch (nil,
  oversized, invalid event), a replacing built-in limiter keeps the
  publisher.
- `TestIAMBuiltinLoginLimits`, `TestSFTPAuthentication` and the
  builtin-limiter tests pass.
- **Live**, 4-node clusters (8 drives), `identity_builtin
  login_max_failures=3 login_backoff=0s login_lockout=1h`, three wrong
  SFTP passwords from one address on nodes 1, 2, 3, then the right one on
  every node:

  | | aursu.8 (published image) | this change |
  |---|---|---|
  | right password, same address, nodes 1–4 | accepted on all four | refused on all four |
  | right password, another address | accepted | accepted |
  | lockout log lines | none | one, on node 3 |

  With node 4 stopped, nodes 1–3 still lock the guesser out and let an
  honest client in; no panic, no error line.

- **Live, LDAP:** the same comparison over STS
  (`AssumeRoleWithLDAPIdentity`, OpenLDAP of the CI), `identity_ldap`
  limits 3 / `0s` / `1h` set by environment: on aursu.8 the right
  password after three wrong ones on nodes 1–3 is accepted on all four
  nodes; with this change it is refused on all four, accepted from
  another address, and node 3 logs the one lockout.

## Reviews (2026-12-03)

Two reviews of #137 (the second read it together with #138). Each point
was checked against the code.

**Changed:**

- **A server that only receives others' failures did not sweep the pair
  table.** `countFailureLocked` created pair states without
  `sweepLocked`; with the address and account limits on (the defaults)
  their creation swept anyway, but with only the pair limit, a server
  that takes no logins itself (all SFTP behind one node) kept every
  shared failure. It sweeps before a new pair state now.
  `TestApplySweeps`: 5000 shared failures that expire keep at most
  2 × `minSweep` states; without the sweep, 5000.
- **The counts in log-once lines.** `peersLogOnceIf` deduplicates by the
  text, so "N events not shared" with a different N each 100 ms would
  have written a line each time during a flood. `countLog` logs at once,
  then at most once a minute with the total since its last line.
  `TestCountLog`.
- **Pool reuse guard:** `TestLoginLimitBatchPoolReuse`, two batches in
  turn through `loginLimitBatchPool`, the second with only built-in
  events: no LDAP event of the first leaks in. (`JSONPool.new` zeroes the
  value; the test keeps it that way.)

**Not changed:**

- **"The LDAP publisher is lost when `identity_ldap` is reloaded at run
  time":** it is not dynamic (not in `config.SubSystemsDynamic`; a change
  takes a restart), and `sys.LDAPConfig` is assigned in one place, where
  the publisher is set; copies (`Clone`) share the limiter.
- **"One batch shared by parallel `Call`s races with the pool":**
  neither `SingleHandler.Call` nor `JSON.MarshalMsg` puts the value back;
  the goroutines only read it.
- **`globalIAMSys.Lock` → `RLock`:** `IAMSys` embeds a `sync.Mutex`; the
  lock is taken once per received batch to read a pointer.
- **`context.Background()` in the handler:** the other peer handlers do
  the same (32 against 2).
- **A race on `globalNotificationSys` at startup:** `initAllSubsystems`
  runs synchronously in `bootstrapTrace`, before `startLoginLimitShare`.
- **A spurious success event after an old lockout, two servers logging
  one lockout near the threshold, one queue for both limiters:**
  harmless (applying a success twice changes nothing), the 100 ms race
  the design accepts, and a full queue is already best-effort and logged.
