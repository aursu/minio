# 186 — Server update: signed for this asset and tag, approved sources, all nodes or none

Date: 2026-12-18. CVE-2026-150417 (`ServerUpdateHandler`, `updateURL`).

## Why

`mc admin update` (`ServerUpdateHandler`, `ServerUpdateV2Handler`) installs
the binary that the release information at `updateURL` points to. Note 78
added the fork's minisign key. At `ce366f3d1`, a server still installed
binaries that the fork never meant for it:

- **Wrong release, wrong platform.** The signature was checked over the
  bytes only. Any binary the fork ever signed was accepted, for any
  architecture and any release: an older release (a downgrade) or the arm64
  binary on amd64. The signed trusted comment (`minio-linux-<arch> <tag>`,
  `release-binaries.yml`) was never compared. Release metadata from an
  admin-chosen URL decided what counted as "newer".
- **Signing switched off.** `MINIO_UPDATE_MINISIGN_PUBKEY=" "` disabled
  signature checking, because `env.Get` trims the value to an empty string
  and an empty key meant no verifier.
- **Any source.** `updateURL` could name any scheme and host. The server
  fetched metadata, binary and signature from it and followed every
  redirect.
- **`MINIO_UPDATE=off` only on the admin routes.** The peer routes
  `/verifybinary` and `/commitbinary` and the verify/commit helpers did not
  check it.
- **Commit not tied to a verification.** `/commitbinary` installed whatever
  staged `.minio.new` existed. That could be from a failed, older,
  overlapping or dry-run operation.
- **Partial V2 updates.** A V2 update committed and restarted every node
  that verified, even when others failed.

The regression tests in `cmd/update-security*_test.go` failed on the
unchanged code: 41 failures, one per case above.

## What

- **Signature** (`verifyUpdateSignature`, `cmd/update-security.go`):
  - The key is `MINIO_UPDATE_MINISIGN_PUBKEY` when set and the fork's key
    otherwise. An empty, blank or malformed value is an error and never
    falls back to the fork's key. It is read with `os.LookupEnv`, so
    `env.SetEnvOff` during config validation does not change it.
  - The server fetches `<binary URL>.minisig` itself (at most 1 MiB, status
    200) and runs `minisign.Verify` over the exact bytes, which also
    authenticates the trusted comment.
  - The comment must equal `minio-<os>-<arch> <tag>`, where the tag comes
    from the release information. The release time must be strictly later
    than the running one.
  - `verifyBinary` checks all of this on every node, peers included. The
    SHA-256 from the release information is checked after the signature.
- **Sources** (`parseUpdateURL`, `validateUpdateBinaryURL`,
  `checkUpdateRedirect`):
  - `updateURL` must be the default feed, or an HTTPS URL under a prefix in
    the new `MINIO_UPDATE_MIRROR_URLS` (comma-separated HTTPS prefixes, read
    literally). Anything else is refused before any request.
  - A mirror prefix matches at a `/` boundary. Dot segments are refused.
  - Peers check the binary URL they receive.
  - Every redirect must stay HTTPS and stay inside the same policy.
    - github.com is allowed only under `/aursu/minio/releases/download/`.
    - The feed host is allowed only under the feed path.
    - The two GitHub asset hosts are allowed with any path, because their
      paths are opaque.
  - The Windows default feed is refused: the fork publishes no Windows
    binaries.
- **Disabled means disabled.** `MINIO_UPDATE=off` is checked in both admin
  handlers (after authorization), in the three peer handlers, and in
  `downloadBinary`, `verifyBinary` and `commitBinary`, before any I/O.
- **Operation binding** (`cmd/update-fanout.go`, `cmd/update-security.go`):
  - Each admin update has a random operation ID. It is sent with verify,
    commit and abort (form value `opid`).
  - A node keeps one staged record: operation ID, tag, SHA-256 and time.
    Commit needs an exact match, younger than 10 minutes. A commit with
    another operation's ID leaves the record alone. A matching attempt
    consumes it, and the staged file is re-hashed before the rename.
  - A verification that takes longer than the record's lifetime commits
    nowhere: the coordinator aborts every node.
  - Commit and abort calls outlive the admin request, so a client that
    disconnects cannot stop them halfway.
  - Abort is its own peer route, `/abortbinary`. A node on the previous
    release answers it with "unknown method", never with a commit. Abort
    clears only the record of its own operation. It also marks the
    operation cancelled, so a verification still in flight does not publish
    a record afterwards.
  - Only one admin update runs on a node at a time. A second one gets 409.
- **All nodes or none** (design choice of #251; `applyUpdateV1`,
  `applyUpdateV2`):
  - If any node fails verification, or the run is a dry run, no node
    commits and every peer gets an abort.
  - If a commit fails, the local node does not commit and no node restarts.
    Peers that already committed keep the new binary on disk, not running,
    and report "committed but not restarted".
- **Limits** on downloads: metadata and signature at most 1 MiB, binary at
  most 1 GiB. Oversized and failed responses are closed without draining,
  and requests have deadlines.
- **Workers.** `WithNPeersThrottled` (`cmd/notification.go`) uses at least
  one worker. With `GOMAXPROCS=1` the distributed verify dereferenced nil.
- **Hotfix builds** (`make hotfix`) are not update targets. They carry the
  time of the release they patch, so the server never sees them as newer.
  The target stays as upstream has it.

## Effect on operators

- A mirror must be listed in `MINIO_UPDATE_MIRROR_URLS` on every node, for
  example `MINIO_UPDATE_MIRROR_URLS=https://mirror.example/minio/`. The
  mirror layout of note 78 is unchanged. Its `.minisig` files must be the
  release assets' own signatures, so that their trusted comment names the
  asset and the tag.
- **Mixed versions.** A coordinator on the previous release sends no
  operation ID. A node with this change refuses its verify and commit and
  says that the coordinator is older. Update from the previous release by
  replacing binaries or images, or run `mc admin update` against a node
  that already has this change.
- Error texts are new for refused sources, keys, signatures and operations.
  The JSON shape of the update responses is unchanged.

## Alternatives rejected

- **Remove self-update entirely** (one public fork does this). That would
  retire the signed update path and the mirror workflow of note 78.
- **Accept any HTTPS mirror.** Authenticity would rest on the signature
  alone, but the server would still fetch from any host an admin names.
- **Bump `peerRESTVersion`** to separate old and new peers. That would break
  every other peer call in a mixed cluster. A new route affects only the
  update.

## Limits

- The commit phase is not atomic. When a peer commit fails after others
  succeeded, those peers hold the new binary on disk and run it at their
  next restart. Nothing is rolled back.
- Signing authenticates the fork's key, not the release process. Anyone
  holding `MINISIGN_SECRET_KEY` can sign an update.

## Tests

`go test ./cmd -run 'Test.*(ServerUpdate|InplaceUpdate|VerifyBinary|CommitBinary|AbortBinary|ReleaseBinaryURL|DownloadReleaseData|ParseReleaseData|UpdateMirror|UpdateSignature|WithNPeers)'`
covers each case above. It uses local TLS servers, ephemeral minisign keys
and a temporary target file instead of the test binary. Both handlers are
driven through the admin router with stub peers. The tests also pass with
`-race`, and the full `./cmd` suite passes.
