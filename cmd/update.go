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
	"bufio"
	"bytes"
	"context"
	"crypto"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/klauspost/compress/zstd"
	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/minio/internal/logger"
	"github.com/minio/pkg/v3/env"
	xnet "github.com/minio/pkg/v3/net"
	"github.com/minio/selfupdate"
	gopsutilcpu "github.com/shirou/gopsutil/v3/cpu"
)

const (
	envMinisignPubKey = "MINIO_UPDATE_MINISIGN_PUBKEY"
	updateTimeout     = 10 * time.Second

	// updateBinaryTimeout bounds one whole binary download, so an endless
	// response cannot hold the admin update lock forever.
	updateBinaryTimeout = 30 * time.Minute
)

var (
	// Newer official download info URLs appear earlier below.
	minioReleaseInfoURL = MinioReleaseURL + "minio.sha256sum"

	// For windows our files have .exe additionally.
	minioReleaseWindowsInfoURL = MinioReleaseURL + "minio.exe.sha256sum"

	// Seams for tests, which must never stage or commit over the test binary.
	updatePrepareFn = selfupdate.PrepareAndCheckBinary
	updateCommitFn  = selfupdate.CommitBinary
)

// minioVersionToReleaseTime - parses a standard official release
// MinIO version string.
//
// An official binary's version string is the release time formatted
// with RFC3339 (in UTC) - e.g. `2017-09-29T19:16:56Z`
func minioVersionToReleaseTime(version string) (releaseTime time.Time, err error) {
	return time.Parse(time.RFC3339, version)
}

// releaseTimeToReleaseTag - converts a time to a string formatted as
// an official MinIO release tag.
//
// An official minio release tag looks like:
// `RELEASE.2017-09-29T19-16-56Z`
func releaseTimeToReleaseTag(releaseTime time.Time) string {
	return "RELEASE." + releaseTime.Format(MinioReleaseTagTimeLayout)
}

// releaseTagToReleaseTime - reverse of `releaseTimeToReleaseTag()`
func releaseTagToReleaseTime(releaseTag string) (releaseTime time.Time, err error) {
	fields := strings.Split(releaseTag, ".")
	if len(fields) < 2 || len(fields) > 4 {
		return releaseTime, fmt.Errorf("%s is not a valid release tag", releaseTag)
	}
	if fields[0] != "RELEASE" {
		return releaseTime, fmt.Errorf("%s is not a valid release tag", releaseTag)
	}
	return time.Parse(MinioReleaseTagTimeLayout, fields[1])
}

// getModTime - get the file modification time of `path`
func getModTime(path string) (t time.Time, err error) {
	// Convert to absolute path
	absPath, err := filepath.Abs(path)
	if err != nil {
		return t, fmt.Errorf("Unable to get absolute path of %s. %w", path, err)
	}

	// Version is minio non-standard, we will use minio binary's
	// ModTime as release time.
	fi, err := Stat(absPath)
	if err != nil {
		return t, fmt.Errorf("Unable to get ModTime of %s. %w", absPath, err)
	}

	// Return the ModTime
	return fi.ModTime().UTC(), nil
}

// GetCurrentReleaseTime - returns this process's release time.  If it
// is official minio version, parsed version is returned else minio
// binary's mod time is returned.
func GetCurrentReleaseTime() (releaseTime time.Time, err error) {
	if releaseTime, err = minioVersionToReleaseTime(Version); err == nil {
		return releaseTime, err
	}

	// Looks like version is minio non-standard, we use minio
	// binary's ModTime as release time:
	return getModTime(os.Args[0])
}

// IsDocker - returns if the environment minio is running in docker or
// not. The check is a simple file existence check.
//
// https://github.com/moby/moby/blob/master/daemon/initlayer/setup_unix.go
// https://github.com/containers/podman/blob/master/libpod/runtime.go
//
//	"/.dockerenv":        "file",
//	"/run/.containerenv": "file",
func IsDocker() bool {
	var err error
	for _, envfile := range []string{
		"/.dockerenv",
		"/run/.containerenv",
	} {
		_, err = os.Stat(envfile)
		if err == nil {
			return true
		}
	}
	if osIsNotExist(err) {
		// if none of the files are present we may be running inside
		// CRI-O, Containerd etc..
		// Fallback to our container specific ENVs if they are set.
		return env.IsSet("MINIO_ACCESS_KEY_FILE")
	}

	// Log error, as we will not propagate it to caller
	internalLogIf(GlobalContext, err)

	return err == nil
}

