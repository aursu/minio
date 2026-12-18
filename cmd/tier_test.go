// Copyright (c) 2015-2023 MinIO, Inc.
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
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
)

func TestTierMetrics(t *testing.T) {
	tier := "WARM-1"
	globalTierMetrics.Observe(tier, 200*time.Millisecond)
	expSuccess := 10
	expFailure := 5
	for range expSuccess {
		globalTierMetrics.logSuccess(tier)
	}
	for range expFailure {
		globalTierMetrics.logFailure(tier)
	}
	metrics := globalTierMetrics.Report()
	var succ, fail float64
	for _, metric := range metrics {
		switch metric.Description.Name {
		case tierRequestsSuccess:
			succ += metric.Value
		case tierRequestsFailure:
			fail += metric.Value
		}
	}
	if int(succ) != expSuccess {
		t.Fatalf("Expected %d successes but got %f", expSuccess, succ)
	}
	if int(fail) != expFailure {
		t.Fatalf("Expected %d failures but got %f", expFailure, fail)
	}
}

// What ListTiers returns goes to mc admin tier ls: no credential may be in
// it, the Azure service principal's secret included (fork note 189).
func TestListTiersRedactsCredentials(t *testing.T) {
	const secret = "credential-must-not-leak"
	mgr := &TierConfigMgr{Tiers: map[string]madmin.TierConfig{
		"S3":    {Version: madmin.TierConfigVer, Type: madmin.S3, Name: "S3", S3: &madmin.TierS3{AccessKey: "ak", SecretKey: secret}},
		"MINIO": {Version: madmin.TierConfigVer, Type: madmin.MinIO, Name: "MINIO", MinIO: &madmin.TierMinIO{AccessKey: "ak", SecretKey: secret}},
		"GCS":   {Version: madmin.TierConfigVer, Type: madmin.GCS, Name: "GCS", GCS: &madmin.TierGCS{Creds: secret}},
		"AZKEY": {Version: madmin.TierConfigVer, Type: madmin.Azure, Name: "AZKEY", Azure: &madmin.TierAzure{AccountName: "acct", AccountKey: secret}},
		"AZSP": {Version: madmin.TierConfigVer, Type: madmin.Azure, Name: "AZSP", Azure: &madmin.TierAzure{
			AccountName: "acct",
			SPAuth:      madmin.ServicePrincipalAuth{TenantID: "tenant", ClientID: "client", ClientSecret: secret},
		}},
	}}
	tiers := mgr.ListTiers()
	if len(tiers) != 5 {
		t.Fatalf("ListTiers returned %d tiers, want 5", len(tiers))
	}
	for _, tier := range tiers {
		b, err := json.Marshal(tier)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), secret) {
			t.Errorf("%s: the listing carries a credential: %s", tier.Name, b)
		}
	}
	if mgr.Tiers["AZSP"].Azure.SPAuth.ClientSecret != secret {
		t.Error("ListTiers changed the stored service principal secret")
	}
}
