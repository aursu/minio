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
	"errors"
	"testing"

	xioutil "github.com/minio/minio/internal/ioutil"
)

// recoverInto, deferred, turns a panic into the deferring function's error,
// as the GET read goroutine and HealObject use it; without a panic the
// error is left as the function set it.
func TestRecoverInto(t *testing.T) {
	failing := func() (err error) {
		defer recoverInto(t.Context(), "test", &err)
		var s []int
		_ = s[3] // index out of range panics
		return nil
	}
	if err := failing(); !errors.Is(err, xioutil.ErrRecoveredPanic) {
		t.Fatalf("err = %v, want ErrRecoveredPanic", err)
	}

	errOwn := errors.New("own error")
	plain := func() (err error) {
		defer recoverInto(t.Context(), "test", &err)
		return errOwn
	}
	if err := plain(); err != errOwn {
		t.Fatalf("err = %v, want the function's own error", err)
	}
}
