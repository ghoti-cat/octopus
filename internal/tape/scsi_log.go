package tape

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
)

// probeWriteStats queries cumulative SCSI LOG SENSE write counters. It prefers
// 64-bit Sequential Access Device counters (0x0c), then standard (0x1b) and
// legacy (0x32) Data Compression pages. Both samples in a measurement must use
// the same page.
func probeWriteStats(ctx context.Context, readPage func(byte) ([]byte, error)) (WriteStats, error) {
	var failures []error
	for _, page := range [...]byte{0x0c, 0x1b, 0x32} {
		if err := ctx.Err(); err != nil {
			return WriteStats{}, err
		}
		raw, err := readPage(page)
		if err == nil {
			var st WriteStats
			st, err = parseWriteLogPage(page, raw)
			if err == nil {
				return st, nil
			}
		}
		failures = append(failures, fmt.Errorf("LOG SENSE 0x%02x: %w", page, err))
	}
	return WriteStats{}, errors.Join(failures...)
}

func parseWriteLogPage(page byte, data []byte) (WriteStats, error) {
	if len(data) < 4 || data[0]&0x3f != page || data[1] != 0 {
		return WriteStats{}, errors.New("unexpected log page header")
	}
	end := 4 + int(binary.BigEndian.Uint16(data[2:4]))
	if end > len(data) {
		return WriteStats{}, errors.New("truncated log page")
	}
	var params [10][]byte
	for off := 4; off < end; {
		if off+4 > end || off+4+int(data[off+3]) > end {
			return WriteStats{}, errors.New("truncated log parameter")
		}
		code := int(binary.BigEndian.Uint16(data[off:]))
		next := off + 4 + int(data[off+3])
		if code < len(params) {
			params[code] = data[off+4 : next]
		}
		off = next
	}

	st := WriteStats{LogPage: page, Supported: true}
	switch page {
	case 0x0c:
		if len(params[0]) != 8 || len(params[1]) != 8 {
			return WriteStats{}, errors.New("missing 64-bit write counters")
		}
		st.BytesFromHost = int64(binary.BigEndian.Uint64(params[0]))
		st.BytesToMedium = int64(binary.BigEndian.Uint64(params[1]))
	case 0x1b, 0x32:
		for _, p := range params[6:10] {
			if len(p) != 4 {
				return WriteStats{}, errors.New("incomplete compression counters")
			}
		}
		// Megabytes are decimal and rounded, with a signed residual in bytes.
		counter := func(mb, residual []byte) int64 {
			return int64(binary.BigEndian.Uint32(mb))*1_000_000 + int64(int32(binary.BigEndian.Uint32(residual)))
		}
		st.BytesFromHost = counter(params[6], params[7])
		st.BytesToMedium = counter(params[8], params[9])
	default:
		return WriteStats{}, errors.New("unsupported write counter page")
	}
	if st.BytesFromHost < 0 || st.BytesToMedium < 0 {
		return WriteStats{}, errors.New("invalid write counters")
	}
	return st, nil
}

// decodeLogSenseTransfer validates an SG_IO LOG SENSE transfer result, formats
// any returned SCSI sense bytes into the error string, and guards residual byte
// counts against overflow or short headers.
func decodeLogSenseTransfer(buf []byte, resid int32, status uint8, hostStatus, driverStatus uint16, sbLenWr uint8, sense []byte) ([]byte, error) {
	if status != 0 || hostStatus != 0 || driverStatus != 0 {
		rawSense := sense[:min(int(sbLenWr), len(sense))]
		if detail := formatSCSISense(rawSense); detail != "" {
			return nil, fmt.Errorf("SCSI status=%d host=%d driver=%d (%s)", status, hostStatus, driverStatus, detail)
		}
		return nil, fmt.Errorf("SCSI status=%d host=%d driver=%d", status, hostStatus, driverStatus)
	}
	if resid < 0 || int(resid) > len(buf)-4 {
		return nil, fmt.Errorf("invalid LOG SENSE residual %d for %d-byte buffer", resid, len(buf))
	}
	return buf[:len(buf)-int(resid)], nil
}

func formatSCSISense(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	switch raw[0] & 0x7f {
	case 0x70, 0x71:
		if len(raw) >= 14 {
			return fmt.Sprintf("sense_key=0x%x asc=0x%02x ascq=0x%02x sense=%x", raw[2]&0x0f, raw[12], raw[13], raw)
		}
		if len(raw) >= 3 {
			return fmt.Sprintf("sense_key=0x%x sense=%x", raw[2]&0x0f, raw)
		}
	case 0x72, 0x73:
		if len(raw) >= 4 {
			return fmt.Sprintf("sense_key=0x%x asc=0x%02x ascq=0x%02x sense=%x", raw[1]&0x0f, raw[2], raw[3], raw)
		}
	}
	return fmt.Sprintf("sense=%x", raw)
}
