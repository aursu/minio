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
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/minio/cli"
	"github.com/minio/minio/internal/config"
	"github.com/minio/minio/internal/config/callhome"
	"github.com/minio/minio/internal/config/etcd"
	xldap "github.com/minio/minio/internal/config/identity/ldap"
	"github.com/minio/minio/internal/config/identity/openid"
	idplugin "github.com/minio/minio/internal/config/identity/plugin"
	"github.com/minio/minio/internal/config/lambda"
	"github.com/minio/minio/internal/config/notify"
	"github.com/minio/minio/internal/config/policy/opa"
	polplugin "github.com/minio/minio/internal/config/policy/plugin"
	"github.com/minio/minio/internal/config/storageclass"
	"github.com/minio/minio/internal/crypto"
	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/minio/internal/kms"
	"github.com/minio/minio/internal/logger"
	"github.com/minio/pkg/v3/certs"
	"github.com/minio/pkg/v3/env"
	xnet "github.com/minio/pkg/v3/net"
)

// minio server --check-config (fork note 131): runs the start-up steps that
// read the configuration, as a real start does, and stops before anything
// that opens drives, listens, resolves names or contacts peers and external
// services. The result is one JSON line on stdout, the last thing written:
// names only, never a value or an error text, because error texts quote
// values and the line ends up in a pod's status.

// Exit codes of minio server --check-config.
const (
	checkConfigExitValid   = 0
	checkConfigExitNotRun  = 1
	checkConfigExitInvalid = 2
)

// What a real start does with a finding.
const (
	// The server exits.
	checkConfigEffectFatal = "fatal"
	// The server logs the error and runs without the setting.
	checkConfigEffectIgnored = "ignored"
)

// checkConfigLineLimit keeps the line within a Kubernetes termination
// message (2048 bytes) with room to spare.
const checkConfigLineLimit = 1536

// checkConfigArgsKey names the drive arguments in a finding about the
// layout when no flag or variable of the layout is set.
const checkConfigArgsKey = "args"

// globalCheckConfig is true while minio server --check-config runs; the
// start-up code it calls then writes nothing, binds nothing and resolves
// no name.
var globalCheckConfig bool

// errCheckConfigNoNetwork is what every connection attempt of a check gets.
var errCheckConfigNoNetwork = errors.New("no network during --check-config")

type checkConfigFinding struct {
	Subsystem string   `json:"subsystem"`
	Keys      []string `json:"keys"`
	Effect    string   `json:"effect"`
}

type checkConfigResult struct {
	Check     string               `json:"check"`
	Result    string               `json:"result"`
	Findings  []checkConfigFinding `json:"findings,omitempty"`
	Truncated bool                 `json:"truncated,omitempty"`
}

// checkConfigFatal is the panic value logger.Fatal raises during a check.
type checkConfigFatal struct{}

type configChecker struct {
	ctx      *cli.Context
	findings []checkConfigFinding
	// The output of the start-up code, read only to name the key a fatal
	// message is about; never written anywhere.
	log bytes.Buffer
}

// serverCheckConfig runs the check and writes its line to out. It returns
// the exit code.
func serverCheckConfig(ctx *cli.Context, out io.Writer) (exitCode int) {
	globalCheckConfig = true
	c := &configChecker{ctx: ctx}

	savedOutput, savedExit := logger.Output, logger.ExitFunc
	logger.Output = &c.log
	logger.ExitFunc = func(int) { panic(checkConfigFatal{}) }
	defer func() {
		logger.Output, logger.ExitFunc = savedOutput, savedExit
		globalCheckConfig = false
		if r := recover(); r != nil {
			// Not a finding: the check itself failed. Nothing goes to
			// stdout; the panic value may hold a value, so it is not
			// printed either.
			fmt.Fprintln(os.Stderr, "minio: the configuration check did not run")
			exitCode = checkConfigExitNotRun
		}
	}()

	c.run()
	return c.write(out)
}