// IsDCOS returns true if minio is running in DCOS.
func IsDCOS() bool {
	// http://mesos.apache.org/documentation/latest/docker-containerizer/
	// Mesos docker containerizer sets this value
	return env.Get("MESOS_CONTAINER_NAME", "") != ""
}

// IsKubernetes returns true if minio is running in kubernetes.
func IsKubernetes() bool {
	// Kubernetes env used to validate if we are
	// indeed running inside a kubernetes pod
	// is KUBERNETES_SERVICE_HOST
	// https://github.com/kubernetes/kubernetes/blob/master/pkg/kubelet/kubelet_pods.go#L541
	return env.Get("KUBERNETES_SERVICE_HOST", "") != ""
}

// IsBOSH returns true if minio is deployed from a bosh package
func IsBOSH() bool {
	// "/var/vcap/bosh" exists in BOSH deployed instance.
	_, err := os.Stat("/var/vcap/bosh")
	if osIsNotExist(err) {
		return false
	}

	// Log error, as we will not propagate it to caller
	internalLogIf(GlobalContext, err)

	return err == nil
}

// MinIO Helm chart uses DownwardAPIFile to write pod label info to /podinfo/labels
// More info: https://kubernetes.io/docs/tasks/inject-data-application/downward-api-volume-expose-pod-information/#store-pod-fields
// Check if this is Helm package installation and report helm chart version
func getHelmVersion(helmInfoFilePath string) string {
	// Read the file exists.
	helmInfoFile, err := Open(helmInfoFilePath)
	if err != nil {
		// Log errors and return "" as MinIO can be deployed
		// without Helm charts as well.
		if !osIsNotExist(err) {
			reqInfo := (&logger.ReqInfo{}).AppendTags("helmInfoFilePath", helmInfoFilePath)
			ctx := logger.SetReqInfo(GlobalContext, reqInfo)
			internalLogIf(ctx, err)
		}
		return ""
	}
	defer helmInfoFile.Close()
	scanner := bufio.NewScanner(helmInfoFile)
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), "chart=") {
			helmChartVersion := strings.TrimPrefix(scanner.Text(), "chart=")
			// remove quotes from the chart version
			return strings.Trim(helmChartVersion, `"`)
		}
	}

	return ""
}

// IsSourceBuild - returns if this binary is a non-official build from
// source code.
func IsSourceBuild() bool {
	_, err := minioVersionToReleaseTime(Version)
	return err != nil
}

// IsPCFTile returns if server is running in PCF
func IsPCFTile() bool {
	return env.Get("MINIO_PCF_TILE_VERSION", "") != ""
}

