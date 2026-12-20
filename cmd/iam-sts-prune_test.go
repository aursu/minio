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

	"github.com/minio/minio-go/v7/pkg/set"
)

// The IAM refresh judges only the sessions cached before it listed the
// disk: a session created while the listing ran is not on it, and stays
// (fork note 197).
func TestPruneSTSAccounts(t *testing.T) {
	cached := func(keys ...string) *iamCache {
		c := newIamCache()
		for _, k := range keys {
			c.iamSTSAccountsMap[k] = UserIdentity{}
		}
		return c
	}
	listing := func(fromDisk bool, unreadable []string, keys ...string) *iamCache {
		c := cached(keys...)
		c.stsFromDisk = fromDisk
		c.stsUnreadable = set.CreateStringSet(unreadable...)
		return c
	}
	for _, tc := range []struct {
		name    string
		cache   *iamCache
		loaded  *iamCache
		before  []string
		wantSTS []string
	}{
		{
			name:  "created during the listing stays, removed on disk goes",
			cache: cached("kept", "revoked", "new"), loaded: listing(true, nil, "kept"),
			before: []string{"kept", "revoked"}, wantSTS: []string{"kept", "new"},
		},
		{
			name:  "unreadable on disk stays",
			cache: cached("unreadable"), loaded: listing(true, []string{"unreadable"}),
			before: []string{"unreadable"}, wantSTS: []string{"unreadable"},
		},
		{
			name:  "no disk listing (etcd), nothing goes",
			cache: cached("a", "b"), loaded: listing(false, nil),
			before: []string{"a", "b"}, wantSTS: []string{"a", "b"},
		},
	} {
		tc.cache.pruneSTSAccounts(tc.loaded, tc.before)
		var got []string
		for k := range tc.cache.iamSTSAccountsMap {
			got = append(got, k)
		}
		slices.Sort(got)
		if !slices.Equal(got, tc.wantSTS) {
			t.Errorf("%s: cached sessions %v, want %v", tc.name, got, tc.wantSTS)
		}
	}
}