// run follows serverMain up to the configuration of the subsystems.
func (c *configChecker) run() {
	// Later steps read what these files set: stop if they cannot be read.
	if !c.step("", []string{
		config.EnvAccessKeyFile, config.EnvSecretKeyFile,
		config.EnvRootUserFile, config.EnvRootPasswordFile,
		config.EnvConfigEnvFile,
	}, loadEnvVarsFromFiles) {
		return
	}

	c.step("", []string{config.EnvBrowser}, serverHandleEarlyEnvVars)

	var setDriveCounts []int
	layoutOK := c.step("", []string{
		"--config", "MINIO_CONFIG", EnvErasureSetDriveCount,
		"--memlimit", "MINIO_MEMLIMIT", "--crossdomain-xml", "MINIO_CROSSDOMAIN_XML",
	}, func() {
		logger.FatalIf(buildServerCtxt(c.ctx, &globalServerCtxt), "Unable to prepare the list of endpoints")
		for _, pool := range globalServerCtxt.Layout.pools {
			setDriveCounts = append(setDriveCounts, len(pool.layout[0]))
		}
	})
	if !layoutOK {
		c.namedArgsIfNone()
	}

	// The addresses first, each a step of its own, so that a finding names
	// its flag: handleCommonArgs and serverHandleCmdArgs parse them too
	// (mustSplitHostPort, CheckLocalServerAddr). The host is not resolved:
	// the check runs in a pod of its own.
	addressOK := c.step("", []string{"--address", "MINIO_ADDRESS"}, func() {
		if _, err := xnet.ParseHost(globalServerCtxt.Addr); err != nil {
			logger.Fatal(config.ErrInvalidAddressFlag(err), "Unable to validate passed arguments")
		}
	})
	consoleOK := c.step("", []string{"--console-address", "MINIO_CONSOLE_ADDRESS"}, func() {
		if globalServerCtxt.ConsoleAddr == "" {
			return
		}
		if _, err := xnet.ParseHost(globalServerCtxt.ConsoleAddr); err != nil {
			logger.Fatal(config.ErrInvalidAddressFlag(err), "Unable to validate passed arguments")
		}
	})
	argsOK := addressOK && consoleOK && c.step("", []string{
		"--address", "MINIO_ADDRESS", "--console-address", "MINIO_CONSOLE_ADDRESS",
		"--config-dir", "--certs-dir",
	}, func() { handleCommonArgs(globalServerCtxt) })

	tlsOK := false
	if argsOK {
		tlsOK = c.step("", []string{"--certs-dir"}, func() {
			var err error
			globalPublicCerts, globalTLSCerts, globalIsTLS, err = getTLSConfig()
			logger.FatalIf(err, "Unable to load the TLS configuration")
			globalRootCAs, err = certs.GetRootCAs(globalCertsCADir.Get())
			logger.FatalIf(err, "Failed to read root CAs (%v)", err)
			for _, publicCrt := range globalPublicCerts {
				globalRootCAs.AddCert(publicCrt)
			}
		})
	}
	if distributed, https := distributedEndpoints(); layoutOK && tlsOK && distributed {
		// What serverHandleCmdArgs and serverMain refuse in a distributed
		// setup (note 146).
		c.step("", []string{"--address", "MINIO_ADDRESS"}, func() {
			if _, port, err := net.SplitHostPort(globalServerCtxt.Addr); err == nil && port == "0" {
				logger.FatalIf(errInvalidArgument, "Invalid --address=\"%s\", port '0' is not allowed in a distributed erasure coded setup", globalServerCtxt.Addr)
			}
		})
		if !c.step("", []string{"--certs-dir"}, func() {
			if https && !globalIsTLS {
				logger.Fatal(config.ErrNoCertsAndHTTPSEndpoints(nil), "Unable to start the server")
			}
			if !https && globalIsTLS {
				logger.Fatal(config.ErrCertsAndHTTPEndpoints(nil), "Unable to start the server")
			}
		}) {
			c.namedArgsIfNone()
		}
	}
	if tlsOK {
		// startFTPServer and startSFTPServer run once the server is up;
		// their arguments and files are read here (note 146).
		c.step("", []string{"--ftp", "--sftp"}, func() {
			if len(globalServerCtxt.FTP) > 0 {
				ftpServerOptions(globalServerCtxt.FTP)
			}
			if len(globalServerCtxt.SFTP) > 0 {
				sftpServerConfig(globalServerCtxt.SFTP)
			}
		})
	}

	c.step("", []string{
		config.EnvBrowserRedirectURL, config.EnvBrowserRedirect, config.EnvMinIOServerURL,
		config.EnvFSOSync, config.EnvRootDriveThresholdSize, config.EnvRootDiskThresholdSize,
		config.EnvDomain, config.EnvPublicIPs,
		config.EnvRootUser, config.EnvRootPassword, config.EnvAccessKey, config.EnvSecretKey,
	}, serverHandleEnvVars)

	c.step("", c.setWithPrefix("MINIO_KMS_", "MINIO_KES_"), checkKMSConfig)

	c.step("", []string{
		config.EnvRootUser, config.EnvRootPassword, config.EnvAccessKey, config.EnvSecretKey,
	}, func() { loadRootCredentials() })

	c.checkSubSystems(setDriveCounts, layoutOK)
}

