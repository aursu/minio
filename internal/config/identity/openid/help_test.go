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

package openid

import (
	"testing"

	"github.com/minio/minio/internal/config"
)

// Every key an OpenID configuration takes has help, so that
// `mc admin config set <alias> identity_openid` and `--env` list it
// (fork note 193).
func TestHelpListsEveryKey(t *testing.T) {
	for _, kv := range DefaultKVS {
		if kv.Key == config.Enable {
			continue
		}
		if _, ok := Help.Lookup(kv.Key); !ok {
			t.Errorf("key %s has no help", kv.Key)
		}
	}
}
