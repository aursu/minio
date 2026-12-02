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

// Package builtin is the identity_builtin configuration: the login limits
// for the accounts MinIO keeps itself (IAM users, service accounts and the
// root user). Its keys, defaults and meaning are identity_ldap's login
// limits, from the loginlimit package.
package builtin

import (
	"slices"

	"github.com/minio/minio/internal/config"
	"github.com/minio/minio/internal/loginlimit"
)

// DefaultKVS are the defaults of identity_builtin: a copy of the login
// limits' defaults, so that no other subsystem shares its backing array.
var DefaultKVS = slices.Clone(loginlimit.DefaultKVS)

// Help describes identity_builtin.
var Help = slices.Concat(loginlimit.Help, config.HelpKVS{
	config.HelpKV{
		Key:         config.Comment,
		Description: config.DefaultComment,
		Optional:    true,
		Type:        "sentence",
	},
})

// Lookup reads the login limits of identity_builtin from s. A value comes
// from the environment (MINIO_IDENTITY_BUILTIN_<KEY>), then the config
// store, then the default; an empty value has the default.
func Lookup(s config.Config) (loginlimit.Limits, error) {
	if err := s.CheckValidKeys(config.IdentityBuiltinSubSys, nil); err != nil {
		return loginlimit.Limits{}, err
	}
	value := func(key string) string {
		v, _, _ := s.ResolveConfigParam(config.IdentityBuiltinSubSys, config.Default, key, false)
		if v == "" {
			return DefaultKVS.Get(key)
		}
		return v
	}
	return loginlimit.Parse(value)
}

// CheckStored checks the values stored in kvs, the subsystem's
// configuration, without the environment. Lookup lets a
// MINIO_IDENTITY_BUILTIN_<KEY> variable win, so an unparsable value of that
// key would pass it, be saved, and fail only once the variable is gone.
func CheckStored(kvs config.KVS) error {
	_, err := loginlimit.Parse(func(key string) string {
		if v := kvs.Get(key); v != "" {
			return v
		}
		return DefaultKVS.Get(key)
	})
	return err
}
