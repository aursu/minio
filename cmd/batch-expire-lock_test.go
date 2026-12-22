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
	"encoding/xml"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio/internal/amztime"
	objectlock "github.com/minio/minio/internal/bucket/object/lock"
	"github.com/minio/minio/internal/bucket/versioning"
	xhttp "github.com/minio/minio/internal/http"
)

// lockCase is one key with two versions (v1, then v2 or a delete marker
// as the latest) and a lock on one of them.
type lockCase struct {
	name   string
	lock   string // compliance, governance, hold, compliance-past, governance-past, hold-off, none
	onV2   bool   // the lock sits on v2, the latest
	dm     bool   // the latest is a delete marker over v1
	locked bool   // the lock holds: S3 DELETE of that version is refused
}

var batchExpireLockCases = []lockCase{
	{name: "comp-future", lock: "compliance", locked: true},
	{name: "gov-future", lock: "governance", locked: true},
	{name: "hold", lock: "hold", locked: true},
	{name: "comp-past", lock: "compliance-past"},
	{name: "gov-past", lock: "governance-past"},
	{name: "hold-off", lock: "hold-off"},
	{name: "free", lock: "none"},
	{name: "latest-hold", lock: "hold", onV2: true, locked: true},
	{name: "dm", lock: "compliance", dm: true, locked: true},
}

// lockMeta is the metadata a version carries for a lock.
func lockMeta(lock string, now time.Time) map[string]string {
	m := map[string]string{}
	mode := strings.ToLower(xhttp.AmzObjectLockMode)
	until := strings.ToLower(xhttp.AmzObjectLockRetainUntilDate)
	hold := strings.ToLower(xhttp.AmzObjectLockLegalHold)
	switch lock {
	case "compliance", "governance":
		m[mode] = strings.ToUpper(lock)
		m[until] = amztime.ISO8601Format(now.Add(30 * 24 * time.Hour))
	case "compliance-past", "governance-past":
		m[mode] = strings.ToUpper(strings.TrimSuffix(lock, "-past"))
		m[until] = amztime.ISO8601Format(now.Add(-time.Hour))
	case "hold":
		m[hold] = string(objectlock.LegalHoldOn)
	case "hold-off":
		m[hold] = string(objectlock.LegalHoldOff)
	}
	return m
}

