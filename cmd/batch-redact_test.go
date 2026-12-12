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

	"gopkg.in/yaml.v3"
)

// TestBatchJobRedactSensitive: what DescribeBatchJob returns carries no
// secret of any job type, and keeps the access keys and endpoints
// (note 144).
func TestBatchJobRedactSensitive(t *testing.T) {
	notify := func(token string) BatchJobNotification {
		return BatchJobNotification{Endpoint: "https://hooks.example/batch", Token: token}
	}
	jobs := map[string]*BatchJobRequest{
		"replicate": {Replicate: &BatchJobReplicateV1{
			Source: BatchJobReplicateSource{Endpoint: "https://remote.example", Creds: BatchJobReplicateCredentials{
				AccessKey: "source-access", SecretKey: "source-secret-value", SessionToken: "source-token-value",
			}},
			Target: BatchJobReplicateTarget{Endpoint: "https://target.example", Creds: BatchJobReplicateCredentials{
				AccessKey: "target-access", SecretKey: "target-secret-value", SessionToken: "target-token-value",
			}},
			Flags: BatchJobReplicateFlags{Notify: notify("replicate-notify-token")},
		}},
		"keyrotate": {KeyRotate: &BatchJobKeyRotateV1{
			Flags: BatchJobKeyRotateFlags{Notify: notify("keyrotate-notify-token")},
		}},
		"expire": {Expire: &BatchJobExpire{NotificationCfg: notify("expire-notify-token")}},
	}
	secrets := []string{
		"source-secret-value", "source-token-value", "target-secret-value", "target-token-value",
		"replicate-notify-token", "keyrotate-notify-token", "expire-notify-token",
	}
	for name, job := range jobs {
		job.RedactSensitive()
		buf, err := yaml.Marshal(job)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out := string(buf)
		for _, secret := range secrets {
			if strings.Contains(out, secret) {
				t.Errorf("%s job description carries %q:\n%s", name, secret, out)
			}
		}
		if !strings.Contains(out, "https://hooks.example/batch") {
			t.Errorf("%s job description lost the notification endpoint:\n%s", name, out)
		}
		if name == "replicate" && (!strings.Contains(out, "source-access") || !strings.Contains(out, "target-access")) {
			t.Errorf("replicate job description lost an access key:\n%s", out)
		}
	}
}