// namedArgsIfNone names the drive arguments in the last finding when it
// names nothing else: the layout came from the command line.
func (c *configChecker) namedArgsIfNone() {
	if len(c.findings) > 0 && len(c.findings[len(c.findings)-1].Keys) == 0 {
		c.findings[len(c.findings)-1].Keys = []string{checkConfigArgsKey}
	}
}

// distributedEndpoints reports whether the layout is a distributed setup,
// and whether its first endpoint is HTTPS (EndpointServerPools.HTTPS). A
// real start knows the first after it resolves the hosts; the check, which
// resolves nothing, takes URL endpoints on more than one host:port as
// distributed, as every multi-server deployment is (note 146).
func distributedEndpoints() (distributed, https bool) {
	hosts := make(map[string]struct{})
	first := true
	for _, pool := range globalServerCtxt.Layout.pools {
		for _, set := range pool.layout {
			for _, endpoint := range set {
				u, err := url.Parse(endpoint)
				if err != nil || u.Host == "" {
					// Path endpoints: one server.
					return false, false
				}
				if first {
					https, first = u.Scheme == "https", false
				}
				hosts[u.Host] = struct{}{}
			}
		}
	}
	return len(hosts) > 1, https
}

// step runs fn; a logger.Fatal in it becomes a finding with the keys of
// candidates that are set, narrowed to those its message names.
func (c *configChecker) step(subSys string, candidates []string, fn func()) (ok bool) {
	c.log.Reset()
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if _, fatal := r.(checkConfigFatal); !fatal {
			panic(r)
		}
		c.add(subSys, c.namedKeys(candidates), checkConfigEffectFatal)
		ok = false
	}()
	fn()
	return true
}

// checkKMSConfig is handleKMSConfig without a connection. kms.Connect parses
// every value and loads every file of MinIO KMS, KES or a static key before
// the network is first used (GenerateKey, which the check does not call);
// with a context cancelled beforehand, the certificate watcher and the key
// cache refresher it starts for KES end at once (note 146).
func checkKMSConfig() {
	present, err := kms.IsPresent()
	if err != nil {
		logger.Fatal(err, "Invalid KMS configuration specified")
	}
	if present {
		ctx, cancel := context.WithCancel(GlobalContext)
		cancel()
		var caDir string
		if globalCertsCADir != nil {
			caDir = globalCertsCADir.Get()
		}
		if _, err = kms.Connect(ctx, &kms.ConnectionOptions{CADir: caDir}); err != nil {
			logger.Fatal(err, "Invalid KMS configuration specified")
		}
	}
	// lookupConfigs is fatal on this too.
	if crypto.LookupAutoEncryption() && !present {
		logger.Fatal(errors.New("no KMS configured"), "MINIO_KMS_AUTO_ENCRYPTION requires a valid KMS configuration")
	}
}

