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
	"fmt"

	"github.com/minio/minio/internal/config"
	"github.com/minio/minio/internal/config/compress"
	"github.com/minio/minio/internal/config/scanner"
	"github.com/minio/pkg/v3/env"
)

// ignoredSetting is a setting the server accepts but no longer reads, and
// the one to use instead (note 257).
type ignoredSetting struct {
	name string
	use  string
}

// ignoredEnvSettings are environment variables the server no longer reads.
var ignoredEnvSettings = []ignoredSetting{
	{config.EnvRegionName, config.EnvSiteRegion},
	{compress.EnvCompressExtensionsLegacy, compress.EnvCompressExtensions},
	{scanner.EnvDelay, scanner.EnvSpeed},
	{scanner.EnvDelayLegacy, scanner.EnvSpeed},
	{scanner.EnvMaxWait, scanner.EnvSpeed},
	{scanner.EnvMaxWaitLegacy, scanner.EnvSpeed},
	{scanner.EnvCycle, scanner.EnvSpeed},
}

// ignoredScannerKeys are scanner keys the server no longer reads: speed sets
// all three.
var ignoredScannerKeys = []string{scanner.Delay, scanner.MaxWait, scanner.Cycle}

// ignoredSettingsWarnings returns a warning for each ignored setting that is
// set, in the environment or in the stored configuration s (note 257).
func ignoredSettingsWarnings(s config.Config) []string {
	var warnings []string
	for _, setting := range ignoredEnvSettings {
		if env.Get(setting.name, "") != "" {
			warnings = append(warnings, fmt.Sprintf("%s no longer has any effect, use %s", setting.name, setting.use))
		}
	}
	scannerKVS := s[config.ScannerSubSys][config.Default]
	for _, key := range ignoredScannerKeys {
		if scannerKVS.Get(key) != "" {
			warnings = append(warnings, fmt.Sprintf("scanner %s no longer has any effect, use scanner %s", key, scanner.Speed))
		}
	}
	return warnings
}
