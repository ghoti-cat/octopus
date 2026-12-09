//go:build !linux

package tape

import "errors"

func readCompressionLogPage32(string) ([]byte, error) {
	return nil, errors.New("tape: SCSI log sense is only supported on Linux")
}
