# 146 — `--check-config`: what a real start refuses, the check refuses too

Date: 2026-12-12.

## What

Four kinds of configuration made `minio server --check-config` answer
"valid", exit 0, while a real start with the same arguments and
environment exits (review 09 of #185–#190, items 1.4.1, 1.4.2, 2.1–2.4).
The check now runs what the real start runs at those points.

1. **Storage class against every pool** (`checkSubSysConfig`). After each
   pool's `storageclass.LookupConfig`, it takes the parity of the first
   pool through `ecDrivesNoConfig` and checks it with
   `storageclass.ValidateParity` against every pool's drives per set, as
   `newErasureServerPools` does. This catches:
   - pools whose set sizes differ (8 then 4 drives per set) when no
     storage class is set: the second pool fails with the first pool's
     default parity;
   - a parity above half of a 1- or 2-drive set, which `LookupConfig` does
     not check.

   With no storage class variable set, the finding names `args`: the
   layout is the cause.
2. **Distributed endpoints** (`distributedEndpoints`, two steps). For URL
   endpoints on more than one `host:port`:
   - port 0 in `--address`/`MINIO_ADDRESS` is refused
     (`serverHandleCmdArgs`);
   - an `https://` first endpoint without certificates, or `http://` with
     them, is refused (`serverMain`).

   The real start decides "distributed" after resolving the hosts; the
   check resolves nothing, and every multi-server tenant has URL endpoints
   on several hosts.
3. **KES and MinIO KMS** (`checkKMSConfig`). `kms.Connect` runs for every
   KMS kind, not only for a static key, on a context cancelled beforehand
   and with the real start's CA directory. `Connect` parses every value
   and loads every file before it first uses the network (`GenerateKey`,
   which the check does not call). The KES certificate watcher and
   key-cache refresher it starts return at once on the cancelled context.
4. **`--ftp` and `--sftp`**. The argument parsing and file loading of
   `startFTPServer` and `startSFTPServer`, which a real start runs only
   after the server is up, moved into `ftpServerOptions` and
   `sftpServerConfig`. Both the start and a new step of the check call
   them. `ftpServerOptions` also loads the FTP TLS pair, which goftp
   otherwise loads in `ListenAndServe`; a real start with a bad pair now
   exits a moment earlier, with the same outcome.

Note 131 is corrected where it described the KMS and storage class steps.

## Why

The Operator runs the check before a configuration change and, on exit 0,
restarts every server at once. Each of these false valids therefore takes
the whole tenant down. Realistic triggers:

- an ordinary pool expansion with smaller sets (1.4.2);
- a certificate volume without `public.crt`/`private.key` behind `https://`
  endpoints (2.1);
- a tenant with `spec.kes` and a key that does not parse (2.3);
- `features.enableSFTP`, for which the Operator itself passes
  `--sftp ssh-private-key=<certs>/private.key`, with no such file (2.4).

Port 0 (2.2) and 1–2-drive sets (1.4.1) are less likely; they are fixed
because the same code paths cover them.

## Alternatives rejected

- **A new `kms.ValidateConfig` without the goroutines** (the review's
  proposal). It would mean a second copy of `Connect`'s parsing to keep in
  step. A context cancelled before the call makes the two goroutines
  return at once, and the check runs the very code of the start.
- **Copy the FTP/SFTP checks into the check.** That is the same objection:
  moving them into functions both call keeps one copy.
- **Resolve the hosts to decide "distributed"** as a real start does. The
  check pod must not resolve: `UpdateIsLocal` retries forever on
  Kubernetes until an endpoint names the pod itself (note 131).

## Not changed

These stay as review 09 classified them:
- `ilm` values (`ignored`, no outage);
- the false invalids 1.3.1/1.3.2, not reachable in the Operator's pod;
- labels (1.5.x, 3.1);
- `--log-dir`, which the Operator does not pass.

An unreachable KES or KMS stays outside the check by design.

## Tests

- `TestCheckConfigFatalAtStart`, 23 cases, each class with a control that
  must stay valid:
  - pools 8+4 / 4+8 / 8+4 with EC:2;
  - 2 drives with EC:2 / EC:1;
  - https without certificates, http with certificates, https with
    certificates, http on one server with certificates;
  - port 0 distributed / on one server;
  - KES: API key, missing client certificate, empty endpoint, well-formed
    but unreachable;
  - MinIO KMS: API key, well-formed;
  - `--sftp`: missing key, no key, key present;
  - `--ftp`: bogus argument, missing TLS pair, the server's certificates.

  With master's check the 13 non-control cases fail. All 23 pass here,
  together with the existing `TestCheckConfig*` tests (`-race`).
- **Live, the review 09 pair stand.** Each configuration goes through
  `--check-config` and through a real start of the same binary,
  `--network none`, on media-gw. Exactly 22 cases change against the
  2026-12-10 logs, all from "check 0, start exits" to "check 2, start
  exits":
  - 1.4.1 ×3, 1.4.2 ×2;
  - 2.1 ×2, 2.2 ×2;
  - KES ×7, MinIO KMS ×2;
  - FTP ×2, SFTP ×2.

  No other verdict changes, so no new false invalid.
