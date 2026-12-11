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

package provider

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestKeycloakLookupUserNotFound checks that a 404 for a user counts as
// "user removed" only when the realm answers: a wrong admin URL or realm
// answers 404 for every user and must not make every user look removed.
func TestKeycloakLookupUserNotFound(t *testing.T) {
	cases := []struct {
		name        string
		realmAnswer int // status of the realm's user list
		wantErr     bool
	}{
		{"user removed, realm answers", http.StatusOK, false},
		{"wrong admin URL or realm", http.StatusNotFound, true},
		{"no permission on the realm", http.StatusForbidden, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"access_token":"t","expires_in":300}`))
			})
			mux.HandleFunc("/admin/realms/r/users/gone", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNotFound)
			})
			mux.HandleFunc("/admin/realms/r/users", func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer t" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				w.WriteHeader(c.realmAnswer)
				if c.realmAnswer == http.StatusOK {
					w.Write([]byte(`[]`))
				}
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()

			p, err := KeyCloak(
				WithAdminURL(srv.URL+"/admin"),
				WithRealm("r"),
				WithOpenIDConfig(DiscoveryDoc{TokenEndpoint: srv.URL + "/token"}),
			)
			if err != nil {
				t.Fatal(err)
			}
			if err = p.LoginWithClientID("c", "s"); err != nil {
				t.Fatal(err)
			}
			u, err := p.LookupUser("gone")
			if c.wantErr {
				if err == nil {
					t.Fatalf("got user %+v and no error: every user would be removed", u)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if u.Enabled || u.ID != "gone" {
				t.Fatalf("got %+v, want the removed user", u)
			}
		})
	}
}
