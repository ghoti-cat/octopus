//go:build !unix

package engine

import "errors"

// diskSpace is unsupported on non-Unix platforms.
func diskSpace(string) (free, total int64, err error) {
	return 0, 0, errors.New("engine: disk space unavailable on this platform")
}
