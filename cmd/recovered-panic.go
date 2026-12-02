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
	"fmt"
	"runtime/debug"

	xioutil "github.com/minio/minio/internal/ioutil"
	"github.com/minio/minio/internal/logger"
)

// recoveredPanic logs a panic recovered on a goroutine of our own, with its
// stack, and returns it as an error for the request that ran into it. A
// panic on a goroutine that net/http or the grid did not start reaches no
// recover of theirs and would end the process; one malformed object or
// internode payload must fail its request, not the node. The stack is
// logged so that the defect behind it is still seen and fixed.
// Call it from the deferred function that recovered rec.
func recoveredPanic(ctx context.Context, where string, rec any) error {
	internalLogIf(ctx, fmt.Errorf("recovered panic in %s: %v\n%s", where, rec, debug.Stack()), logger.ErrorKind)
	return fmt.Errorf("%w in %s: %v", xioutil.ErrRecoveredPanic, where, rec)
}

// recoverInto, deferred directly, turns a panic of the function deferring
// it into *err (see recoveredPanic). recover only stops a panic when the
// deferred function itself calls it, so this must be the deferred call, not
// a function called by one.
func recoverInto(ctx context.Context, where string, err *error) {
	if rec := recover(); rec != nil {
		*err = recoveredPanic(ctx, where, rec)
	}
}

func init() {
	xioutil.OnPanic = func(rec any, stack []byte) {
		internalLogIf(GlobalContext, fmt.Errorf("recovered panic in deadline-bounded storage work: %v\n%s", rec, stack), logger.ErrorKind)
	}
}
