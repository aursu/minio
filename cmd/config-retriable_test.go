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
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
)

// A write cut short at startup, such as pool.bin saved to the drives of a
// peer that is still starting, is retried although it is reported as
// IncompleteBody: its cause is kept (toObjectErr, putObject's rename). So is
// a cancellation that arrives as text from a peer that stops or restarts.
// This server's own cancellation, and a short body without a cause, are not
// (note 108).
func TestConfigRetriableIncompleteBody(t *testing.T) {
	const bucket, object = minioMetaBucket, "pool.bin"
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"unexpected EOF", toObjectErr(io.ErrUnexpectedEOF, bucket, object), true},
		{"unexpected EOF from a peer, as text", toObjectErr(errors.New(io.ErrUnexpectedEOF.Error()), bucket, object), true},
		{"short write", toObjectErr(io.ErrShortWrite, bucket, object), true},
		{"deadline", toObjectErr(context.DeadlineExceeded, bucket, object), true},
		{"wrapped", fmt.Errorf("saving pool.bin: %w", toObjectErr(io.ErrUnexpectedEOF, bucket, object)), true},
		{"temporary files removed before the rename", IncompleteBody{Bucket: bucket, Object: object, Err: errFileNotFound}, true},
		{"canceled here", toObjectErr(context.Canceled, bucket, object), false},
		{"canceled here, wrapped", toObjectErr(fmt.Errorf("rename: %w", context.Canceled), bucket, object), false},
		{"canceled by a peer, as text", toObjectErr(errors.New(context.Canceled.Error()), bucket, object), true},
		{"no cause", IncompleteBody{Bucket: bucket, Object: object}, false},
	} {
		if got := configRetriableErrors(tc.err); got != tc.want {
			t.Errorf("%s: retriable %v, want %v", tc.name, got, tc.want)
		}
	}
}