// DO NOT CHANGE USER AGENT STYLE.
// The style should be
//
//	MinIO (<OS>; <ARCH>[; <MODE>][; dcos][; kubernetes][; docker][; source]) MinIO/<VERSION> MinIO/<RELEASE-TAG> MinIO/<COMMIT-ID> [MinIO/universe-<PACKAGE-NAME>] [MinIO/helm-<HELM-VERSION>]
//
// Any change here should be discussed by opening an issue at
// https://github.com/minio/minio/issues.
func getUserAgent(mode string) string {
	userAgentParts := []string{}
	// Helper function to concisely append a pair of strings to a
	// the user-agent slice.
	uaAppend := func(p, q string) {
		userAgentParts = append(userAgentParts, p, q)
	}
	uaAppend(MinioUAName, " (")
	uaAppend("", runtime.GOOS)
	uaAppend("; ", runtime.GOARCH)
	if mode != "" {
		uaAppend("; ", mode)
	}
	if IsDCOS() {
		uaAppend("; ", "dcos")
	}
	if IsKubernetes() {
		uaAppend("; ", "kubernetes")
	}
	if IsDocker() {
		uaAppend("; ", "docker")
	}
	if IsBOSH() {
		uaAppend("; ", "bosh")
	}
	if IsSourceBuild() {
		uaAppend("; ", "source")
	}

	uaAppend(" ", Version)
	uaAppend(" ", ReleaseTag)
	uaAppend(" ", CommitID)
	if IsDCOS() {
		universePkgVersion := env.Get("MARATHON_APP_LABEL_DCOS_PACKAGE_VERSION", "")
		// On DC/OS environment try to the get universe package version.
		if universePkgVersion != "" {
			uaAppend(" universe-", universePkgVersion)
		}
	}

	if IsKubernetes() {
		// In Kubernetes environment, try to fetch the helm package version
		helmChartVersion := getHelmVersion("/podinfo/labels")
		if helmChartVersion != "" {
			uaAppend(" helm-", helmChartVersion)
		}
		// In Kubernetes environment, try to fetch the Operator, VSPHERE plugin version
		opVersion := env.Get("MINIO_OPERATOR_VERSION", "")
		if opVersion != "" {
			uaAppend(" operator-", opVersion)
		}
		vsphereVersion := env.Get("MINIO_VSPHERE_PLUGIN_VERSION", "")
		if vsphereVersion != "" {
			uaAppend(" vsphere-plugin-", vsphereVersion)
		}
	}

	if IsPCFTile() {
		pcfTileVersion := env.Get("MINIO_PCF_TILE_VERSION", "")
		if pcfTileVersion != "" {
			uaAppend(" pcf-tile-", pcfTileVersion)
		}
	}
	uaAppend("; ", "")

	if cpus, err := gopsutilcpu.Info(); err == nil && len(cpus) > 0 {
		cpuMap := make(map[string]struct{}, len(cpus))
		coreMap := make(map[string]struct{}, len(cpus))
		for i := range cpus {
			cpuMap[cpus[i].PhysicalID] = struct{}{}
			coreMap[cpus[i].CoreID] = struct{}{}
		}
		cpu := cpus[0]
		uaAppend(" CPU ", fmt.Sprintf("(total_cpus:%d, total_cores:%d; vendor:%s; family:%s; model:%s; stepping:%d; model_name:%s)",
			len(cpuMap), len(coreMap), cpu.VendorID, cpu.Family, cpu.Model, cpu.Stepping, cpu.ModelName))
	}
	uaAppend(")", "")

	return strings.Join(userAgentParts, "")
}

