package tape

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"syscall"
)

const (
	// DefaultBlockSize is the payload streaming block size used when a caller
	// passes a non-positive block size.
	DefaultBlockSize = 256 * 1024
	// MaxBlockSize is the maximum tape block size (16 MiB SCSI READ(6)/WRITE(6) limit).
	MaxBlockSize = 16 << 20
)

var (
	// ErrTapeFull is returned by WriteFragment when the destination reports
	// ENOSPC (early-warning end of tape).
	ErrTapeFull = errors.New("tape: cartridge full")
	// ErrEndOfData is returned by drive readers when the tape is positioned at
	// end of recorded data (EOD).
	ErrEndOfData = errors.New("tape: end of data")
)

// WriteFragment writes the header block for hdr followed by the raw bytes of
// src, streamed in blockSize writes. onProgress, when non-nil, receives the
// cumulative payload bytes committed by this call.
//
// It returns the committed payload byte count and the hex SHA-256 of those
// bytes. When dst reports ENOSPC the error wraps ErrTapeFull and the returned
// count and checksum describe only the committed prefix, so the caller can
// write a filemark and continue the remaining bytes on another cartridge.
// The caller is responsible for writing the terminating filemark.
func WriteFragment(ctx context.Context, dst io.Writer, src io.Reader, hdr FragmentHeader, blockSize int, onProgress func(int64)) (int64, string, error) {
	block, err := EncodeHeader(hdr)
	if err != nil {
		return 0, "", err
	}
	sum := sha256.New()
	if err := writeBlock(dst, block); err != nil {
		return 0, hexSum(sum), writeError(err)
	}

	buf := make([]byte, normalizeBlockSize(blockSize))
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, hexSum(sum), err
		}
		n, rerr := io.ReadFull(src, buf)
		if n > 0 {
			w, werr := dst.Write(buf[:n])
			if w > 0 {
				sum.Write(buf[:w])
				total += int64(w)
				if onProgress != nil {
					onProgress(total)
				}
			}
			if werr == nil && w < n {
				werr = io.ErrShortWrite
			}
			if werr != nil {
				return total, hexSum(sum), writeError(werr)
			}
		}
		switch {
		case rerr == nil:
		case errors.Is(rerr, io.EOF), errors.Is(rerr, io.ErrUnexpectedEOF):
			return total, hexSum(sum), nil
		default:
			return total, hexSum(sum), fmt.Errorf("tape: read source: %w", rerr)
		}
	}
}

// ReadFragment reads and verifies one header block from src, then streams the
// raw payload until io.EOF (the tape filemark) into dst. When dst is nil the
// payload is only counted and hashed, as needed by catalog scans. onProgress,
// when non-nil, receives the cumulative payload bytes read.
func ReadFragment(ctx context.Context, src io.Reader, dst io.Writer, blockSize int, onProgress func(int64)) (FragmentHeader, int64, string, error) {
	sum := sha256.New()
	hdr, err := ReadHeader(src)
	if err != nil {
		return hdr, 0, hexSum(sum), err
	}
	buf := make([]byte, normalizeBlockSize(blockSize))
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return hdr, total, hexSum(sum), err
		}
		n, rerr := src.Read(buf)
		if n == 0 && errors.Is(rerr, syscall.ENOMEM) && len(buf) < MaxBlockSize {
			buf = make([]byte, min(len(buf)*2, MaxBlockSize))
			continue
		}
		if n > 0 {
			if dst != nil {
				if err := writeBlock(dst, buf[:n]); err != nil {
					return hdr, total, hexSum(sum), fmt.Errorf("tape: write destination: %w", err)
				}
			}
			sum.Write(buf[:n])
			total += int64(n)
			if onProgress != nil {
				onProgress(total)
			}
		}
		if errors.Is(rerr, io.EOF) {
			return hdr, total, hexSum(sum), nil
		}
		if rerr != nil {
			return hdr, total, hexSum(sum), fmt.Errorf("tape: read payload: %w", rerr)
		}
	}
}

func writeBlock(dst io.Writer, p []byte) error {
	n, err := dst.Write(p)
	if err == nil && n < len(p) {
		return io.ErrShortWrite
	}
	return err
}

func writeError(err error) error {
	if errors.Is(err, syscall.ENOSPC) {
		return fmt.Errorf("%w: %w", ErrTapeFull, err)
	}
	return fmt.Errorf("tape: write: %w", err)
}

func normalizeBlockSize(n int) int {
	if n <= 0 {
		return DefaultBlockSize
	}
	return n
}

func hexSum(h hash.Hash) string {
	return hex.EncodeToString(h.Sum(nil))
}
