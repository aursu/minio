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

package notify

import (
	"regexp"
	"testing"

	"github.com/minio/minio/internal/config"
)

// A default a help text names in single quotes is the target's default
// (fork note 193). A queue_limit of 0 stands for the store's 100000.
func TestHelpNamesTheDefault(t *testing.T) {
	named := regexp.MustCompile(`default(?:s to| is)? '([^']*)'`)
	targets := map[string]struct {
		help     config.HelpKVS
		defaults config.KVS
	}{
		"amqp": {HelpAMQP, DefaultAMQPKVS}, "kafka": {HelpKafka, DefaultKafkaKVS},
		"mqtt": {HelpMQTT, DefaultMQTTKVS}, "postgres": {HelpPostgres, DefaultPostgresKVS},
		"mysql": {HelpMySQL, DefaultMySQLKVS}, "nats": {HelpNATS, DefaultNATSKVS},
		"nsq": {HelpNSQ, DefaultNSQKVS}, "elasticsearch": {HelpES, DefaultESKVS},
		"redis": {HelpRedis, DefaultRedisKVS}, "webhook": {HelpWebhook, DefaultWebhookKVS},
	}
	for name, tg := range targets {
		for _, h := range tg.help {
			m := named.FindStringSubmatch(h.Description)
			if m == nil {
				continue
			}
			v, ok := tg.defaults.Lookup(h.Key)
			if ok && h.Key == "queue_limit" && v == "0" {
				v = "100000"
			}
			if !ok || v != m[1] {
				t.Errorf("%s %s: help names default %q, the default is %q", name, h.Key, m[1], v)
			}
		}
	}
}