// setBatchExpireBuckets installs versioning on every bucket, and Object
// Lock on lockBucket, in a fresh bucket metadata system.
func setBatchExpireBuckets(t *testing.T, lockBucket string, buckets ...string) {
	t.Helper()
	vcfg := versioning.Versioning{Status: "Enabled"}
	vcfgXML, err := xml.Marshal(vcfg)
	if err != nil {
		t.Fatal(err)
	}
	lcfg := objectlock.Config{ObjectLockEnabled: "Enabled"}
	lcfgXML, err := xml.Marshal(lcfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	globalBucketMetadataSys = NewBucketMetadataSys()
	globalBucketObjectLockSys = &BucketObjectLockSys{}
	globalBucketVersioningSys = &BucketVersioningSys{}
	for _, b := range buckets {
		meta := BucketMetadata{
			Name:                      b,
			Created:                   now,
			VersioningConfigXML:       vcfgXML,
			VersioningConfigUpdatedAt: now,
			versioningConfig:          &vcfg,
		}
		if b == lockBucket {
			meta.LockEnabled = true
			meta.ObjectLockConfigXML = lcfgXML
			meta.ObjectLockConfigUpdatedAt = now
			meta.objectLockConfig = &lcfg
		}
		globalBucketMetadataSys.Set(b, meta)
	}
	globalBatchJobsMetrics.Lock()
	globalBatchJobsMetrics.metrics = make(map[string]*batchJobInfo)
	globalBatchJobsMetrics.Unlock()
}

// putLockCase writes the versions of one case under prefix and returns
// their version ids, oldest first.
func putLockCase(t *testing.T, obj ObjectLayer, bucket, prefix string, c lockCase, now time.Time) []string {
	t.Helper()
	key := prefix + c.name
	put := func(body string, meta map[string]string) string {
		data := []byte(body)
		oi, err := obj.PutObject(t.Context(), bucket, key,
			mustGetPutObjReader(t, bytes.NewReader(data), int64(len(data)), "", ""),
			ObjectOptions{Versioned: true, UserDefined: meta})
		if err != nil {
			t.Fatal(err)
		}
		return oi.VersionID
	}
	meta := lockMeta(c.lock, now)
	var v1Meta, v2Meta map[string]string
	if c.onV2 {
		v1Meta, v2Meta = map[string]string{}, meta
	} else {
		v1Meta, v2Meta = meta, map[string]string{}
	}
	vids := []string{put("v1", v1Meta)}
	if c.dm {
		oi, err := obj.DeleteObject(t.Context(), bucket, key, ObjectOptions{Versioned: true})
		if err != nil {
			t.Fatal(err)
		}
		return append(vids, oi.VersionID)
	}
	return append(vids, put("v2", v2Meta))
}

// versionsLeft counts which of vids still exist (a delete marker counts).
func versionsLeft(t *testing.T, obj ObjectLayer, bucket, key string, vids []string) int {
	t.Helper()
	n := 0
	for _, vid := range vids {
		_, err := obj.GetObjectInfo(t.Context(), bucket, key, ObjectOptions{VersionID: vid})
		if err == nil || errors.As(err, &MethodNotAllowed{}) {
			n++
		}
	}
	return n
}

// runBatchExpire runs an expire job over prefix of bucket with
// retainVersions for objects and delete markers, and returns its record.
func runBatchExpire(t *testing.T, obj ObjectLayer, bucket, prefix string, retain int) *batchJobInfo {
	t.Helper()
	r := &BatchJobExpire{
		APIVersion: batchExpireAPIVersion,
		Bucket:     bucket,
		Prefix:     BatchJobPrefix{prefix},
		Rules: []BatchJobExpireFilter{
			{Type: BatchJobExpireObject, Purge: BatchJobExpirePurge{RetainVersions: retain}},
			{Type: BatchJobExpireDeleted, Purge: BatchJobExpirePurge{RetainVersions: retain}},
		},
	}
	job := BatchJobRequest{
		ID:      "expire-s30-" + bucket + "-" + strings.TrimSuffix(prefix, "/"),
		User:    "test",
		Started: time.Now().UTC(),
		Expire:  r,
	}
	if err := r.Start(t.Context(), obj, job); err != nil {
		t.Fatalf("job %s: %v", job.ID, err)
	}
	globalBatchJobsMetrics.RLock()
	defer globalBatchJobsMetrics.RUnlock()
	ri, ok := globalBatchJobsMetrics.metrics[job.ID]
	if !ok {
		t.Fatalf("job %s: no record", job.ID)
	}
	return ri
}

// TestBatchExpireObjectLock: a batch expire job on a bucket with Object
// Lock leaves every version S3 DELETE would refuse (COMPLIANCE or
// GOVERNANCE until a future date, legal hold on), and with
// retainVersions 0 leaves a key with such a version whole; a skip is
// not a failure. See fork/notes/206-batch-expire-object-lock.md.
func TestBatchExpireObjectLock(t *testing.T) {
	const lockBucket, plainBucket = "lockb", "plainb"
	t.Setenv("_MINIO_BATCH_EXPIRATION_WORKERS", "2")

	obj, dirs, err := prepareErasure16(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Shutdown(t.Context())
	defer removeRoots(dirs)
	setObjectLayer(obj)
	if err = obj.MakeBucket(t.Context(), lockBucket, MakeBucketOptions{LockEnabled: true, VersioningEnabled: true}); err != nil {
		t.Fatal(err)
	}
	if err = obj.MakeBucket(t.Context(), plainBucket, MakeBucketOptions{VersioningEnabled: true}); err != nil {
		t.Fatal(err)
	}
	setBatchExpireBuckets(t, lockBucket, lockBucket, plainBucket)

	now := time.Now()
	for _, retain := range []int{1, 0} {
		prefix := map[int]string{1: "r1/", 0: "r0/"}[retain]
		vids := map[string][]string{}
		for _, c := range batchExpireLockCases {
			vids[c.name] = putLockCase(t, obj, lockBucket, prefix, c, now)
		}
		ri := runBatchExpire(t, obj, lockBucket, prefix, retain)
		for _, c := range batchExpireLockCases {
			// retainVersions 1 keeps the latest, and v1 if it is locked;
			// retainVersions 0 keeps the whole key if one version is locked.
			want := 1
			switch {
			case retain == 1 && c.locked && !c.onV2:
				want = 2
			case retain == 0 && c.locked:
				want = 2
			case retain == 0:
				want = 0
			}
			if got := versionsLeft(t, obj, lockBucket, prefix+c.name, vids[c.name]); got != want {
				t.Errorf("retainVersions %d, %s (%s): %d of 2 versions left, want %d", retain, c.name, c.lock, got, want)
			}
		}
		if !ri.Complete || ri.Failed || ri.ObjectsFailed != 0 || ri.DeleteMarkersFailed != 0 {
			t.Errorf("retainVersions %d: job complete=%v failed=%v objectsFailed=%d deleteMarkersFailed=%d, want a successful job",
				retain, ri.Complete, ri.Failed, ri.ObjectsFailed, ri.DeleteMarkersFailed)
		}
	}

	// Control: without Object Lock every version goes.
	var plain [][]string
	for _, name := range []string{"a", "b"} {
		plain = append(plain, putLockCase(t, obj, plainBucket, "p0/", lockCase{name: name, lock: "none"}, now))
	}
	runBatchExpire(t, obj, plainBucket, "p0/", 0)
	for i, name := range []string{"a", "b"} {
		if got := versionsLeft(t, obj, plainBucket, "p0/"+name, plain[i]); got != 0 {
			t.Errorf("bucket without lock, %s: %d versions left, want 0", name, got)
		}
	}
}
