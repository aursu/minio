// Copyright (c) 2015-2021 MinIO, Inc.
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
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"aead.dev/minisign"
	"github.com/minio/madmin-go/v3"
)

const (
	// envUpdateMirrorURLs lists, comma separated, the HTTPS URL prefixes an
	// admin may point `updateURL` at besides the fork's default feed.
	envUpdateMirrorURLs = "MINIO_UPDATE_MIRROR_URLS"

	maxUpdateRedirects = 10
	maxSignatureSize   = 1 << 20
	stagedUpdateTTL    = 10 * time.Minute

	// updateGitHubReleasePath is the only path on github.com a redirect of
	// the default feed may lead to: the fork's own release downloads.
	updateGitHubReleasePath = "/aursu/minio/releases/download/"
)

var (
	// maxUpdateBinarySize is a variable only so that tests can lower it.
	maxUpdateBinarySize = 1 << 30

	// updateDownloadBaseURL is where the default feed's release binaries
	// live. A variable only so that tests can point it at a local server.
	updateDownloadBaseURL = MinioReleaseDownloadURL

	// updateOriginPaths are the path prefixes a redirect may land on at the
	// host of the original request of the default feed (the feed's own
	// host, aursu.github.io). Any other path there is refused. A variable
	// only for tests.
	updateOriginPaths = []string{urlPathOf(MinioReleaseBaseURL)}

	// updateGitHubHosts are the host:port pairs a request for the default
	// feed may be redirected to, each with the path prefix the target must
	// have. The two githubusercontent CDN hosts allow any path: their asset
	// paths are opaque and change per download. A variable only for tests.
	updateGitHubHosts = map[string]string{
		"github.com:443":                           updateGitHubReleasePath,
		"objects.githubusercontent.com:443":        "",
		"release-assets.githubusercontent.com:443": "",
	}

	// updateTargetPath is the executable to replace. Empty in production,
	// which means the running executable; tests point it at a temp file.
	updateTargetPath = ""

	updateNow = time.Now

	// adminUpdateBusy serializes the admin update operations of this node.
	adminUpdateBusy atomic.Bool
)

func urlPathOf(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return "/"
	}
	return u.Path
}

func updateURLError(format string, args ...any) error {
	return AdminError{
		Code:       AdminUpdateUnexpectedFailure,
		Message:    fmt.Sprintf(format, args...),
		StatusCode: http.StatusBadRequest,
	}
}

func updateDisabledError() error {
	return AdminError{
		Code:       AdminUpdateApplyFailure,
		Message:    "in-place update is disabled (MINIO_UPDATE=off)",
		StatusCode: http.StatusMethodNotAllowed,
	}
}

func updateBusyError() error {
	return AdminError{
		Code:       AdminUpdateApplyFailure,
		Message:    "update already in progress",
		StatusCode: http.StatusConflict,
	}
}

// tryLockAdminUpdate takes the node-wide lock of whole admin update
// operations; a second request is refused, not queued. The returned func
// releases the lock.
func tryLockAdminUpdate() (unlock func(), ok bool) {
	if !adminUpdateBusy.CompareAndSwap(false, true) {
		return nil, false
	}
	return func() { adminUpdateBusy.Store(false) }, true
}

// updateMirrorPrefixes parses MINIO_UPDATE_MIRROR_URLS. Any invalid entry
// fails the whole list, so a typo never silently widens or narrows it.
func updateMirrorPrefixes() ([]*url.URL, error) {
	// The literal process environment: minio-pkg's env.Get resolves an
	// "env://" value by an HTTP request, and honors env.SetEnvOff during
	// config validation. Neither belongs on a source allowlist.
	raw, _ := os.LookupEnv(envUpdateMirrorURLs)
	if strings.HasPrefix(strings.TrimSpace(raw), "env://") {
		return nil, updateURLError("invalid %s: env:// values are not supported", envUpdateMirrorURLs)
	}
	var prefixes []*url.URL
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		p, err := url.Parse(entry)
		if err != nil || p.Scheme != "https" || p.Host == "" || p.User != nil ||
			p.RawQuery != "" || p.ForceQuery || p.Fragment != "" || p.Opaque != "" {
			return nil, updateURLError("invalid entry in %s: every entry must be an https URL without credentials, query or fragment", envUpdateMirrorURLs)
		}
		if hasDotSegment(p.Path) {
			return nil, updateURLError("invalid entry in %s: path must not contain . or .. segments", envUpdateMirrorURLs)
		}
		prefixes = append(prefixes, p)
	}
	return prefixes, nil
}

func hasDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." {
			return true
		}
	}
	return false
}

