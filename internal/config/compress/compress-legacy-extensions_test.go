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

package compress

import (
	"slices"
	"testing"

	"github.com/minio/minio/internal/config"
)

// TestLookupConfigIgnoresLegacyExtensions: MINIO_COMPRESS_EXTENSIONS neither
// sets the extensions nor fails the configuration (note 257).
func TestLookupConfigIgnoresLegacyExtensions(t *testing.T) {
	for _, name := range []string{
		EnvCompressState, EnvCompressEnableLegacy, EnvCompress, EnvCompressAllowEncryption,
		EnvCompressAllowEncryptionLegacy, EnvCompressExtensions, EnvCompressMimeTypes,
		EnvCompressMimeTypesLegacy1, EnvCompressMimeTypesLegacy2,
	} {
		t.Setenv(name, "")
	}
	t.Setenv(EnvCompressExtensionsLegacy, ".foo")
	for _, c := range []struct {
		name, extensions string
		want             []string
	}{
		{name: "stored extensions", extensions: ".txt", want: []string{".txt"}},
		{name: "no stored extensions", extensions: ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			kvs := slices.Clone(DefaultKVS)
			kvs.Set(config.Enable, config.EnableOn)
			kvs.Set(Extensions, c.extensions)
			cfg, err := LookupConfig(kvs)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cfg.Extensions, c.want) {
				t.Errorf("extensions %q, want %q", cfg.Extensions, c.want)
			}
		})
	}
}