func downloadReleaseURL(u *url.URL, timeout time.Duration, mode string) (content string, err error) {
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return content, AdminError{
			Code:       AdminUpdateUnexpectedFailure,
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		}
	}
	req.Header.Set("User-Agent", getUserAgent(mode))

	// A deadline for the whole exchange, body included: a response that
	// trickles forever must not hold the admin update lock.
	ctx, cancel := context.WithTimeout(context.Background(), 3*timeout)
	defer cancel()
	req = req.WithContext(ctx)

	client := newUpdateClient(getUpdateTransport(timeout), u)
	resp, err := client.Do(req)
	if err != nil {
		if xnet.IsNetworkOrHostDown(err, false) {
			return content, AdminError{
				Code:       AdminUpdateURLNotReachable,
				Message:    err.Error(),
				StatusCode: http.StatusServiceUnavailable,
			}
		}
		return content, AdminError{
			Code:       AdminUpdateUnexpectedFailure,
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		}
	}
	if resp == nil {
		return content, AdminError{
			Code:       AdminUpdateUnexpectedFailure,
			Message:    fmt.Sprintf("No response from server to download URL %s", u),
			StatusCode: http.StatusInternalServerError,
		}
	}
	// Closed without draining: the body is untrusted and may never end.
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return content, AdminError{
			Code:       AdminUpdateUnexpectedFailure,
			Message:    fmt.Sprintf("Error downloading URL %s. Response: %v", u, resp.Status),
			StatusCode: resp.StatusCode,
		}
	}

	contentBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxSignatureSize))
	if err != nil {
		return content, AdminError{
			Code:       AdminUpdateUnexpectedFailure,
			Message:    fmt.Sprintf("Error reading response. %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	return string(contentBytes), nil
}

func releaseInfoToReleaseTime(releaseInfo string) (releaseTime time.Time, err error) {
	// Split release of style minio.RELEASE.2019-08-21T19-40-07Z.<hotfix>
	nfields := strings.SplitN(releaseInfo, ".", 2)
	if len(nfields) != 2 {
		err = fmt.Errorf("Unknown release information `%s`", releaseInfo)
		return releaseTime, err
	}
	if nfields[0] != "minio" {
		err = fmt.Errorf("Unknown release `%s`", releaseInfo)
		return releaseTime, err
	}

	releaseTime, err = releaseTagToReleaseTime(nfields[1])
	if err != nil {
		err = fmt.Errorf("Unknown release tag format. %w", err)
	}
	return releaseTime, err
}

// parseReleaseData - parses release info file content fetched from
// official minio download server.
//
// The expected format is a single line with two words like:
//
// fbe246edbd382902db9a4035df7dce8cb441357d minio.RELEASE.2016-10-07T01-16-39Z.<hotfix_optional>
//
// The second word must be `minio.` appended to a standard release tag.
func parseReleaseData(data string) (sha256Sum []byte, releaseTime time.Time, releaseInfo string, err error) {
	defer func() {
		if err != nil {
			err = AdminError{
				Code:       AdminUpdateUnexpectedFailure,
				Message:    err.Error(),
				StatusCode: http.StatusInternalServerError,
			}
		}
	}()

	fields := strings.Fields(data)
	if len(fields) != 2 {
		err = fmt.Errorf("Unknown release data `%s`", data)
		return sha256Sum, releaseTime, releaseInfo, err
	}

	sha256Sum, err = hex.DecodeString(fields[0])
	if err != nil {
		return sha256Sum, releaseTime, releaseInfo, err
	}

	releaseInfo = fields[1]

	releaseTime, err = releaseInfoToReleaseTime(releaseInfo)
	return sha256Sum, releaseTime, releaseInfo, err
}

func getUpdateTransport(timeout time.Duration) http.RoundTripper {
	var updateTransport http.RoundTripper = &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           xhttp.NewInternodeDialContext(timeout, globalTCPOptions),
		IdleConnTimeout:       timeout,
		TLSHandshakeTimeout:   timeout,
		ExpectContinueTimeout: timeout,
		TLSClientConfig: &tls.Config{
			RootCAs:            globalRootCAs,
			ClientSessionCache: tls.NewLRUClientSessionCache(tlsClientSessionCacheSize),
		},
		DisableCompression: true,
	}
	return updateTransport
}

func getLatestReleaseTime(u *url.URL, timeout time.Duration, mode string) (sha256Sum []byte, releaseTime time.Time, releaseTag string, err error) {
	data, err := downloadReleaseURL(u, timeout, mode)
	if err != nil {
		return sha256Sum, releaseTime, releaseTag, err
	}

	var releaseInfo string
	sha256Sum, releaseTime, releaseInfo, err = parseReleaseData(data)
	return sha256Sum, releaseTime, strings.TrimPrefix(releaseInfo, "minio."), err
}

const (
	// Kubernetes deployment doc link.
	kubernetesDeploymentDoc = "https://aursu.github.io/minio/operations/deployments/kubernetes.html"

	// Mesos deployment doc link.
	mesosDeploymentDoc = "https://aursu.github.io/minio/operations/deployments/kubernetes.html"
)

func getDownloadURL(releaseTag string) (downloadURL string) {
	// Check if we are in DCOS environment, return
	// deployment guide for update procedures.
	if IsDCOS() {
		return mesosDeploymentDoc
	}

	// Check if we are in kubernetes environment, return
	// deployment guide for update procedures.
	if IsKubernetes() {
		return kubernetesDeploymentDoc
	}

	// Check if we are docker environment, return docker update command
	if IsDocker() {
		// Construct release tag name.
		return fmt.Sprintf("docker pull ghcr.io/aursu/minio:%s", releaseTag)
	}

	// For binary only installations, we return link to the release binary.
	return MinioReleaseDownloadURL + releaseTag + "/minio-" + minioOSARCH
}

// releaseTagPattern - a release tag as the fork names them,
// RELEASE.<UTC time>[.<suffix>...], e.g. RELEASE.2026-12-01T00-00-00Z.aursu.7.
var releaseTagPattern = regexp.MustCompile(`^RELEASE\.[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}Z(\.[A-Za-z0-9-]+){0,2}$`)

// releaseBinaryURL - the URL of the release binary named by releaseInfo
// ("minio.<release tag>") that the release information file at infoURL
// describes. For the default information file the binary is the release
// asset minio-<os>-<arch> on GitHub; for any other URL (a mirror) it sits
// next to the information file as <releaseInfo>, as on dl.min.io.
// Its minisign signature is the binary URL + ".minisig" in both cases.
func releaseBinaryURL(infoURL *url.URL, releaseInfo string) (*url.URL, error) {
	tag := strings.TrimPrefix(releaseInfo, "minio.")
	if tag == releaseInfo || !releaseTagPattern.MatchString(tag) {
		return nil, fmt.Errorf("unexpected release tag %q", tag)
	}
	if infoURL.String() == minioReleaseInfoURL {
		return url.Parse(updateDownloadBaseURL + tag + "/minio-" + minioOSARCH)
	}
	u := *infoURL
	u.Path = path.Join(path.Dir(u.Path), releaseInfo)
	return &u, nil
}

func getUpdateReaderFromURL(u *url.URL, transport http.RoundTripper, mode string) (io.ReadCloser, error) {
	clnt := newUpdateClient(transport, u)
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, AdminError{
			Code:       AdminUpdateUnexpectedFailure,
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		}
	}

	req.Header.Set("User-Agent", getUserAgent(mode))

	// One deadline for the whole download, released when the body is closed.
	ctx, cancel := context.WithTimeout(context.Background(), updateBinaryTimeout)
	req = req.WithContext(ctx)

	resp, err := clnt.Do(req)
	if err != nil {
		cancel()
		if xnet.IsNetworkOrHostDown(err, false) {
			return nil, AdminError{
				Code:       AdminUpdateURLNotReachable,
				Message:    err.Error(),
				StatusCode: http.StatusServiceUnavailable,
			}
		}
		return nil, AdminError{
			Code:       AdminUpdateUnexpectedFailure,
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		}
	}
	if resp.StatusCode != http.StatusOK {
		// No draining: the body is untrusted and may never end.
		resp.Body.Close()
		cancel()
		return nil, AdminError{
			Code:       AdminUpdateUnexpectedFailure,
			Message:    fmt.Sprintf("Error downloading URL %s. Response: %v", u, resp.Status),
			StatusCode: resp.StatusCode,
		}
	}
	return &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}, nil
}

