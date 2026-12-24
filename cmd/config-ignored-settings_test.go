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
	"slices"
	"testing"

	"github.com/minio/minio/internal/config"
	"github.com/minio/minio/internal/config/compress"
	"github.com/minio/minio/internal/config/scanner"
)

// TestIgnoredSettingsWarnings: a warning for each ignored setting that is
// set, naming the one to use instead (note 257).
func TestIgnoredSettingsWarnings(t *testing.T) {
	for _, setting := range ignoredEnvSettings {
		t.Setenv(setting.name, "")
	}
	s := config.Config{config.ScannerSubSys: {config.Default: slices.Clone(scanner.DefaultKVS)}}
	if got := ignoredSettingsWarnings(s); len(got) != 0 {
		t.Fatalf("warnings with nothing set: %q", got)
	}

	t.Setenv(config.EnvRegionName, "eu-west-1")
	t.Setenv(compress.EnvCompressExtensionsLegacy, ".foo")
	t.Setenv(scanner.EnvMaxWaitLegacy, "5s")
	kvs := s[config.ScannerSubSys][config.Default]
	kvs.Set(scanner.Delay, "5")
	s[config.ScannerSubSys][config.Default] = kvs
	want := []string{
		"MINIO_REGION_NAME no longer has any effect, use MINIO_SITE_REGION",
		"MINIO_COMPRESS_EXTENSIONS no longer has any effect, use MINIO_COMPRESSION_EXTENSIONS",
		"MINIO_CRAWLER_MAX_WAIT no longer has any effect, use MINIO_SCANNER_SPEED",
		"scanner delay no longer has any effect, use scanner speed",
	}
	if got := ignoredSettingsWarnings(s); !slices.Equal(got, want) {
		t.Errorf("warnings\n got %q\nwant %q", got, want)
	}
}