// checkSubSystems checks every configuration subsystem as the environment
// sets it over the defaults. A real start logs such an error and runs
// without the setting, except for the storage class (measured, note 131).
func (c *configChecker) checkSubSystems(setDriveCounts []int, layoutOK bool) {
	initHelp()
	s := newServerConfig()

	// The site's region goes into the OpenID and plugin checks.
	subSystems := config.SubSystems.ToSlice()
	slices.Sort(subSystems)
	subSystems = slices.DeleteFunc(subSystems, func(subSys string) bool { return subSys == config.SiteSubSys })
	subSystems = append([]string{config.SiteSubSys}, subSystems...)

	for _, subSys := range subSystems {
		if subSys == config.StorageClassSubSys && !layoutOK {
			// Without the layout there are no set drive counts.
			continue
		}
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, fatal := r.(checkConfigFatal); !fatal {
						panic(r)
					}
					err = errInvalidArgument
				}
			}()
			err = checkSubSysConfig(s, subSys, setDriveCounts)
		}()
		if err != nil {
			effect := checkConfigEffectIgnored
			if subSys == config.StorageClassSubSys {
				// newErasureServerPools reads it from the environment at
				// every start (ecDrivesNoConfig) and the start fails.
				effect = checkConfigEffectFatal
			}
			c.add(subSys, c.subSysKeys(subSys), effect)
			if subSys == config.StorageClassSubSys {
				// Pools of different set sizes fail with no variable set.
				c.namedArgsIfNone()
			}
		}
	}
}

// checkSubSysConfig is validateSubSysConfig without a connection: the
// subsystems it connects for are only parsed here.
func checkSubSysConfig(s config.Config, subSys string, setDriveCounts []int) error {
	switch subSys {
	case config.SiteSubSys:
		site, err := config.LookupSite(s[config.SiteSubSys][config.Default], s[config.RegionSubSys][config.Default])
		if err == nil {
			globalSite.Update(site)
		}
		return err
	case config.StorageClassSubSys:
		for _, setDriveCount := range setDriveCounts {
			if _, err := storageclass.LookupConfig(s[config.StorageClassSubSys][config.Default], setDriveCount); err != nil {
				return err
			}
		}
		// newErasureServerPools takes the parity once, from the first pool,
		// and validates it against every pool, sets of one or two drives
		// included (note 146).
		if len(setDriveCounts) > 0 {
			parity, err := ecDrivesNoConfig(setDriveCounts[0])
			if err != nil {
				return err
			}
			for _, setDriveCount := range setDriveCounts {
				if err = storageclass.ValidateParity(parity, setDriveCount); err != nil {
					return err
				}
			}
		}
		return nil
	case config.EtcdSubSys:
		_, err := etcd.LookupConfig(s[config.EtcdSubSys][config.Default], globalRootCAs)
		return err
	case config.IdentityOpenIDSubSys:
		// LookupConfig fetches each provider's discovery document;
		// LookupRoles applies its checks that need no provider (note 115).
		_, _, err := openid.LookupRoles(s, globalSite.Region())
		return err
	case config.IdentityLDAPSubSys:
		_, err := xldap.ParseConfig(s, globalRootCAs)
		return err
	case config.IdentityPluginSubSys:
		_, err := idplugin.LookupConfig(s[config.IdentityPluginSubSys][config.Default],
			checkConfigTransport(), xhttp.DrainBody, globalSite.Region())
		return withoutNetworkError(err)
	case config.PolicyOPASubSys, config.PolicyPluginSubSys:
		if subSys == config.PolicyOPASubSys {
			_, err := opa.LookupConfig(s[config.PolicyOPASubSys][config.Default], checkConfigTransport(), xhttp.DrainBody)
			return withoutNetworkError(err)
		}
		_, err := polplugin.LookupConfig(s, xhttp.ConnSettings{DialContext: checkConfigDial}, xhttp.DrainBody)
		return withoutNetworkError(err)
	case config.CallhomeSubSys:
		// Whether the deployment is registered is not configuration.
		_, err := callhome.LookupConfig(s[config.CallhomeSubSys][config.Default])
		return err
	}
	if config.NotifySubSystems.Contains(subSys) {
		return notify.ParseSubSysTargets(s, subSys, globalRootCAs)
	}
	if config.LambdaSubSystems.Contains(subSys) {
		return lambda.ParseSubSysTargets(s, subSys)
	}
	return validateSubSysConfig(GlobalContext, s, subSys, nil)
}