// cancelOnClose releases the request context of a download with its body.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

var updateInProgress atomic.Uint32

// Function to get the reader from an architecture
func downloadBinary(u *url.URL, mode string) (binCompressed []byte, bin []byte, err error) {
	if globalInplaceUpdateDisabled {
		return nil, nil, updateDisabledError()
	}
	if err = validateUpdateBinaryURL(u); err != nil {
		return nil, nil, err
	}
	transport := getUpdateTransport(30 * time.Second)
	reader, err := getUpdateReaderFromURL(u, transport, mode)
	if err != nil {
		return nil, nil, err
	}
	// Close without draining: an oversized or endless body must not be read on.
	defer reader.Close()

	// Plain buffers: the caller keeps the returned slices, and the encoder's
	// goroutines must be finished (Close) before anything is released.
	var b, bc bytes.Buffer
	w, err := zstd.NewWriter(&bc)
	if err != nil {
		return nil, nil, err
	}

	lr := &io.LimitedReader{R: reader, N: int64(maxUpdateBinarySize) + 1}
	if _, err = io.Copy(w, io.TeeReader(lr, &b)); err != nil {
		w.Close()
		return nil, nil, err
	}
	if lr.N <= 0 {
		w.Close()
		return nil, nil, errors.New("release binary is too large")
	}

	if err = w.Close(); err != nil {
		return nil, nil, err
	}
	return bc.Bytes(), b.Bytes(), nil
}

const (
	// The fork's release signing key (minisign key ID 2E3AFDFB5DE980EF);
	// release-binaries.yml signs every release binary with its secret half.
	// Update this whenever the key is rotated (fork/notes/78-self-update.md).
	defaultMinisignPubkey = "RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16"
)

