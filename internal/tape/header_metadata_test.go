package tape

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestHeaderMetadataRoundTrip(t *testing.T) {
	hdr := sampleHeader()
	hdr.Metadata = json.RawMessage(`{"vmid":913,"vmtype":"qemu","notes":"nightly"}`)

	block, err := EncodeHeader(hdr)
	if err != nil {
		t.Fatalf("EncodeHeader: %v", err)
	}
	got, err := DecodeHeader(block)
	if err != nil {
		t.Fatalf("DecodeHeader: %v", err)
	}
	if !bytes.Equal(got.Metadata, hdr.Metadata) {
		t.Fatalf("metadata = %s, want %s", got.Metadata, hdr.Metadata)
	}
}

func TestHeaderMetadataOmittedWhenEmpty(t *testing.T) {
	hdr := sampleHeader()
	hdr.Metadata = nil

	block, err := EncodeHeader(hdr)
	if err != nil {
		t.Fatalf("EncodeHeader: %v", err)
	}
	if bytes.Contains(block, []byte(`"metadata"`)) {
		t.Fatalf("empty metadata should be omitted from header JSON")
	}
}

func TestValidateHeaderFit(t *testing.T) {
	okMeta := json.RawMessage(`{"vmid":101,"notes":"small"}`)
	if err := ValidateHeaderFit("backup", "orca/vzdump-qemu-101.tar", "application/x-tar", okMeta); err != nil {
		t.Fatalf("ValidateHeaderFit valid metadata: %v", err)
	}
	oversized := json.RawMessage(`{"blob":"` + strings.Repeat("x", MaxHeaderJSON) + `"}`)
	if err := ValidateHeaderFit("backup", "orca/vzdump-qemu-101.tar", "application/x-tar", oversized); !errors.Is(err, ErrInvalidHeader) {
		t.Fatalf("ValidateHeaderFit oversized err = %v, want ErrInvalidHeader", err)
	}
}
