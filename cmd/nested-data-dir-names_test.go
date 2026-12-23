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
	"testing"
)

// Keys nested under an object's name that uuid.Parse takes but the server
// never writes as a data directory (fork note 231).
var uuidLikeNestedNames = []string{
	"0123456789abcdef0123456789abcdef",              // 32 hex digits, an MD5 for example
	"urn:uuid:550e8400-e29b-41d4-a716-446655440000", // URN form
	"{550e8400-e29b-41d4-a716-446655440000}",        // braces
	"550E8400-E29B-41D4-A716-446655440000",          // upper case
}

func TestIsDataDirName(t *testing.T) {
	if name := mustGetUUID(); !isDataDirName(name+"/") || !isDataDirName(name) {
		t.Errorf("a data directory the server writes (%s) is not taken for one", name)
	}
	for _, name := range append([]string{"plain-child"}, uuidLikeNestedNames...) {
		if isDataDirName(name + "/") {
			t.Errorf("%q is taken for a data directory", name)
		}
	}
}

// An exact delete of an object, and the clean-up of its abandoned data
// directories, keep the keys nested under its name, whatever form of UUID
// they are named in (fork note 231).
func TestNestedUUIDLikeKeysSurvive(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	obj, dirs, err := prepareErasure16(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Shutdown(context.Background())
	defer removeRoots(dirs)

	const bucket = "nested"
	if err = obj.MakeBucket(ctx, bucket, MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	children := []string{"plain-child", uuidLikeNestedNames[0] + "/leaf"}
	children = append(children, uuidLikeNestedNames...)
	put := func(name string) {
		t.Helper()
		data := []byte("data of " + name)
		if _, err := obj.PutObject(ctx, bucket, name, mustGetPutObjReader(t, bytes.NewReader(data), int64(len(data)), "", ""), ObjectOptions{}); err != nil {
			t.Fatalf("put %s: %v", name, err)
		}
	}
	check := func(step, parent string) {
		t.Helper()
		for _, c := range children {
			if _, err := obj.GetObjectInfo(ctx, bucket, parent+"/"+c, ObjectOptions{}); err != nil {
				t.Errorf("%s: %s/%s is gone: %v", step, parent, c, err)
			}
		}
	}

	// The clean-up of abandoned data on every drive of the object's set.
	put("b")
	for _, c := range children {
		put("b/" + c)
	}
	set := obj.(*erasureServerPools).serverPools[0].getHashedSet("b")
	for _, disk := range set.getDisks() {
		if disk != nil {
			_ = disk.CleanAbandonedData(ctx, bucket, "b")
		}
	}
	if _, err := obj.GetObjectInfo(ctx, bucket, "b", ObjectOptions{}); err != nil {
		t.Fatalf("CleanAbandonedData removed b itself: %v", err)
	}
	check("CleanAbandonedData of b", "b")

	// The exact delete, as decommission, rebalance and expiry do it.
	put("a")
	for _, c := range children {
		put("a/" + c)
	}
	if _, err := obj.DeleteObject(ctx, bucket, encodeDirObject("a"), ObjectOptions{DeletePrefix: true, DeletePrefixObject: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := obj.GetObjectInfo(ctx, bucket, "a", ObjectOptions{}); err == nil {
		t.Error("the exact delete left a")
	}
	check("the exact delete of a", "a")
}