func verifyBinary(opID string, u *url.URL, sha256Sum []byte, releaseInfo, mode string, reader io.Reader) (err error) {
	if globalInplaceUpdateDisabled {
		return updateDisabledError()
	}
	if updateOpCanceled(opID) {
		return errors.New("update operation was aborted")
	}

	if !updateInProgress.CompareAndSwap(0, 1) {
		// Another operation owns the staged record; leave it alone.
		return errors.New("update already in progress")
	}
	defer updateInProgress.Store(0)

	// An earlier verification of this operation is no longer committable,
	// whatever happens next. The record of another operation stays until
	// this verification publishes its own.
	clearStagedUpdateOf(opID)

	applyErr := func(format string, args ...any) error {
		return AdminError{
			Code:       AdminUpdateApplyFailure,
			Message:    fmt.Sprintf(format, args...) + ", do not restart the servers yet",
			StatusCode: http.StatusInternalServerError,
		}
	}

	tag, err := releaseTagFromInfo(releaseInfo)
	if err != nil {
		return applyErr("server update failed with: %s", err)
	}
	lrTime, err := releaseInfoToReleaseTime(releaseInfo)
	if err != nil {
		return applyErr("server update failed with: %s", err)
	}
	if currentReleaseTime.IsZero() || currentReleaseTime.Equal(timeSentinel) {
		return applyErr("server update failed with: release time of the running version is unrecognized")
	}
	if !lrTime.After(currentReleaseTime) {
		return applyErr("server update failed with: release %s is not newer than the running version", tag)
	}

	// The peer checks the URL it was sent, not only the node that sent it.
	if err = validateUpdateBinaryURL(u); err != nil {
		return err
	}

	opts := selfupdate.Options{
		Hash:       crypto.SHA256,
		Checksum:   sha256Sum,
		TargetPath: updateTargetPath,
	}

	if err := opts.CheckPermissions(); err != nil {
		return applyErr("server update failed with: %s", err)
	}

	bin, err := io.ReadAll(io.LimitReader(reader, int64(maxUpdateBinarySize)+1))
	if err != nil {
		return applyErr("server update failed with: reading the binary: %s", err)
	}
	if len(bin) > maxUpdateBinarySize {
		return applyErr("server update failed with: release binary is too large")
	}

	sig, err := fetchSignature(u, mode)
	if err != nil {
		return applyErr("signature loading failed for %v with %v", u, err)
	}
	if err = verifyUpdateSignature(bin, sig, tag); err != nil {
		return applyErr("server update failed with: %s", err)
	}

	// Checksum check and staging of the bytes that were just verified.
	if err = updatePrepareFn(bytes.NewReader(bin), opts); err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return AdminError{
				Code: AdminUpdateApplyFailure,
				Message: fmt.Sprintf("Unable to update the binary at %s: %v",
					filepath.Dir(pathErr.Path), pathErr.Err),
				StatusCode: http.StatusForbidden,
			}
		}
		return AdminError{
			Code:       AdminUpdateApplyFailure,
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		}
	}

	// The abort check and the publication share one lock.
	if err = publishStagedUpdate(&stagedUpdate{opID: opID, tag: tag, checksum: sha256Sum, at: updateNow()}); err != nil {
		return applyErr("server update failed with: %s", err)
	}
	return nil
}

// commitBinary moves the staged binary into place, but only the one that was
// verified for this tag and checksum. The staged record is consumed on every
// attempt, so one verification allows one commit attempt.
func commitBinary(opID, tag string, sha256Sum []byte) (err error) {
	if globalInplaceUpdateDisabled {
		return updateDisabledError()
	}

	// Verify and commit never interleave: updateInProgress guards the record.
	if !updateInProgress.CompareAndSwap(0, 1) {
		return errors.New("update already in progress")
	}
	defer updateInProgress.Store(0)

	refuse := func(format string, args ...any) error {
		return AdminError{
			Code:       AdminUpdateApplyFailure,
			Message:    fmt.Sprintf(format, args...) + ", do not restart the servers yet",
			StatusCode: http.StatusInternalServerError,
		}
	}

	s, err := takeStagedUpdate(opID)
	if err != nil {
		return refuse("%s", err)
	}
	if s.opID != opID || s.tag != tag || !bytes.Equal(s.checksum, sha256Sum) {
		return refuse("the staged update is not the one being committed")
	}
	got, err := stagedFileChecksum()
	if err != nil {
		return refuse("the staged binary cannot be read: %s", err)
	}
	if !bytes.Equal(got, s.checksum) {
		return refuse("the staged binary changed after verification")
	}

	opts := selfupdate.Options{TargetPath: updateTargetPath}

	if err = updateCommitFn(opts); err != nil {
		if rerr := selfupdate.RollbackError(err); rerr != nil {
			return AdminError{
				Code:       AdminUpdateApplyFailure,
				Message:    fmt.Sprintf("Failed to rollback from bad update: %v", rerr),
				StatusCode: http.StatusInternalServerError,
			}
		}
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return AdminError{
				Code: AdminUpdateApplyFailure,
				Message: fmt.Sprintf("Unable to update the binary at %s: %v",
					filepath.Dir(pathErr.Path), pathErr.Err),
				StatusCode: http.StatusForbidden,
			}
		}
		return AdminError{
			Code:       AdminUpdateApplyFailure,
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		}
	}

	return nil
}
