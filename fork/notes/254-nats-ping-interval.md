# 254 — NATS ping_interval reaches the client and takes a duration

Date: 2026-12-24. aursu.21 S37; planned 2026-12-22 (second docs audit
B1b #39, docs audit #10).

## What

- `GetNotifyNATS` (`internal/config/notify/parse.go`) reads
  `ping_interval` with `parseNATSPingInterval`: a duration of at least 1s
  (`60s`, `2m`, `1h30m`), or a plain number of seconds as before; empty or
  0 keeps the client's default. It is kept in seconds
  (`NATSArgs.PingInterval`, unchanged).
- `NATSArgs.connectNats` (`internal/event/target/nats.go`) passes it to the
  client as `nats.PingInterval` when it is above 0.
- The key's help says what it does: "interval of the client's pings to the
  server, e.g. 60s or 2m (a plain number is seconds); 0 keeps the NATS
  client's default of 2m". It said "in s,m,h,d. Disabled by default".

## Why

The value was parsed with `strconv.ParseInt` (so `60s`, as the help
suggested, was refused) and then never used: the client always pinged
every 2 minutes. Live, aursu.20 with `ping_interval=5`: no client PING
reached the NATS server in 16 s (below).

## Alternatives rejected

- **Drop the key:** configurations that set it would be refused as
  unknown on upgrade.
- **Accept days (`d`):** a ping interval of days has no use; the help no
  longer offers it.

## Limits

- Sub-second durations are refused; the value is whole seconds.

## Tests

- `internal/config/notify/nats-ping-interval_test.go`,
  `TestParseNATSPingInterval`: `""`, `0`, `60`, `60s`, `2m`, `1h30m`, `0s`
  accepted; `500ms`, `-5`, `-1s`, `1d`, `abc` refused.
- `internal/event/target/nats-ping-interval_contrib_test.go`,
  `TestNatsConnPingInterval` (an in-process NATS server): 7 s reaches the
  client; 0 leaves its default of 2m. On `master` (`b9e87f050`) it fails:
  "the client pings every 2m0s, want 7s".
- Mutation, caught: a plain number no longer read as seconds.
- Live (home repo `workspace/minio-fork/tools/s37-aursu21/nats-ping-interval.sh`,
  logs `nats-ping-interval-{aursu20,branch}.log`): nats-server 2.10.24 with
  protocol tracing, one event to start the target's connection, then
  16 s. aursu.20 with `ping_interval=5`: 0 client PINGs. The branch with
  `ping_interval=5s`: 3.
