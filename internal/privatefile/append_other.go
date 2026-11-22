//go:build !unix

package privatefile

import (
	"errors"
	"fmt"
	"runtime"
)

// Append fails without touching path when Unix ownership and no-follow
// guarantees are unavailable. This also applies to nil-record preflights.
func Append(path string, record []byte) error {
	return fmt.Errorf("private append is unsupported on %s: Unix ownership and no-follow guarantees are required: %w", runtime.GOOS, errors.ErrUnsupported)
}
