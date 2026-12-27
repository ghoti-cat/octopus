// Package tape implements the Octopus on-tape fragment format together with
// the tape library hardware abstractions (changer and drives) and their Linux
// and disk-backed mock implementations.
package tape

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"syscall"
	"time"
)

const (
	// HeaderSize is the size of the self-describing header block that starts
	// every native tape file written by Octopus.
	HeaderSize = 4096
	// HeaderMagic identifies an Octopus fragment header block.
	HeaderMagic = "OCTOPUS1"
	// HeaderVersion is the current FragmentHeader JSON schema version.
	HeaderVersion = 1
	// MaxHeaderJSON is the largest JSON payload that fits in a header block.
	MaxHeaderJSON = HeaderSize - headerJSONOffset

	headerLenOffset  = len(HeaderMagic)
	headerSumOffset  = headerLenOffset + 4
	headerJSONOffset = headerSumOffset + sha256.Size
)

var (
	// ErrEmptyFile is returned when a tape file ends before any header byte.
	ErrEmptyFile = errors.New("tape: empty tape file")
	// ErrInvalidMagic is returned when a header block lacks the OCTOPUS1 magic.
	ErrInvalidMagic = errors.New("tape: invalid header magic")
	// ErrHeaderChecksum is returned when the header JSON SHA-256 does not match.
	ErrHeaderChecksum = errors.New("tape: header checksum mismatch")
	// ErrInvalidHeader is returned for malformed or oversized headers.
	ErrInvalidHeader = errors.New("tape: invalid header")
	// ErrTruncatedHeader is returned when a tape file ends mid-header block
	// (< HeaderSize bytes), meaning the drive has already crossed the filemark.
	ErrTruncatedHeader = fmt.Errorf("%w: truncated header block", ErrInvalidHeader)
)

// HeaderIOError reports how many header bytes were transferred before an I/O failure.
type HeaderIOError struct {
	Bytes int
	Err   error
}

func (e *HeaderIOError) Error() string {
	return fmt.Sprintf("tape: header I/O after %d bytes: %v", e.Bytes, e.Err)
}

func (e *HeaderIOError) Unwrap() error { return e.Err }

// FragmentHeader is the JSON metadata stored in every fragment header block.
type FragmentHeader struct {
	Version        int             `json:"version"`
	PoolName       string          `json:"pool_name"`
	VolumeTag      string          `json:"volume_tag"`
	TapeFileNumber int             `json:"tape_file_number"`
	FileID         string          `json:"file_id"`
	ObjectKey      string          `json:"object_key"`
	ContentType    string          `json:"content_type"`
	TotalFileSize  int64           `json:"total_file_size"`
	FileSHA256     string          `json:"file_sha256"`
	FragmentIndex  int             `json:"fragment_index"`
	FragmentOffset int64           `json:"fragment_offset"`
	Compression    bool            `json:"compression"`
	CreatedAt      time.Time       `json:"created_at"`
	Metadata       json.RawMessage `json:"metadata,omitempty"`
}

// ValidateHeaderFit checks that a FragmentHeader containing poolName,
// objectKey, contentType, and metadata fits within HeaderSize even under
// worst-case runtime field widths (volume tag, UUID, SHA-256, offsets).
func ValidateHeaderFit(poolName, objectKey, contentType string, metadata json.RawMessage) error {
	_, err := EncodeHeader(FragmentHeader{
		PoolName:       poolName,
		VolumeTag:      "0000000000000000",
		TapeFileNumber: 999999999,
		FileID:         "00000000-0000-0000-0000-000000000000",
		ObjectKey:      objectKey,
		ContentType:    contentType,
		TotalFileSize:  1 << 60,
		FileSHA256:     "0000000000000000000000000000000000000000000000000000000000000000",
		FragmentIndex:  999999,
		FragmentOffset: 1 << 60,
		Compression:    true,
		CreatedAt:      time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC),
		Metadata:       metadata,
	})
	return err
}

// EncodeHeader renders hdr as a zero-padded HeaderSize block. Version is
// always written as HeaderVersion.
func EncodeHeader(hdr FragmentHeader) ([]byte, error) {
	hdr.Version = HeaderVersion
	payload, err := json.Marshal(hdr)
	if err != nil {
		return nil, fmt.Errorf("tape: encode header: %w", err)
	}
	if len(payload) > MaxHeaderJSON {
		return nil, fmt.Errorf("%w: JSON is %d bytes, limit %d", ErrInvalidHeader, len(payload), MaxHeaderJSON)
	}
	block := make([]byte, HeaderSize)
	copy(block, HeaderMagic)
	binary.BigEndian.PutUint32(block[headerLenOffset:], uint32(len(payload)))
	sum := sha256.Sum256(payload)
	copy(block[headerSumOffset:], sum[:])
	copy(block[headerJSONOffset:], payload)
	return block, nil
}

// DecodeHeader parses and verifies a HeaderSize header block.
func DecodeHeader(block []byte) (FragmentHeader, error) {
	var hdr FragmentHeader
	if len(block) < HeaderSize {
		return hdr, fmt.Errorf("%w: block is %d bytes", ErrInvalidHeader, len(block))
	}
	if !bytes.Equal(block[:headerLenOffset], []byte(HeaderMagic)) {
		return hdr, ErrInvalidMagic
	}
	n := binary.BigEndian.Uint32(block[headerLenOffset:headerSumOffset])
	if n < 1 || n > uint32(MaxHeaderJSON) {
		return hdr, fmt.Errorf("%w: JSON length %d", ErrInvalidHeader, n)
	}
	payload := block[headerJSONOffset : headerJSONOffset+int(n)]
	sum := sha256.Sum256(payload)
	if !bytes.Equal(sum[:], block[headerSumOffset:headerJSONOffset]) {
		return hdr, ErrHeaderChecksum
	}
	if err := json.Unmarshal(payload, &hdr); err != nil {
		return hdr, fmt.Errorf("%w: %w", ErrInvalidHeader, err)
	}
	if hdr.Version != HeaderVersion {
		return hdr, fmt.Errorf("%w: unsupported version %d", ErrInvalidHeader, hdr.Version)
	}
	return hdr, nil
}

// ReadHeader reads exactly one header block from r and verifies it. It returns
// ErrEmptyFile when r is immediately at io.EOF (an empty tape file).
func ReadHeader(r io.Reader) (FragmentHeader, error) {
	block := make([]byte, HeaderSize)
	if n, err := io.ReadFull(r, block); err != nil {
		switch {
		case errors.Is(err, io.EOF):
			return FragmentHeader{}, ErrEmptyFile
		case errors.Is(err, io.ErrUnexpectedEOF):
			return FragmentHeader{}, &HeaderIOError{Bytes: n, Err: ErrTruncatedHeader}
		case errors.Is(err, syscall.ENOMEM):
			return FragmentHeader{}, fmt.Errorf("%w: oversized header block: %w", ErrInvalidHeader, err)
		default:
			return FragmentHeader{}, err
		}
	}
	return DecodeHeader(block)
}