// underPrefix reports whether u has the scheme and exact host[:port] of
// prefix and a path at or below the prefix path, at a "/" boundary.
func underPrefix(u, prefix *url.URL) bool {
	if u.Scheme != prefix.Scheme || !strings.EqualFold(u.Host, prefix.Host) {
		return false
	}
	if hasDotSegment(u.Path) || hasDotSegment(u.EscapedPath()) || strings.Contains(u.Path, "\\") {
		return false
	}
	pp := strings.TrimSuffix(path.Clean("/"+prefix.Path), "/")
	return u.Path == pp || strings.HasPrefix(u.Path, pp+"/")
}

func underAnyPrefix(u *url.URL, prefixes []*url.URL) bool {
	for _, prefix := range prefixes {
		if underPrefix(u, prefix) {
			return true
		}
	}
	return false
}

func plainHTTPSURL(u *url.URL) bool {
	return u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == "" &&
		!u.ForceQuery && u.Fragment == "" && u.Opaque == ""
}

// parseUpdateURL parses the `updateURL` of an update request and refuses it,
// before any network request, unless it is the default feed or lies under a
// prefix of MINIO_UPDATE_MIRROR_URLS.
func parseUpdateURL(updateURL string) (*url.URL, error) {
	if updateURL == minioReleaseWindowsInfoURL {
		return nil, updateURLError("the fork publishes no signed Windows release binaries; set %s to a mirror that does", envUpdateMirrorURLs)
	}
	if updateURL == minioReleaseInfoURL {
		return url.Parse(updateURL)
	}
	u, err := url.Parse(updateURL)
	if err != nil {
		return nil, updateURLError("invalid update URL")
	}
	if !plainHTTPSURL(u) {
		return nil, updateURLError("update URL must be an https URL without credentials, query or fragment")
	}
	prefixes, err := updateMirrorPrefixes()
	if err != nil {
		return nil, err
	}
	if !underAnyPrefix(u, prefixes) {
		return nil, updateURLError("update URL is not the default release feed and not under %s", envUpdateMirrorURLs)
	}
	return u, nil
}

// validateUpdateBinaryURL accepts a release binary URL only under the
// default download base with a valid tag path, or under a configured mirror
// prefix. Peers run it on the URL they receive.
func validateUpdateBinaryURL(u *url.URL) error {
	if u == nil || !plainHTTPSURL(u) {
		return updateURLError("binary URL must be an https URL without credentials, query or fragment")
	}
	if s := u.String(); strings.HasPrefix(s, updateDownloadBaseURL) {
		parts := strings.Split(strings.TrimPrefix(s, updateDownloadBaseURL), "/")
		if len(parts) == 2 && releaseTagPattern.MatchString(parts[0]) && parts[1] == "minio-"+minioOSARCH {
			return nil
		}
		return updateURLError("binary URL is not a release asset of the default feed")
	}
	prefixes, err := updateMirrorPrefixes()
	if err != nil {
		return err
	}
	if !underAnyPrefix(u, prefixes) {
		return updateURLError("binary URL is not under the default feed and not under %s", envUpdateMirrorURLs)
	}
	return nil
}

func isDefaultUpdateSource(u *url.URL) bool {
	s := u.String()
	return s == minioReleaseInfoURL || s == minioReleaseWindowsInfoURL || strings.HasPrefix(s, updateDownloadBaseURL)
}

// newUpdateClient returns a client whose redirects must stay https and stay
// inside the GitHub hosts (default feed) or the mirror prefixes (mirror).
func newUpdateClient(rt http.RoundTripper, origin *url.URL) *http.Client {
	isDefault := isDefaultUpdateSource(origin)
	originHost := origin.Host
	return &http.Client{
		Transport: rt,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxUpdateRedirects {
				return fmt.Errorf("stopped after %d redirects", maxUpdateRedirects)
			}
			return checkUpdateRedirect(req.URL, isDefault, originHost)
		},
	}
}

func checkUpdateRedirect(u *url.URL, isDefault bool, originHost string) error {
	if u.Scheme != "https" || u.User != nil {
		return errors.New("redirect refused: target is not a plain https URL")
	}
	if isDefault {
		hostPort := strings.ToLower(u.Host)
		if u.Port() == "" {
			hostPort += ":443"
		}
		if prefix, ok := updateGitHubHosts[hostPort]; ok {
			// A listed host never falls through to the origin-host rule, so
			// github.com cannot lead to another repository.
			if hasDotSegment(u.Path) || hasDotSegment(u.EscapedPath()) || !strings.HasPrefix(u.Path, prefix) {
				return errors.New("redirect refused: target path is not allowed")
			}
			return nil
		}
		if strings.EqualFold(u.Host, originHost) {
			if hasDotSegment(u.Path) || hasDotSegment(u.EscapedPath()) {
				return errors.New("redirect refused: target path is not allowed")
			}
			for _, p := range updateOriginPaths {
				if strings.HasPrefix(u.Path, p) {
					return nil
				}
			}
			return errors.New("redirect refused: target path is outside the default feed")
		}
		return errors.New("redirect refused: target host is not allowed")
	}
	prefixes, err := updateMirrorPrefixes()
	if err != nil || !underAnyPrefix(u, prefixes) {
		return errors.New("redirect refused: target is outside the configured mirrors")
	}
	return nil
}

