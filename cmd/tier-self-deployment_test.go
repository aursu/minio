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
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio-go/v7"
)

// TestTierOnItsOwnDeployment adds a MinIO tier whose endpoint is the
// server itself. The add answers at once that the tier is this deployment
// (fork note 252), instead of waiting for ever: its probe is a PUT here,
// and the add no longer holds the tier lock that every PUT reads (fork
// note 251). No tier is added, and PUTs go on.
func TestTierOnItsOwnDeployment(t *testing.T) {
	suite := newTestSuiteIAM(TestSuiteCommon{serverType: "ErasureSD", signer: signerV4}, false)
	c := &check{t, "ErasureSD"}
	suite.SetUpSuite(c)
	defer suite.TearDownSuite(c)

	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	for _, b := range []string{"tier-self", "hot"} {
		if err := suite.client.MakeBucket(ctx, b, minio.MakeBucketOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ name, prefix string }{{"SELF", ""}, {"SELFPREFIX", "p2/"}} {
		cfg, err := madmin.NewTierMinIO(c.name, suite.endPoint, suite.accessKey, suite.secretKey, "tier-self", madmin.MinIOPrefix(c.prefix))
		if err != nil {
			t.Fatal(err)
		}
		added := make(chan error, 1)
		go func() { added <- suite.adm.AddTier(ctx, cfg) }()
		select {
		case err = <-added:
		case <-time.After(20 * time.Second):
			t.Fatalf("tier add %s with this deployment's endpoint did not return in 20 s", c.name)
		}
		if err == nil || !strings.Contains(err.Error(), "this deployment") {
			t.Fatalf("tier add %s with this deployment's endpoint: %v, want refused as this deployment", c.name, err)
		}
	}

	tiers, err := suite.adm.ListTiers(ctx)
	if err != nil || len(tiers) != 0 {
		t.Fatalf("tiers after the refused add: %d (%v), want none", len(tiers), err)
	}
	if _, err = suite.client.PutObject(ctx, "hot", "after", bytes.NewReader([]byte("data")), 4, minio.PutObjectOptions{}); err != nil {
		t.Fatalf("PUT after the refused add: %v", err)
	}
	// The probes left nothing in the tier bucket.
	for obj := range suite.client.ListObjects(ctx, "tier-self", minio.ListObjectsOptions{Recursive: true}) {
		t.Errorf("left in the tier bucket: %q (%v)", obj.Key, obj.Err)
	}
}