func checkConfigDial(context.Context, string, string) (net.Conn, error) {
	return nil, errCheckConfigNoNetwork
}

// checkConfigTransport refuses every connection, so that a lookup that
// would test its endpoint checks only the configuration.
func checkConfigTransport() *http.Transport {
	return &http.Transport{DialContext: checkConfigDial}
}

// withoutNetworkError drops the error a lookup got only because the check
// refused its connection.
func withoutNetworkError(err error) error {
	if errors.Is(err, errCheckConfigNoNetwork) {
		return nil
	}
	return err
}

func (c *configChecker) add(subSys string, keys []string, effect string) {
	if keys == nil {
		keys = []string{}
	}
	c.findings = append(c.findings, checkConfigFinding{Subsystem: subSys, Keys: keys, Effect: effect})
}

// namedKeys returns the candidates that are set, a flag by the command
// line or the environment, a variable by the environment; of those, only
// the ones the step's output names, if it names any. A flag listed right
// before its environment variable is left out when the variable is set:
// the cli package counts a flag set by its variable as set.
func (c *configChecker) namedKeys(candidates []string) []string {
	var set, named []string
	output := c.log.String()
	for i, key := range candidates {
		isSet := false
		if flag, isFlag := strings.CutPrefix(key, "--"); isFlag {
			isSet = c.ctx.IsSet(flag) || c.ctx.GlobalIsSet(flag)
			if i+1 < len(candidates) && !strings.HasPrefix(candidates[i+1], "--") && env.IsSet(candidates[i+1]) {
				isSet = false
			}
		} else {
			isSet = env.IsSet(key)
		}
		if !isSet || slices.Contains(set, key) {
			continue
		}
		set = append(set, key)
		if containsName(output, key) {
			named = append(named, key)
		}
	}
	if len(named) > 0 {
		return named
	}
	return set
}

// containsName reports whether text has name as a whole word.
func containsName(text, name string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], name)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(name)
		before := start == 0 || !isNameByte(text[start-1])
		after := end == len(text) || !isNameByte(text[end])
		if before && after {
			return true
		}
		i = start + 1
	}
}

func isNameByte(b byte) bool {
	return b == '_' || b == '-' || ('A' <= b && b <= 'Z') || ('a' <= b && b <= 'z') || ('0' <= b && b <= '9')
}

// subSysKeys returns the environment variables of a subsystem that are set.
func (c *configChecker) subSysKeys(subSys string) []string {
	if subSys == config.SiteSubSys {
		return c.setWithPrefix("MINIO_SITE_", "MINIO_REGION")
	}
	return c.setWithPrefix(config.EnvPrefix + strings.ToUpper(subSys) + config.Default)
}

// setWithPrefix returns the names of the set environment variables that
// start with one of the prefixes, sorted.
func (c *configChecker) setWithPrefix(prefixes ...string) []string {
	var keys []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		for _, prefix := range prefixes {
			if strings.HasPrefix(name, prefix) {
				keys = append(keys, name)
				break
			}
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// write prints the result line and returns the exit code. Findings that
// would make the line longer than checkConfigLineLimit are cut.
func (c *configChecker) write(out io.Writer) int {
	result := checkConfigResult{Check: "config", Result: "valid"}
	exitCode := checkConfigExitValid
	if len(c.findings) > 0 {
		result.Result, result.Findings = "invalid", c.findings
		exitCode = checkConfigExitInvalid
	}
	line, err := json.Marshal(result)
	for err == nil && len(line) > checkConfigLineLimit && len(result.Findings) > 1 {
		result.Findings, result.Truncated = result.Findings[:len(result.Findings)-1], true
		line, err = json.Marshal(result)
	}
	if err == nil && len(line) > checkConfigLineLimit {
		// One finding too long by itself: keep the verdict.
		result.Findings, result.Truncated = nil, true
		line, err = json.Marshal(result)
	}
	if err != nil {
		panic(err)
	}
	fmt.Fprintf(out, "%s\n", line)
	return exitCode
}
