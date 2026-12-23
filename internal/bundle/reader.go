// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"context"
	"io"
)

// ContextReader returns a reader that fails with the context's error once
// ctx is done, so a long copy from r stops at its next read.
func ContextReader(ctx context.Context, r io.Reader) io.Reader {
	return cancellable{ctx, r}
}
