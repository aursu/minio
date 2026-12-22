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
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/minio/madmin-go/v3"
	"github.com/minio/pkg/v3/policy"
)

// Adding members needs admin:AddUserToGroup, removing them or deleting an
// empty group admin:RemoveUserFromGroup (fork note 209).
func TestUpdateGroupMembersAuthz(t *testing.T) {
	ctx := t.Context()
	bed, err := prepareAdminErasureTestBed(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer bed.TearDown()

	for name, action := range map[string]string{"adder": "admin:AddUserToGroup", "remover": "admin:RemoveUserFromGroup"} {
		p, err := policy.ParseConfig(strings.NewReader(fmt.Sprintf(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["%s"]}]}`, action)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = globalIAMSys.SetPolicy(ctx, name, *p); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range []string{"adder", "remover", "mem1", "mem2", "mem3"} {
		if _, err := globalIAMSys.CreateUser(ctx, u, madmin.AddOrUpdateUserReq{SecretKey: u + "-secret-key", Status: madmin.AccountEnabled}); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range []string{"adder", "remover"} {
		if _, err := globalIAMSys.PolicyDBSet(ctx, u, u, regUser, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := globalIAMSys.AddUsersToGroup(ctx, "g1", []string{"mem1", "mem2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := globalIAMSys.AddUsersToGroup(ctx, "g2", []string{"mem3"}); err != nil {
		t.Fatal(err)
	}
	if _, err := globalIAMSys.RemoveUsersFromGroup(ctx, "g2", []string{"mem3"}); err != nil {
		t.Fatal(err)
	}

	update := func(user string, req madmin.GroupAddRemove) int {
		body, _ := json.Marshal(req)
		r, err := newTestSignedRequestV4(http.MethodPut, "http://127.0.0.1:9000"+adminPathPrefix+adminAPIVersionPrefix+"/update-group-members",
			int64(len(body)), bytes.NewReader(body), user, user+"-secret-key", nil)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		bed.router.ServeHTTP(rec, r)
		return rec.Code
	}
	members := func(group string) string {
		gd, err := globalIAMSys.GetGroupDescription(group)
		if err != nil {
			return "(no group)"
		}
		slices.Sort(gd.Members)
		return strings.Join(gd.Members, ",")
	}
	for _, tc := range []struct {
		name    string
		user    string
		req     madmin.GroupAddRemove
		code    int
		group   string
		members string
	}{
		{"adder removes mem1", "adder", madmin.GroupAddRemove{Group: "g1", Members: []string{"mem1"}, IsRemove: true}, 403, "g1", "mem1,mem2"},
		{"adder deletes the empty g2", "adder", madmin.GroupAddRemove{Group: "g2", IsRemove: true}, 403, "g2", ""},
		{"remover adds mem3", "remover", madmin.GroupAddRemove{Group: "g1", Members: []string{"mem3"}}, 403, "g1", "mem1,mem2"},
		{"remover removes mem2", "remover", madmin.GroupAddRemove{Group: "g1", Members: []string{"mem2"}, IsRemove: true}, 200, "g1", "mem1"},
		{"adder adds mem3", "adder", madmin.GroupAddRemove{Group: "g1", Members: []string{"mem3"}}, 200, "g1", "mem1,mem3"},
		{"remover deletes the empty g2", "remover", madmin.GroupAddRemove{Group: "g2", IsRemove: true}, 200, "g2", "(no group)"},
	} {
		if code := update(tc.user, tc.req); code != tc.code || members(tc.group) != tc.members {
			t.Errorf("%s: HTTP %d, %s = %q; want %d, %q", tc.name, code, tc.group, members(tc.group), tc.code, tc.members)
		}
	}
}
