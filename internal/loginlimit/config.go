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

package loginlimit

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/minio/minio/internal/config"
)

// The configuration keys of the limits. Every subsystem that limits logins
// (identity_ldap, identity_builtin) uses these names and defaults, so that
// an administrator learns one set.
const (
	KeyBackoff               = "login_backoff"
	KeyBackoffFactor         = "login_backoff_factor"
	KeyMaxFailures           = "login_max_failures"
	KeyLockout               = "login_lockout"
	KeyMaxAccountsPerAddress = "login_max_accounts_per_address"
	KeyAddressLockout        = "login_address_lockout"
	KeyMaxFailuresPerAccount = "login_max_failures_per_account"
	KeyAccountWindow         = "login_account_window"
)

// DefaultKVS are the defaults of the limits, in the order a subsystem lists
// them.
var DefaultKVS = config.KVS{
	config.KV{Key: KeyBackoff, Value: "1s"},
	config.KV{Key: KeyBackoffFactor, Value: "2"},
	config.KV{Key: KeyMaxFailures, Value: "10"},
	config.KV{Key: KeyLockout, Value: "15m"},
	config.KV{Key: KeyMaxAccountsPerAddress, Value: "10"},
	config.KV{Key: KeyAddressLockout, Value: "15m"},
	config.KV{Key: KeyMaxFailuresPerAccount, Value: "100"},
	config.KV{Key: KeyAccountWindow, Value: "15m"},
}

func defaultHelpPostfix(key string) string {
	return config.DefaultHelpPostfix(DefaultKVS, key)
}

// Help describes the limits, in the order of DefaultKVS.
var Help = config.HelpKVS{
	config.HelpKV{
		Key:         KeyBackoff,
		Description: `wait after a failed login before the same account may try again from the same client address` + defaultHelpPostfix(KeyBackoff),
		Optional:    true,
		Type:        "duration",
	},
	config.HelpKV{
		Key:         KeyBackoffFactor,
		Description: `factor the wait grows by after every further failure in a row; 1 keeps it at login_backoff` + defaultHelpPostfix(KeyBackoffFactor),
		Optional:    true,
		Type:        "number",
	},
	config.HelpKV{
		Key:         KeyMaxFailures,
		Description: `failed logins in a row that lock the account out for that client address; 0 turns this limit off` + defaultHelpPostfix(KeyMaxFailures),
		Optional:    true,
		Type:        "number",
	},
	config.HelpKV{
		Key:         KeyLockout,
		Description: `how long a lockout lasts; failures are also forgotten this long after the last wait ended; 0s forgets the failures at once, which turns this limit off in effect` + defaultHelpPostfix(KeyLockout),
		Optional:    true,
		Type:        "duration",
	},
	config.HelpKV{
		Key:         KeyMaxAccountsPerAddress,
		Description: `different accounts that may fail from one client address within login_address_lockout before the address is locked out for every account; 0 turns this limit off` + defaultHelpPostfix(KeyMaxAccountsPerAddress),
		Optional:    true,
		Type:        "number",
	},
	config.HelpKV{
		Key:         KeyAddressLockout,
		Description: `how long an address lockout lasts, and how long a failed account counts against its address; 0s forgets the failures at once, which turns this limit off in effect` + defaultHelpPostfix(KeyAddressLockout),
		Optional:    true,
		Type:        "duration",
	},
	config.HelpKV{
		Key:         KeyMaxFailuresPerAccount,
		Description: `failed logins of one account, from any client addresses, within login_account_window that lock the account out for every address for login_account_window; 0 turns this limit off` + defaultHelpPostfix(KeyMaxFailuresPerAccount),
		Optional:    true,
		Type:        "number",
	},
	config.HelpKV{
		Key:         KeyAccountWindow,
		Description: `the window login_max_failures_per_account counts in, and how long the account lockout lasts; 0s forgets the failures at once, which turns this limit off in effect` + defaultHelpPostfix(KeyAccountWindow),
		Optional:    true,
		Type:        "duration",
	},
}

// ParseDuration parses the value of a duration key: zero or more.
func ParseDuration(key, value string) (time.Duration, error) {
	d, err := time.ParseDuration(value)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("invalid %s %q: expecting a duration of zero or more, e.g. \"1s\"", key, value)
	}
	return d, nil
}

// Parse reads the limits. value returns the value of a key: the configured
// one, or the default when nothing is configured.
func Parse(value func(key string) string) (limits Limits, err error) {
	duration := func(key string) (time.Duration, error) { return ParseDuration(key, value(key)) }
	count := func(key string) (int, error) {
		n, err := strconv.Atoi(value(key))
		if err != nil || n < 0 {
			return 0, fmt.Errorf("invalid %s %q: expecting a whole number of 0 (no limit) or more", key, value(key))
		}
		return n, nil
	}

	if limits.Backoff, err = duration(KeyBackoff); err != nil {
		return Limits{}, err
	}
	if limits.Lockout, err = duration(KeyLockout); err != nil {
		return Limits{}, err
	}
	if limits.BackoffFactor, err = strconv.ParseFloat(value(KeyBackoffFactor), 64); err != nil ||
		limits.BackoffFactor < 1 || math.IsInf(limits.BackoffFactor, 0) || math.IsNaN(limits.BackoffFactor) {
		return Limits{}, fmt.Errorf("invalid %s %q: expecting a number of 1 or more", KeyBackoffFactor, value(KeyBackoffFactor))
	}
	if limits.MaxFailures, err = count(KeyMaxFailures); err != nil {
		return Limits{}, err
	}
	if limits.MaxAccountsPerAddress, err = count(KeyMaxAccountsPerAddress); err != nil {
		return Limits{}, err
	}
	if limits.AddressLockout, err = duration(KeyAddressLockout); err != nil {
		return Limits{}, err
	}
	if limits.MaxFailuresPerAccount, err = count(KeyMaxFailuresPerAccount); err != nil {
		return Limits{}, err
	}
	if limits.AccountWindow, err = duration(KeyAccountWindow); err != nil {
		return Limits{}, err
	}
	return limits, nil
}
