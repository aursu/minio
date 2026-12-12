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
	"strings"
	"testing"
)

// TestServerPropertyEnvNamesOnly: ServerInfo and HealthInfo name the MINIO
// variables that are set and show none of their values (note 143). The
// secrets here are the kinds a diagnostics user read on aursu.14: webhook
// and NATS tokens and a Postgres DSN with a password.
func TestServerPropertyEnvNamesOnly(t *testing.T) {
	env := map[string]string{
		"MINIO_AUDIT_WEBHOOK_AUTH_TOKEN":              "audit-token-value",
		"MINIO_LOGGER_WEBHOOK_AUTH_TOKEN":             "logger-token-value",
		"MINIO_NOTIFY_NATS_TOKEN_N1":                  "nats-token-value",
		"MINIO_NOTIFY_POSTGRES_CONNECTION_STRING_PG1": "host=db user=minio password=pg-password-value dbname=events",
		"MINIO_ROOT_PASSWORD":                         "root-password-value",
		"MINIO_STORAGE_CLASS_STANDARD":                "EC:2",
		"_MINIO_SERVER_DEBUG":                         "on",
		"NOT_MINIO_SECRET":                            "other-value",
	}
	for k, v := range env {
		t.Setenv(k, v)
	}

	props := getLocalServerProperty(nil, nil, false)
	for k, v := range env {
		got, ok := props.MinioEnvVars[k]
		if strings.HasPrefix(k, "NOT_") {
			if ok {
				t.Errorf("%s is sent, want only MINIO variables", k)
			}
			continue
		}
		if !ok {
			t.Errorf("%s is not named", k)
			continue
		}
		if strings.Contains(got, v) || got != "*** EXISTS, REDACTED ***" {
			t.Errorf("%s = %q, want the value redacted", k, got)
		}
	}
}