// fetchSignature downloads <binaryURL>.minisig, at most 1 MiB, status 200.
func fetchSignature(binaryURL *url.URL, mode string) ([]byte, error) {
	su := *binaryURL
	su.Path += ".minisig"
	if su.RawPath != "" {
		su.RawPath += ".minisig"
	}
	req, err := http.NewRequest(http.MethodGet, su.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", getUserAgent(mode))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	req = req.WithContext(ctx)
	resp, err := newUpdateClient(getUpdateTransport(30*time.Second), binaryURL).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSignatureSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSignatureSize {
		return nil, errors.New("signature is too large")
	}
	return b, nil
}

// verifyUpdateSignature authenticates bin against the fork's key and
// requires the signed trusted comment to name this platform's asset and the
// release tag being installed. Fail closed on every error.
func verifyUpdateSignature(bin, sigText []byte, tag string) error {
	pk, err := updateMinisignPubKey()
	if err != nil {
		return err
	}
	var sig minisign.Signature
	if err := sig.UnmarshalText(sigText); err != nil {
		return errors.New("malformed signature")
	}
	if !minisign.Verify(pk, bin, sigText) {
		return errors.New("signature verification failed")
	}
	if want := "minio-" + minioOSARCH + " " + tag; sig.TrustedComment != want {
		return errors.New("signature does not name this release asset")
	}
	return nil
}

// stagedUpdate records the one verified binary that commitBinary may commit,
// and the update operation (opID) that verified it. The record time is the
// moment this node finished verifying, so on a large cluster, where the
// coordinator verifies peers in throttled batches, stagedUpdateTTL runs from
// the end of this node's own verification.
type stagedUpdate struct {
	opID     string
	tag      string
	checksum []byte
	at       time.Time
}

const maxCanceledUpdateOps = 1024

// staged guards the staged record and the canceled operations with one lock,
// so a verification cannot publish its record after its abort.
var staged struct {
	mu       sync.Mutex
	s        *stagedUpdate
	canceled map[string]time.Time
}

// newUpdateOpID returns a random identifier for one admin update operation.
func newUpdateOpID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// parseUpdateOpID validates the operation id of a peer request. A missing id
// means the coordinator runs a version without operation binding.
func parseUpdateOpID(v string) (string, error) {
	if v == "" {
		return "", errors.New("request does not carry an update operation id, the coordinating node runs an older version")
	}
	if len(v) != 32 {
		return "", errors.New("invalid update operation id")
	}
	if _, err := hex.DecodeString(v); err != nil {
		return "", errors.New("invalid update operation id")
	}
	return v, nil
}

// clearStagedUpdateOf drops the record staged by operation opID, if that is
// the staged one. A record of another operation is left alone.
func clearStagedUpdateOf(opID string) {
	staged.mu.Lock()
	if staged.s != nil && staged.s.opID == opID {
		staged.s = nil
	}
	staged.mu.Unlock()
}

// abortStagedUpdate drops the record staged by operation opID, if that is the
// staged one, and marks opID canceled so a verification of it still in
// flight does not publish its record afterwards. A record of another
// operation is left alone.
func abortStagedUpdate(opID string) {
	staged.mu.Lock()
	defer staged.mu.Unlock()
	if staged.s != nil && staged.s.opID == opID {
		staged.s = nil
	}
	now := updateNow()
	if staged.canceled == nil {
		staged.canceled = make(map[string]time.Time)
	}
	for id, at := range staged.canceled {
		if now.Sub(at) > 2*stagedUpdateTTL {
			delete(staged.canceled, id)
		}
	}
	if len(staged.canceled) >= maxCanceledUpdateOps {
		var oldest string
		var oldestAt time.Time
		for id, at := range staged.canceled {
			if oldest == "" || at.Before(oldestAt) {
				oldest, oldestAt = id, at
			}
		}
		delete(staged.canceled, oldest)
	}
	staged.canceled[opID] = now
}

func updateOpCanceled(opID string) bool {
	staged.mu.Lock()
	defer staged.mu.Unlock()
	_, ok := staged.canceled[opID]
	return ok
}

// publishStagedUpdate stages s unless its operation was aborted meanwhile.
func publishStagedUpdate(s *stagedUpdate) error {
	staged.mu.Lock()
	defer staged.mu.Unlock()
	if _, ok := staged.canceled[s.opID]; ok {
		return errors.New("update operation was aborted")
	}
	staged.s = s
	return nil
}

// takeStagedUpdate returns the verification staged by operation opID, if
// fresh, and clears it, so a staged binary is committable at most once. A
// record of another operation is refused and left intact.
func takeStagedUpdate(opID string) (*stagedUpdate, error) {
	staged.mu.Lock()
	s := staged.s
	if s != nil && s.opID != opID {
		staged.mu.Unlock()
		return nil, errors.New("the staged update belongs to another update operation")
	}
	staged.s = nil
	staged.mu.Unlock()
	return checkStagedUpdate(s)
}

func checkStagedUpdate(s *stagedUpdate) (*stagedUpdate, error) {
	if s == nil {
		return nil, errors.New("no verified update is staged")
	}
	if updateNow().Sub(s.at) > stagedUpdateTTL {
		return nil, errors.New("staged update verification expired")
	}
	return s, nil
}

// stagedUpdateMatches reports, without consuming the record, whether a fresh
// verification of exactly this operation, tag and checksum is staged.
func stagedUpdateMatches(opID, tag string, sha256Sum []byte) bool {
	staged.mu.Lock()
	defer staged.mu.Unlock()
	s, err := checkStagedUpdate(staged.s)
	if err != nil {
		return false
	}
	return s.opID == opID && s.tag == tag && bytes.Equal(s.checksum, sha256Sum)
}

// releaseTagFromInfo returns the release tag of a "minio.<tag>" release
// name, refusing anything that is not a release tag of the fork.
func releaseTagFromInfo(releaseInfo string) (string, error) {
	tag := strings.TrimPrefix(releaseInfo, "minio.")
	if tag == releaseInfo || !releaseTagPattern.MatchString(tag) {
		return "", fmt.Errorf("unexpected release %q", releaseInfo)
	}
	return tag, nil
}

// updateTargetFile is the executable selfupdate replaces.
func updateTargetFile() (string, error) {
	if updateTargetPath != "" {
		return updateTargetPath, nil
	}
	return os.Executable()
}

// stagedFileChecksum hashes the file PrepareAndCheckBinary staged next to
// the target, the one CommitBinary will move into place.
func stagedFileChecksum() ([]byte, error) {
	target, err := updateTargetFile()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(filepath.Dir(target), "."+filepath.Base(target)+".new"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// updateMinisignPubKey resolves the release verification key. It reads the
// process environment directly: env.Get answers with the default while
// config validation has env lookups switched off, and also for an empty
// value. Unset means the fork's key; any set value must be a valid key.
func updateMinisignPubKey() (minisign.PublicKey, error) {
	var pk minisign.PublicKey
	v, set := os.LookupEnv(envMinisignPubKey)
	if !set {
		v = defaultMinisignPubkey
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return pk, errors.New("no minisign public key configured")
	}
	if err := pk.UnmarshalText([]byte(v)); err != nil {
		return pk, errors.New("invalid minisign public key")
	}
	return pk, nil
}

// updateV2Decision is the outcome of the verify phase of update type 2.
type updateV2Decision struct {
	// commit is true only when every node verified and this is no dry run.
	// When it is false, every peer is told to abort, also those whose
	// verification failed: a lost response does not prove nothing is staged.
	commit bool
}

// decideUpdateV2 implements all-or-none: results holds one entry per node
// (local included); a failed verification, or a local staged record that no
// longer matches, stops every commit. It rewrites the results of the nodes
// that did verify into "aborted" entries.
func decideUpdateV2(results map[string]madmin.ServerPeerUpdateStatus, local string, dryRun, localStagedOK bool) updateV2Decision {
	if r, ok := results[local]; ok && r.Err == "" && !localStagedOK {
		r.Err = "staged update no longer matches the verified release"
		r.UpdatedVersion = ""
		results[local] = r
	}
	return updateV2Decision{commit: abortUnlessUnanimous(results) == 0 && !dryRun}
}

// abortUnlessUnanimous implements all-or-none for update type 2: if any
// node failed verification, every node that verified is marked aborted.
// Returns the number of failed nodes.
func abortUnlessUnanimous(results map[string]madmin.ServerPeerUpdateStatus) int {
	failed := 0
	for _, r := range results {
		if r.Err != "" {
			failed++
		}
	}
	if failed == 0 {
		return 0
	}
	for k, r := range results {
		if r.Err == "" {
			r.Err = fmt.Sprintf("update aborted: verification failed on %d node(s)", failed)
			r.UpdatedVersion = ""
			results[k] = r
		}
	}
	return failed
}
