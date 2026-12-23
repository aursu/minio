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

package logger

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3/logger/audit"
	"github.com/minio/minio/internal/auth"
	types "github.com/minio/minio/internal/logger/target/loggertypes"
)

// auditCapture is an audit target that keeps the entries it is sent.
type auditCapture struct{ entries []audit.Entry }

func (c *auditCapture) String() string                    { return "capture" }
func (c *auditCapture) Endpoint() string                  { return "" }
func (c *auditCapture) Stats() types.TargetStats          { return types.TargetStats{} }
func (c *auditCapture) Init(ctx context.Context) error    { return nil }
func (c *auditCapture) IsOnline(ctx context.Context) bool { return true }
func (c *auditCapture) Cancel()                           {}
func (c *auditCapture) Type() types.TargetType            { return types.TargetHTTP }

func (c *auditCapture) Send(ctx context.Context, entry any) error {
	if e, ok := entry.(audit.Entry); ok {
		c.entries = append(c.entries, e)
	}
	return nil
}

// TestAuditLogVerifiedClaims: with no claims of its own, an entry records
// those of the session token the request authenticated with (a temporary
// credential's), none for a static key or a service account; claims a
// handler passes (STS) are recorded as passed (fork note 213).
func TestAuditLogVerifiedClaims(t *testing.T) {
	capture := &auditCapture{}
	saved := auditTargets.get()
	auditTargets.set([]Target{capture})
	defer auditTargets.set(saved)

	expiry := time.Now().Add(time.Hour).UTC()
	sts := auth.Credentials{
		AccessKey: "STSKEY", SessionToken: "token", Expiration: expiry, ParentUser: "u1",
		Claims: map[string]any{"accessKey": "STSKEY", "parent": "u1"},
	}
	svc := auth.Credentials{
		AccessKey: "SVCKEY", SessionToken: "token", Expiration: expiry, ParentUser: "u1",
		Claims: map[string]any{"parent": "u1", "sa-policy": "inherited-policy"},
	}
	static := auth.Credentials{AccessKey: "u1", Claims: map[string]any{}}
	issued := map[string]any{"accessKey": "ISSUED"}

	for _, c := range []struct {
		name   string
		cred   auth.Credentials
		passed map[string]any
		filter []string
		want   map[string]any
	}{
		{"temporary credential", sts, nil, nil, sts.Claims},
		{"temporary credential, filtered", sts, nil, []string{"parent"}, map[string]any{"accessKey": "STSKEY"}},
		{"service account", svc, nil, nil, nil},
		{"static key", static, nil, nil, nil},
		{"no credential", auth.Credentials{}, nil, nil, nil},
		{"claims passed", sts, issued, nil, issued},
	} {
		capture.entries = nil
		before := maps.Clone(c.cred.Claims)
		ctx := SetReqInfo(t.Context(), &ReqInfo{Cred: c.cred})
		AuditLog(ctx, httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/bucket", nil), c.passed, c.filter...)
		if len(capture.entries) != 1 {
			t.Fatalf("%s: %d entries", c.name, len(capture.entries))
		}
		if got := capture.entries[0].ReqClaims; !maps.Equal(got, c.want) || (got == nil) != (c.want == nil) {
			t.Errorf("%s: claims %v, want %v", c.name, got, c.want)
		}
		if !maps.Equal(c.cred.Claims, before) {
			t.Errorf("%s: the credential's claims changed to %v", c.name, c.cred.Claims)
		}
	}
}
