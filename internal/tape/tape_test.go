package tape

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ghoti-cat/octopus/internal/testutil"
)

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func testPayload(n int) []byte {
	return testutil.Payload(n, 7)
}

func sampleHeader() FragmentHeader {
	return FragmentHeader{
		PoolName:       "vm-backups",
		VolumeTag:      "OCT001L6",
		TapeFileNumber: 3,
		FileID:         "550e8400-e29b-41d4-a716-446655440000",
		ObjectKey:      "pve/vm-101.vma.zst",
		ContentType:    "application/zstd",
		TotalFileSize:  10737418240,
		FileSHA256:     strings.Repeat("ab", 32),
		FragmentIndex:  1,
		FragmentOffset: 4096,
		Compression:    true,
		CreatedAt:      time.Date(2026, 12, 8, 21, 35, 0, 0, time.UTC),
	}
}

func TestHeaderRoundTrip(t *testing.T) {
	hdr := sampleHeader()
	block, err := EncodeHeader(hdr)
	if err != nil {
		t.Fatal(err)
	}
	if len(block) != HeaderSize || string(block[:8]) != HeaderMagic {
		t.Fatalf("bad block: len=%d magic=%q", len(block), block[:8])
	}
	got, err := DecodeHeader(block)
	if err != nil {
		t.Fatal(err)
	}
	hdr.Version = HeaderVersion
	if !reflect.DeepEqual(got, hdr) {
		t.Fatalf("got %+v, want %+v", got, hdr)
	}
	if _, err := EncodeHeader(FragmentHeader{ObjectKey: strings.Repeat("x", HeaderSize)}); !errors.Is(err, ErrInvalidHeader) {
		t.Fatalf("oversized header: got %v", err)
	}
}

func TestHeaderCorruption(t *testing.T) {
	good, err := EncodeHeader(sampleHeader())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		mutate func(b []byte) []byte
		want   error
	}{
		{"magic", func(b []byte) []byte { b[0] = 'X'; return b }, ErrInvalidMagic},
		{"json byte", func(b []byte) []byte { b[headerJSONOffset+5] ^= 0x01; return b }, ErrHeaderChecksum},
		{"checksum byte", func(b []byte) []byte { b[headerSumOffset] ^= 0xff; return b }, ErrHeaderChecksum},
		{"zero length", func(b []byte) []byte { clear(b[headerLenOffset:headerSumOffset]); return b }, ErrInvalidHeader},
		{"length too large", func(b []byte) []byte { b[headerLenOffset+2] = 0x10; return b }, ErrInvalidHeader},
		{"length 32-bit overflow", func(b []byte) []byte {
			binary.BigEndian.PutUint32(b[headerLenOffset:headerSumOffset], 0x80000001)
			return b
		}, ErrInvalidHeader},
		{"short block", func(b []byte) []byte { return b[:100] }, ErrInvalidHeader},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := DecodeHeader(tt.mutate(slices.Clone(good))); !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func TestReadHeaderErrors(t *testing.T) {
	good, err := EncodeHeader(sampleHeader())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		in   io.Reader
		want error
	}{
		{"empty file", bytes.NewReader(nil), ErrEmptyFile},
		{"truncated", bytes.NewReader(good[:HeaderSize-1]), ErrTruncatedHeader},
		{"not octopus", bytes.NewReader(make([]byte, HeaderSize)), ErrInvalidMagic},
		{"oversized st block", errReader{syscall.ENOMEM}, ErrInvalidHeader},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ReadHeader(tt.in)
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
			headerErr, ok := errors.AsType[*HeaderIOError](err)
			if ok != errors.Is(tt.want, ErrTruncatedHeader) || (ok && headerErr.Bytes != HeaderSize-1) {
				t.Fatalf("unexpected header I/O error: %v", err)
			}
		})
	}
}

func TestFragmentRoundTrip(t *testing.T) {
	const bs = 1024
	for _, size := range []int{0, 1, bs - 1, bs, bs + 1, 5*bs + 17} {
		payload := testPayload(size)
		var tapeFile bytes.Buffer
		var progress []int64
		n, sum, err := WriteFragment(t.Context(), &tapeFile, bytes.NewReader(payload), sampleHeader(), bs, func(p int64) { progress = append(progress, p) })
		if err != nil || n != int64(size) || sum != sha(payload) {
			t.Fatalf("size %d: write n=%d err=%v", size, n, err)
		}
		if size > 0 && progress[len(progress)-1] != int64(size) {
			t.Fatalf("size %d: progress %v", size, progress)
		}
		// Native layout: payload is raw after the header (dd bs=4096 skip=1).
		if !bytes.Equal(tapeFile.Bytes()[HeaderSize:], payload) {
			t.Fatalf("size %d: payload not raw after header", size)
		}
		var out bytes.Buffer
		hdr, rn, rsum, err := ReadFragment(t.Context(), &tapeFile, &out, bs, nil)
		if err != nil || rn != int64(size) || rsum != sum || hdr.ObjectKey != "pve/vm-101.vma.zst" || !bytes.Equal(out.Bytes(), payload) {
			t.Fatalf("size %d: read n=%d err=%v", size, rn, err)
		}
	}
}

func TestReadFragmentCountOnlyAndErrors(t *testing.T) {
	payload := testPayload(3000)
	var tapeFile bytes.Buffer
	if _, _, err := WriteFragment(t.Context(), &tapeFile, bytes.NewReader(payload), sampleHeader(), 0, nil); err != nil {
		t.Fatal(err)
	}
	_, n, sum, err := ReadFragment(t.Context(), bytes.NewReader(tapeFile.Bytes()), nil, 0, nil)
	if err != nil || n != 3000 || sum != sha(payload) {
		t.Fatalf("count-only: n=%d err=%v", n, err)
	}
	if _, _, _, err := ReadFragment(t.Context(), eodReader{}, nil, 0, nil); !errors.Is(err, ErrEndOfData) {
		t.Fatalf("eod: got %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := WriteFragment(ctx, io.Discard, bytes.NewReader(payload), sampleHeader(), 0, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled write: got %v", err)
	}
}

// capWriter fails with ENOSPC once a write would exceed its capacity.
type capWriter struct {
	buf      bytes.Buffer
	capacity int
	partial  bool // accept the fitting prefix of the failing write
}

func (w *capWriter) Write(p []byte) (int, error) {
	room := w.capacity - w.buf.Len()
	if len(p) <= room {
		return w.buf.Write(p)
	}
	n := 0
	if w.partial && room > 0 {
		n, _ = w.buf.Write(p[:room])
	}
	return n, syscall.ENOSPC
}

func TestWriteFragmentENOSPCSplit(t *testing.T) {
	const bs = 1000
	payload := testPayload(10_500)
	tests := []struct {
		name    string
		partial bool
	}{
		{"whole blocks", false},
		{"partial block", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tapes []*capWriter
			var reassembled []byte
			for offset := 0; offset < len(payload); {
				w := &capWriter{capacity: HeaderSize + 3500, partial: tt.partial}
				hdr := sampleHeader()
				hdr.FragmentIndex, hdr.FragmentOffset = len(tapes), int64(offset)
				n, sum, err := WriteFragment(t.Context(), w, bytes.NewReader(payload[offset:]), hdr, bs, nil)
				if err != nil && (!errors.Is(err, ErrTapeFull) || !errors.Is(err, syscall.ENOSPC)) {
					t.Fatal(err)
				}
				if n == 0 || sum != sha(payload[offset:offset+int(n)]) {
					t.Fatalf("fragment %d: n=%d sum mismatch", len(tapes), n)
				}
				tapes = append(tapes, w)
				offset += int(n)
			}
			for i, w := range tapes {
				var out bytes.Buffer
				hdr, _, _, err := ReadFragment(t.Context(), &w.buf, &out, bs, nil)
				if err != nil || hdr.FragmentIndex != i || hdr.FragmentOffset != int64(len(reassembled)) {
					t.Fatalf("fragment %d: hdr=%+v err=%v", i, hdr, err)
				}
				reassembled = append(reassembled, out.Bytes()...)
			}
			if !bytes.Equal(reassembled, payload) {
				t.Fatal("reassembled payload mismatch")
			}
			wantTapes := 4 // 3000-byte fragments of whole blocks
			if tt.partial {
				wantTapes = 3 // 3500-byte fragments
			}
			if len(tapes) != wantTapes {
				t.Fatalf("got %d tapes, want %d", len(tapes), wantTapes)
			}
		})
	}
}

type headerWriteResult struct {
	n   int
	err error
}

func (w headerWriteResult) Write([]byte) (int, error) { return w.n, w.err }

func TestWriteFragmentHeaderErrors(t *testing.T) {
	for _, tt := range []struct {
		name string
		dst  headerWriteResult
		want error
	}{
		{"rejected", headerWriteResult{0, syscall.ENOSPC}, syscall.ENOSPC},
		{"partial", headerWriteResult{100, syscall.ENOSPC}, syscall.ENOSPC},
		{"short", headerWriteResult{100, nil}, io.ErrShortWrite},
		{"device error", headerWriteResult{0, syscall.EIO}, syscall.EIO},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := strings.NewReader("payload")
			n, sum, err := WriteFragment(t.Context(), tt.dst, src, sampleHeader(), 0, nil)
			headerErr, ok := errors.AsType[*HeaderIOError](err)
			if !ok || headerErr.Bytes != tt.dst.n || !errors.Is(err, tt.want) ||
				errors.Is(err, ErrTapeFull) != errors.Is(tt.want, syscall.ENOSPC) {
				t.Fatalf("header error = %v, want %d bytes and %v", err, tt.dst.n, tt.want)
			}
			if n != 0 || sum != sha(nil) || src.Len() != len("payload") {
				t.Fatalf("unexpected payload transfer: n=%d hash=%s remaining=%d", n, sum, src.Len())
			}
		})
	}
}

func TestClassifyVolumeTag(t *testing.T) {
	const def = 42
	tests := []struct {
		raw  string
		want MediaInfo
	}{
		{"", MediaInfo{Unsupported: true, Reason: ReasonUnlabeled}},
		{"   ", MediaInfo{Unsupported: true, Reason: ReasonUnlabeled}},
		{"CLNU00L1", MediaInfo{VolumeTag: "CLNU00L1", MediaType: "CLN", Unsupported: true, Reason: ReasonCleaning}},
		{" cln001 ", MediaInfo{VolumeTag: "cln001", MediaType: "CLN", Unsupported: true, Reason: ReasonCleaning}},
		{"OCT001L4", MediaInfo{VolumeTag: "OCT001L4", MediaType: "L4", CapacityBytes: 800_000_000_000}},
		{"OCT001L5", MediaInfo{VolumeTag: "OCT001L5", MediaType: "L5", CapacityBytes: 1_500_000_000_000}},
		{" OCT001L6 ", MediaInfo{VolumeTag: "OCT001L6", MediaType: "L6", CapacityBytes: 2_500_000_000_000}},
		{"OCT001L7", MediaInfo{VolumeTag: "OCT001L7", MediaType: "L7", CapacityBytes: 6_000_000_000_000}},
		{"OCT001M8", MediaInfo{VolumeTag: "OCT001M8", MediaType: "M8", CapacityBytes: 9_000_000_000_000}},
		{"OCT001L8", MediaInfo{VolumeTag: "OCT001L8", MediaType: "L8", CapacityBytes: 12_000_000_000_000}},
		{"oct001l9", MediaInfo{VolumeTag: "oct001l9", MediaType: "L9", CapacityBytes: 18_000_000_000_000}},
		{"ODD123", MediaInfo{VolumeTag: "ODD123", CapacityBytes: def}},
	}
	for _, tt := range tests {
		if got := ClassifyVolumeTag(tt.raw, def); got != tt.want {
			t.Errorf("ClassifyVolumeTag(%q) = %+v, want %+v", tt.raw, got, tt.want)
		}
	}
}

func TestIsMediaCompatible(t *testing.T) {
	tests := []struct {
		supported []string
		media     string
		want      bool
	}{
		{nil, "L6", true},
		{nil, "", true},
		{nil, "CLN", false},
		{[]string{"L6", "L5"}, "L5", true},
		{[]string{"l6"}, "L6", true},
		{[]string{"L6", "L5"}, "L7", false},
		{[]string{"L6"}, "", false},
		{[]string{"CLN"}, "CLN", false},
	}
	for _, tt := range tests {
		if got := IsMediaCompatible(tt.supported, tt.media); got != tt.want {
			t.Errorf("IsMediaCompatible(%v, %q) = %v", tt.supported, tt.media, got)
		}
	}
}

func TestValidateNonRewindingDevice(t *testing.T) {
	tests := []struct {
		path string
		ok   bool
	}{
		{"/dev/nst0", true},
		{"/dev/nst12a", true},
		{"/dev/tape/by-id/scsi-3500110a00146f7c0-nst", true},
		{"mock-nst0", true},
		{"/dev/st0", false},
		{"/dev/st1l", false},
		{"st3", false},
		{"", false},
	}
	for _, tt := range tests {
		err := ValidateNonRewindingDevice(tt.path)
		if (err == nil) != tt.ok {
			t.Errorf("ValidateNonRewindingDevice(%q) = %v", tt.path, err)
		}
	}
	if _, err := NewLinuxDrive(LinuxDriveConfig{ID: "d", Device: "/dev/st0"}); !errors.Is(err, ErrRewindingDevice) {
		t.Fatalf("NewLinuxDrive(/dev/st0): got %v", err)
	}
}

const mtxFixture = `  Storage Changer /dev/sg2:2 Drives, 9 Slots ( 1 Import/Export )
Data Transfer Element 0:Full (Storage Element 3 Loaded):VolumeTag = OCT003L6                        
Data Transfer Element 1:Empty
      Storage Element 1:Full :VolumeTag=OCT001L6                        
      Storage Element 2:Full 
      Storage Element 3:Empty
      Storage Element 4:Full :VolumeTag=CLNU00L1
      Storage Element 5:Full :VolumeTag=CCTV01L5                        :AlternateVolumeTag=XYZ
      Storage Element 6:Empty
      Storage Element 7:Full :VolumeTag = ODD123
      Storage Element 8:Empty
      Storage Element 9 IMPORT/EXPORT:Full :VolumeTag=OCT009L7
`

func TestParseMtxStatus(t *testing.T) {
	st, err := ParseMtxStatus(mtxFixture, "/dev/sg2", 99)
	if err != nil {
		t.Fatal(err)
	}
	wantDrives := []DriveElement{
		{Address: 0, Full: true, SourceSlot: 3, MediaInfo: ClassifyVolumeTag("OCT003L6", 99)},
		{Address: 1},
	}
	if st.Device != "/dev/sg2" || !slices.Equal(st.Drives, wantDrives) {
		t.Fatalf("drives = %+v", st.Drives)
	}
	wantSlots := []SlotStatus{
		{Address: 1, Full: true, MediaInfo: ClassifyVolumeTag("OCT001L6", 99)},
		{Address: 2, Full: true, Unsupported: true, Reason: ReasonUnlabeled},
		{Address: 3},
		{Address: 4, Full: true, VolumeTag: "CLNU00L1", MediaType: "CLN", Unsupported: true, Reason: ReasonCleaning},
		{Address: 5, Full: true, MediaInfo: ClassifyVolumeTag("CCTV01L5", 99)},
		{Address: 6},
		{Address: 7, Full: true, VolumeTag: "ODD123", CapacityBytes: 99},
		{Address: 8},
		{Address: 9, Full: true, ImportExport: true, MediaInfo: ClassifyVolumeTag("OCT009L7", 99)},
	}
	if !slices.Equal(st.Slots, wantSlots) {
		t.Fatalf("slots = %+v", st.Slots)
	}
}

func TestParseMtxStatusVariants(t *testing.T) {
	out := `Storage Changer /dev/sg5:3 Drives, 2 Slots ( 0 Import/Export )
Data Transfer Element 0:Full (Unknown Storage Element Loaded)
Data Transfer Element 1:Full (Storage Element 2 Loaded):VolumeTag=CLN002L1
Data Transfer Element 2:Full (Storage Element 1 Loaded):VolumeTag = TAP001L8
      Storage Element 1:Empty
      Storage Element 2:Empty:VolumeTag=
`
	st, err := ParseMtxStatus(out, "/dev/sg5", 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []DriveElement{
		{Address: 0, Full: true, Unsupported: true, Reason: ReasonUnlabeled},
		{Address: 1, Full: true, SourceSlot: 2, VolumeTag: "CLN002L1", MediaType: "CLN", Unsupported: true, Reason: ReasonCleaning},
		{Address: 2, Full: true, SourceSlot: 1, MediaInfo: ClassifyVolumeTag("TAP001L8", 1)},
	}
	if !slices.Equal(st.Drives, want) || len(st.Slots) != 2 || st.Slots[1].Full {
		t.Fatalf("got %+v", st)
	}
	if _, err := ParseMtxStatus("mtx: cannot open SCSI device\n", "/dev/sg5", 1); err == nil {
		t.Fatal("expected error for output without elements")
	}
}

// fakeTool writes an executable shell script that appends its arguments to a
// log file and prints statusOut for the "status" command.
func fakeTool(t *testing.T, statusOut string) (bin, logPath string) {
	t.Helper()
	dir := t.TempDir()
	bin, logPath = filepath.Join(dir, "tool"), filepath.Join(dir, "calls.log")
	fixture := filepath.Join(dir, "status.txt")
	if err := os.WriteFile(fixture, []byte(statusOut), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"$*\" >> '" + logPath + "'\nif [ \"$3\" = status ]; then cat '" + fixture + "'; fi\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, logPath
}

func readCalls(t *testing.T, logPath string) []string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestLinuxChanger(t *testing.T) {
	bin, logPath := fakeTool(t, mtxFixture)
	c, err := NewLinuxChanger(LinuxChangerConfig{MtxBinary: bin, Device: "/dev/sg2", DefaultCapacity: 1, CommandTimeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	st, err := c.Status(ctx)
	if err != nil || st.Device != "/dev/sg2" || len(st.Drives) != 2 || len(st.Slots) != 9 || st.Drives[0].VolumeTag != "OCT003L6" {
		t.Fatalf("status = %+v, %v", st, err)
	}
	if _, err := NewLinuxChanger(LinuxChangerConfig{}); err == nil {
		t.Fatal("empty changer device should fail")
	}
	tests := []struct {
		name string
		call func() error
		want error
	}{
		{"load unlabeled", func() error { return c.Load(ctx, 2, 1) }, ErrUnsupportedMedia},
		{"load cleaning", func() error { return c.Load(ctx, 4, 1) }, ErrUnsupportedMedia},
		{"load empty slot", func() error { return c.Load(ctx, 3, 1) }, ErrSlotEmpty},
		{"load into full drive", func() error { return c.Load(ctx, 1, 0) }, ErrDriveFull},
		{"load bad slot", func() error { return c.Load(ctx, 42, 1) }, ErrInvalidAddress},
		{"unload empty drive", func() error { return c.Unload(ctx, 0, 1) }, ErrDriveEmpty},
		{"unload into full slot", func() error { return c.Unload(ctx, 1, 0) }, ErrSlotFull},
		{"load ok", func() error { return c.Load(ctx, 5, 1) }, nil},
		{"unload to source", func() error { return c.Unload(ctx, 0, 0) }, nil},
	}
	for _, tt := range tests {
		if err := tt.call(); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, err, tt.want)
		}
	}
	var mutating []string
	for _, call := range readCalls(t, logPath) {
		if !strings.HasSuffix(call, " status") {
			mutating = append(mutating, call)
		}
	}
	want := []string{"-f /dev/sg2 load 5 1", "-f /dev/sg2 unload 3 0"}
	if !slices.Equal(mutating, want) {
		t.Fatalf("mtx calls = %q, want %q", mutating, want)
	}
}

func TestForwardFileCount(t *testing.T) {
	const boundary = gmtOnline | gmtEOF
	for _, tt := range []struct {
		name   string
		status mtStatus
		target int
		count  int
		ok     bool
	}{
		{"next file", mtStatus{3, 0, boundary}, 3, 0, true},
		{"skip gap", mtStatus{3, 0, boundary | gmtWrProt}, 7, 4, true},
		{"earlier file", mtStatus{3, 0, boundary}, 2, 0, false},
		{"scan from BOT", mtStatus{3, 0, boundary}, 0, 0, false},
		{"unknown file", mtStatus{-1, 0, boundary}, 5, 0, false},
		{"zero file", mtStatus{0, 0, boundary}, 5, 0, false},
		{"unknown block", mtStatus{3, -1, boundary}, 3, 0, false},
		{"partial read", mtStatus{3, 1, boundary}, 3, 0, false},
		{"offline", mtStatus{3, 0, gmtEOF}, 3, 0, false},
		{"missing EOF", mtStatus{3, 0, gmtOnline}, 3, 0, false},
		{"BOT", mtStatus{3, 0, boundary | gmtBOT}, 3, 0, false},
		{"EOD", mtStatus{3, 0, boundary | gmtEOD}, 3, 0, false},
		{"EOT", mtStatus{3, 0, boundary | gmtEOT}, 3, 0, false},
		{"door open", mtStatus{3, 0, boundary | gmtDrOpen}, 3, 0, false},
	} {
		if count, ok := tt.status.forwardFileCount(tt.target); count != tt.count || ok != tt.ok {
			t.Errorf("%s: got (%d, %t), want (%d, %t)", tt.name, count, ok, tt.count, tt.ok)
		}
	}
}

func TestLinuxDriveMtFallback(t *testing.T) {
	bin, logPath := fakeTool(t, "SCSI 2 tape drive:\nFile number=2, block number=0, partition=0.\nGeneral status bits on (81010000):\n EOF ONLINE IM_REP_EN\n")
	dev := filepath.Join(t.TempDir(), "nst0")
	if err := os.WriteFile(dev, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := NewLinuxDrive(LinuxDriveConfig{ID: "drive-0", ChangerAddress: 1, Device: dev, SupportedMedia: []string{"L6"}, MtBinary: bin})
	if err != nil {
		t.Fatal(err)
	}
	if d.ID() != "drive-0" || d.ChangerAddress() != 1 || d.Device() != dev || !slices.Equal(d.SupportedMedia(), []string{"L6"}) {
		t.Fatal("accessor mismatch")
	}
	ctx := t.Context()
	st, err := d.Status(ctx)
	if err != nil || !st.Online || !st.EOF || st.FileNumber != 2 || st.BOT {
		t.Fatalf("status = %+v, %v", st, err)
	}
	// A regular file rejects st ioctls with ENOTTY, so data streams through
	// the session descriptor while positioning falls back to mt.
	w, err := d.OpenWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	payload := testPayload(5000)
	if _, _, err := WriteFragment(ctx, w, bytes.NewReader(payload), sampleHeader(), 1024, nil); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(w.Close(), d.WriteEOF(ctx, 1), d.SetCompression(ctx, true), d.SeekFile(ctx, 2),
		d.ForwardSpaceFiles(ctx, 0), d.SpaceToEOD(ctx), d.Rewind(ctx)); err != nil {
		t.Fatal(err)
	}
	r, err := d.OpenRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, n, sum, err := ReadFragment(ctx, r, nil, 1024, nil)
	if err != nil || n != 5000 || sum != sha(payload) {
		t.Fatalf("read back n=%d err=%v", n, err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := d.SeekFile(canceled, 2); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled seek: got %v", err)
	}
	// MTIOCGET is unavailable on the open session. The old mt status from
	// before the write must not suppress an absolute seek to the same number.
	if err := errors.Join(d.SeekFile(ctx, 2), d.Offline(ctx), d.Close()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"-f " + dev + " status",
		"-f " + dev + " weof 1",
		"-f " + dev + " compression 1",
		"-f " + dev + " rewind",
		"-f " + dev + " fsf 2",
		"-f " + dev + " eod",
		"-f " + dev + " rewind",
		"-f " + dev + " rewind",
		"-f " + dev + " fsf 2",
		"-f " + dev + " offline",
	}
	if got := readCalls(t, logPath); !slices.Equal(got, want) {
		t.Fatalf("mt calls = %q, want %q", got, want)
	}
}

func TestParseMtStatus(t *testing.T) {
	got := parseMtStatus("File number=-1, block number=-1, partition=0.\nGeneral status bits on (45010000):\n BOT EOD WR_PROT ONLINE DR_OPEN EOT\n")
	want := DriveStatus{Online: true, BOT: true, EOD: true, EOT: true, WriteProtected: true, DoorOpen: true, FileNumber: -1, BlockNumber: -1}
	if *got != want {
		t.Fatalf("got %+v", got)
	}
	gs := mtStatus{fileNo: 4, blkNo: 9, gstat: gmtEOF | gmtOnline | gmtEOD}.driveStatus()
	if *gs != (DriveStatus{Online: true, EOF: true, EOD: true, FileNumber: 4, BlockNumber: 9}) {
		t.Fatalf("got %+v", gs)
	}
}

func newTestLibrary(t *testing.T, root string, capacity int64, tapes ...string) (*MockLibrary, Drive, Drive) {
	t.Helper()
	lib, err := NewMockLibrary(MockConfig{
		RootDir:           root,
		SlotCount:         8,
		TapeCapacityBytes: capacity,
		InitialTapes:      tapes,
		Drives: []MockDriveConfig{
			{ID: "drive-0", ChangerAddress: 0, Device: "mock-nst0", SupportedMedia: []string{"L6", "L5"}},
			{ID: "drive-1", ChangerAddress: 1, SupportedMedia: []string{"L5"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	drives := lib.Drives()
	return lib, drives[0], drives[1]
}

func TestNewMockLibraryValidation(t *testing.T) {
	tests := []struct {
		name string
		cfg  MockConfig
	}{
		{"no root", MockConfig{SlotCount: 1}},
		{"too many tapes", MockConfig{RootDir: t.TempDir(), SlotCount: 1, InitialTapes: []string{"A00001L6", "A00002L6"}}},
		{"duplicate tape", MockConfig{RootDir: t.TempDir(), SlotCount: 2, InitialTapes: []string{"A00001L6", "A00001L6"}}},
		{"unsafe tag", MockConfig{RootDir: t.TempDir(), SlotCount: 2, InitialTapes: []string{"../x"}}},
		{"duplicate drive", MockConfig{RootDir: t.TempDir(), SlotCount: 2, Drives: []MockDriveConfig{{ID: "a"}, {ID: "b"}}}},
	}
	for _, tt := range tests {
		if _, err := NewMockLibrary(tt.cfg); err == nil {
			t.Errorf("%s: expected error", tt.name)
		}
	}
}

func TestMockLoadUnload(t *testing.T) {
	root := t.TempDir()
	lib, d0, d1 := newTestLibrary(t, root, 1<<20, "OCT001L6", "CCTV01L5", "CLNU00L1", "", "OCT002L7")
	ctx := t.Context()
	if d0.Device() != "mock-nst0" || d1.Device() != "mock:drive-1" || d1.ID() != "drive-1" || d1.ChangerAddress() != 1 {
		t.Fatal("drive accessors mismatch")
	}
	st, err := lib.Status(ctx)
	if err != nil || len(st.Slots) != 8 || len(st.Drives) != 2 {
		t.Fatalf("status = %+v, %v", st, err)
	}
	if s := st.Slots[0]; s.MediaType != "L6" || s.CapacityBytes != 1<<20 || s.Unsupported {
		t.Fatalf("slot 1 = %+v", s)
	}
	if s := st.Slots[3]; !s.Full || s.Reason != ReasonUnlabeled {
		t.Fatalf("slot 4 = %+v", s)
	}
	tests := []struct {
		name string
		call func() error
		want error
	}{
		{"cleaning", func() error { return lib.Load(ctx, 3, 0) }, ErrUnsupportedMedia},
		{"unlabeled", func() error { return lib.Load(ctx, 4, 0) }, ErrUnsupportedMedia},
		{"incompatible L6 in L5 drive", func() error { return lib.Load(ctx, 1, 1) }, ErrIncompatibleMedia},
		{"incompatible L7", func() error { return lib.Load(ctx, 5, 0) }, ErrIncompatibleMedia},
		{"empty slot", func() error { return lib.Load(ctx, 6, 0) }, ErrSlotEmpty},
		{"bad drive", func() error { return lib.Load(ctx, 1, 7) }, ErrInvalidAddress},
		{"unload empty drive", func() error { return lib.Unload(ctx, 0, 0) }, ErrDriveEmpty},
		{"drive op without tape", func() error { return d0.Rewind(ctx) }, ErrDriveEmpty},
		{"load ok", func() error { return lib.Load(ctx, 1, 0) }, nil},
		{"drive full", func() error { return lib.Load(ctx, 2, 0) }, ErrDriveFull},
		{"load L5 ok", func() error { return lib.Load(ctx, 2, 1) }, nil},
		{"unload into full slot", func() error { return lib.Unload(ctx, 3, 1) }, ErrSlotFull},
		{"unload to other slot", func() error { return lib.Unload(ctx, 6, 1) }, nil},
	}
	for _, tt := range tests {
		if err := tt.call(); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, err, tt.want)
		}
	}
	if ds, err := d1.Status(ctx); err != nil || ds.Online {
		t.Fatalf("empty drive status = %+v, %v", ds, err)
	}
	if ds, err := d0.Status(ctx); err != nil || !ds.Online || !ds.BOT || !ds.EOD {
		t.Fatalf("loaded blank drive status = %+v, %v", ds, err)
	}

	// State persists across restarts.
	lib2, _, _ := newTestLibrary(t, root, 1<<20, "IGNORED1L6")
	st2, err := lib2.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if d := st2.Drives[0]; !d.Full || d.VolumeTag != "OCT001L6" || d.SourceSlot != 1 {
		t.Fatalf("drive 0 after restart = %+v", d)
	}
	if s := st2.Slots[5]; s.VolumeTag != "CCTV01L5" || st2.Slots[1].Full {
		t.Fatalf("slots after restart = %+v", st2.Slots)
	}
	if err := lib2.Unload(ctx, 0, 0); err != nil {
		t.Fatal(err)
	}
	if st2, _ = lib2.Status(ctx); st2.Slots[0].VolumeTag != "OCT001L6" {
		t.Fatalf("unload to source slot failed: %+v", st2.Slots[0])
	}
}

// writeFile writes one fragment as a tape file at the drive's position.
func writeFile(t *testing.T, d Drive, payload []byte, bs int) (int64, error) {
	t.Helper()
	ctx := t.Context()
	w, err := d.OpenWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n, _, werr := WriteFragment(ctx, w, bytes.NewReader(payload), sampleHeader(), bs, nil)
	if err := errors.Join(w.Close(), d.WriteEOF(ctx, 1)); err != nil {
		t.Fatal(err)
	}
	return n, werr
}

func TestMockMultiTapeSpanning(t *testing.T) {
	const bs = 16 * 1024
	// Each 64 KiB cartridge holds the header plus three 16 KiB blocks.
	lib, d0, _ := newTestLibrary(t, t.TempDir(), 64*1024, "OCT001L6", "OCT002L6", "OCT003L6")
	ctx := t.Context()
	payload := testPayload(120_000)
	type frag struct {
		slot   int
		offset int64
		size   int64
		sum    string
	}
	var frags []frag
	for offset := int64(0); offset < int64(len(payload)); {
		slot := len(frags) + 1
		if err := errors.Join(lib.Load(ctx, slot, 0), d0.Rewind(ctx), d0.SetCompression(ctx, true)); err != nil {
			t.Fatal(err)
		}
		w, err := d0.OpenWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		hdr := sampleHeader()
		hdr.FragmentIndex, hdr.FragmentOffset, hdr.TapeFileNumber = len(frags), offset, 0
		n, sum, werr := WriteFragment(ctx, w, bytes.NewReader(payload[offset:]), hdr, bs, nil)
		if werr != nil && !errors.Is(werr, ErrTapeFull) {
			t.Fatal(werr)
		}
		if err := errors.Join(w.Close(), d0.WriteEOF(ctx, 1), d0.Offline(ctx), lib.Unload(ctx, 0, 0)); err != nil {
			t.Fatal(err)
		}
		frags = append(frags, frag{slot, offset, n, sum})
		offset += n
	}
	if len(frags) != 3 || frags[0].size != 3*bs || frags[2].size != 120_000-6*bs {
		t.Fatalf("fragments = %+v", frags)
	}

	var restored bytes.Buffer
	for i, f := range frags {
		if err := errors.Join(lib.Load(ctx, f.slot, 0), d0.SeekFile(ctx, 0)); err != nil {
			t.Fatal(err)
		}
		r, err := d0.OpenRead(ctx)
		if err != nil {
			t.Fatal(err)
		}
		hdr, n, sum, err := ReadFragment(ctx, r, &restored, bs, nil)
		if err != nil || hdr.FragmentIndex != i || hdr.FragmentOffset != f.offset || n != f.size || sum != f.sum {
			t.Fatalf("fragment %d: hdr=%+v n=%d err=%v", i, hdr, n, err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		// Next read hits end of data.
		r, err = d0.OpenRead(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := ReadFragment(ctx, r, nil, bs, nil); !errors.Is(err, ErrEndOfData) {
			t.Fatalf("fragment %d: expected ErrEndOfData, got %v", i, err)
		}
		if err := errors.Join(r.Close(), d0.Offline(ctx), lib.Unload(ctx, 0, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(restored.Bytes(), payload) {
		t.Fatal("restored payload mismatch")
	}
}

func TestMockScanAndPositioning(t *testing.T) {
	lib, d0, _ := newTestLibrary(t, t.TempDir(), 0, "OCT001L6")
	ctx := t.Context()
	if err := lib.Load(ctx, 1, 0); err != nil {
		t.Fatal(err)
	}
	sizes := []int{10, 0, 3000}
	for _, n := range sizes {
		if _, err := writeFile(t, d0, testPayload(n), 1024); err != nil {
			t.Fatal(err)
		}
	}
	// An empty tape file (bare filemark) followed by one more fragment.
	if err := d0.WriteEOF(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := writeFile(t, d0, testPayload(7), 1024); err != nil {
		t.Fatal(err)
	}
	if ds, _ := d0.Status(ctx); !ds.EOD || ds.FileNumber != 5 {
		t.Fatalf("status after writes = %+v", ds)
	}

	// scan_tape: rewind and read until end of data.
	if err := d0.Rewind(ctx); err != nil {
		t.Fatal(err)
	}
	var got []string
	for {
		r, err := d0.OpenRead(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, n, _, err := ReadFragment(ctx, r, nil, 1024, nil)
		if cerr := r.Close(); cerr != nil {
			t.Fatal(cerr)
		}
		if errors.Is(err, ErrEndOfData) {
			break
		}
		switch {
		case errors.Is(err, ErrEmptyFile):
			// Reading the bare filemark already advanced to the next file.
			got = append(got, "empty")
		case err != nil:
			t.Fatal(err)
		default:
			got = append(got, strings.Repeat("x", int(n%5)))
		}
	}
	if want := []string{"", "", "", "empty", "xx"}; !slices.Equal(got, want) {
		t.Fatalf("scan = %q, want %q", got, want)
	}

	if err := d0.SeekFile(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if ds, _ := d0.Status(ctx); ds.FileNumber != 2 || ds.BOT || ds.EOD {
		t.Fatalf("after seek = %+v", ds)
	}
	if err := d0.ForwardSpaceFiles(ctx, 10); !errors.Is(err, syscall.EIO) {
		t.Fatalf("fsf past EOD: got %v", err)
	}
	if err := d0.SeekFile(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if err := d0.SpaceToEOD(ctx); err != nil {
		t.Fatal(err)
	}
	if ds, _ := d0.Status(ctx); ds.FileNumber != 5 || !ds.EOD {
		t.Fatalf("after eod = %+v", ds)
	}
	if err := d0.ForwardSpaceFiles(ctx, -1); err == nil {
		t.Fatal("negative fsf should fail")
	}
}

func TestMockRejectedHeaderLeavesNoFile(t *testing.T) {
	lib, d, _ := newTestLibrary(t, t.TempDir(), HeaderSize-1, "OCT001L6")
	ctx := t.Context()
	if err := lib.Load(ctx, 1, 0); err != nil {
		t.Fatal(err)
	}
	w, err := d.OpenWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _, writeErr := WriteFragment(ctx, w, strings.NewReader("payload"), sampleHeader(), 0, nil)
	if err := w.Close(); err != nil || !errors.Is(writeErr, ErrTapeFull) {
		t.Fatalf("write = %v, close = %v", writeErr, err)
	}
	if st, err := d.Status(ctx); err != nil || !st.BOT || !st.EOD || st.FileNumber != 0 {
		t.Fatalf("after rejected header: status=%+v err=%v", st, err)
	}
	// An explicit filemark must still create exactly one empty tape file.
	if err := errors.Join(d.WriteEOF(ctx, 1), d.Rewind(ctx)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []error{ErrEmptyFile, ErrEndOfData} {
		r, err := d.OpenRead(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, readErr := ReadHeader(r)
		if err := r.Close(); err != nil || !errors.Is(readErr, want) {
			t.Fatalf("read = %v, close = %v, want %v", readErr, err, want)
		}
	}
}

func TestMockBOTOverwriteReusesCapacity(t *testing.T) {
	const bs = 4096
	root := t.TempDir()
	lib, d0, _ := newTestLibrary(t, root, 8*bs, "OCT001L6")
	ctx := t.Context()
	if err := lib.Load(ctx, 1, 0); err != nil {
		t.Fatal(err)
	}
	// Fill the cartridge: two 3-block files (header + 2 payload blocks each),
	// then a third file that only gets its header and one block.
	for range 2 {
		if _, err := writeFile(t, d0, testPayload(2*bs), bs); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := writeFile(t, d0, testPayload(4*bs), bs); !errors.Is(err, ErrTapeFull) || n != bs {
		t.Fatalf("third file: n=%d err=%v", n, err)
	}
	if n, err := writeFile(t, d0, testPayload(bs), bs); !errors.Is(err, ErrTapeFull) || n != 0 {
		t.Fatalf("full tape: n=%d err=%v", n, err)
	}
	tapeDir := filepath.Join(root, "tapes", "OCT001L6")
	if got := countTapeFiles(tapeDir); got != 4 {
		t.Fatalf("tape files = %d", got)
	}

	// Rewinding to BOT and writing invalidates all later files without an
	// explicit erase, so the full capacity is available again.
	if err := d0.Rewind(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := writeFile(t, d0, testPayload(7*bs), bs); err != nil || n != 7*bs {
		t.Fatalf("overwrite from BOT: n=%d err=%v", n, err)
	}
	if got := countTapeFiles(tapeDir); got != 1 {
		t.Fatalf("tape files after BOT overwrite = %d", got)
	}

	// Appending in the middle truncates everything after the position.
	if err := d0.Rewind(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := writeFile(t, d0, testPayload(bs), bs); err != nil {
		t.Fatal(err)
	}
	if err := d0.SeekFile(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := writeFile(t, d0, testPayload(10), bs); err != nil {
		t.Fatal(err)
	}
	if err := d0.SeekFile(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := d0.WriteEOF(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if got := countTapeFiles(tapeDir); got != 2 {
		t.Fatalf("tape files after filemarks at BOT = %d", got)
	}
}

func TestMockMissingAndReturnedCartridge(t *testing.T) {
	root := t.TempDir()
	lib, d0, _ := newTestLibrary(t, root, 0, "OCT001L6", "OCT002L6")
	ctx := t.Context()
	payload := testPayload(500)
	if err := lib.Load(ctx, 1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := writeFile(t, d0, payload, 1024); err != nil {
		t.Fatal(err)
	}
	if err := lib.RemoveCartridge("OCT001L6"); !errors.Is(err, ErrDriveFull) {
		t.Fatalf("remove loaded cartridge: got %v", err)
	}
	if err := errors.Join(d0.Offline(ctx), lib.Unload(ctx, 0, 0), lib.RemoveCartridge("OCT001L6")); err != nil {
		t.Fatal(err)
	}
	if err := lib.RemoveCartridge("OCT001L6"); err == nil {
		t.Fatal("removing a missing cartridge should fail")
	}
	st, _ := lib.Status(ctx)
	for _, s := range st.Slots {
		if s.VolumeTag == "OCT001L6" {
			t.Fatalf("missing cartridge still reported in slot %d", s.Address)
		}
	}
	if err := lib.Load(ctx, 1, 0); !errors.Is(err, ErrSlotEmpty) {
		t.Fatalf("load missing cartridge: got %v", err)
	}

	tests := []struct {
		name string
		slot int
		tag  string
		want error
	}{
		{"occupied slot", 2, "OCT001L6", ErrSlotFull},
		{"bad slot", 99, "OCT001L6", ErrInvalidAddress},
	}
	for _, tt := range tests {
		if err := lib.InsertCartridge(tt.slot, tt.tag); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, err, tt.want)
		}
	}
	if err := lib.InsertCartridge(3, "OCT002L6"); err == nil {
		t.Fatal("duplicate insert should fail")
	}
	if err := lib.InsertCartridge(3, "a/b"); err == nil {
		t.Fatal("unsafe tag should fail")
	}
	if err := lib.InsertCartridge(5, " OCT001L6 "); err != nil {
		t.Fatal(err)
	}
	if err := lib.InsertCartridge(6, ""); err != nil {
		t.Fatal(err)
	}

	// The returned cartridge keeps its data and survives a restart.
	lib2, d0b, _ := newTestLibrary(t, root, 0)
	if err := errors.Join(lib2.Load(ctx, 5, 0), d0b.SeekFile(ctx, 0)); err != nil {
		t.Fatal(err)
	}
	r, err := d0b.OpenRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, n, sum, err := ReadFragment(ctx, r, nil, 1024, nil); err != nil || n != 500 || sum != sha(payload) {
		t.Fatalf("returned cartridge read: n=%d err=%v", n, err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := lib2.Load(ctx, 6, 1); !errors.Is(err, ErrUnsupportedMedia) {
		t.Fatalf("inserted unlabeled load: got %v", err)
	}
}

func TestProbeWriteStats(t *testing.T) {
	// Real 80-byte response from IBM ULT3580-HH6 (LTO-6):
	// 0x0006 = 0x51 (81 MB), 0x0007 = -78364 => 80,921,636 host bytes
	// 0x0008 = 0x31 (49 MB), 0x0009 = -68324 => 48,931,676 medium bytes
	raw := []byte{
		0x32, 0x00, 0x00, 0x4c,
		0x00, 0x00, 0x40, 0x02, 0x00, 0x00,
		0x00, 0x01, 0x40, 0x02, 0x00, 0xa5,
		0x00, 0x02, 0x40, 0x04, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x03, 0x40, 0x04, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x04, 0x40, 0x04, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x05, 0x40, 0x04, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x06, 0x40, 0x04, 0x00, 0x00, 0x00, 0x51,
		0x00, 0x07, 0x40, 0x04, 0xff, 0xfe, 0xcd, 0xe4,
		0x00, 0x08, 0x40, 0x04, 0x00, 0x00, 0x00, 0x31,
		0x00, 0x09, 0x40, 0x04, 0xff, 0xfe, 0xf5, 0x1c,
	}
	standard := bytes.Clone(raw)
	standard[0] = 0x1b
	sequential := []byte{
		0x0c, 0, 0, 29,
		0x00, 0x01, 0x40, 8, 0, 0, 0, 1, 0, 0, 0, 5,
		0x80, 0x02, 0x40, 1, 0, // unrelated vendor parameter
		0x00, 0x00, 0x40, 8, 0, 0, 0, 2, 0, 0, 0, 9,
	}
	for _, tc := range []struct {
		name         string
		pages        map[byte][]byte
		probes       []byte
		host, medium int64
	}{
		{"exact bytes", map[byte][]byte{0x0c: sequential, 0x1b: standard}, []byte{0x0c}, 2<<32 + 9, 1<<32 + 5},
		{"standard", map[byte][]byte{0x1b: standard, 0x32: raw}, []byte{0x0c, 0x1b}, 80921636, 48931676},
		{"legacy", map[byte][]byte{0x0c: {0x0c, 0, 0, 0}, 0x32: raw}, []byte{0x0c, 0x1b, 0x32}, 80921636, 48931676},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var probes []byte
			st, err := probeWriteStats(t.Context(), func(page byte) ([]byte, error) {
				probes = append(probes, page)
				if raw, ok := tc.pages[page]; ok {
					return raw, nil
				}
				return nil, syscall.EIO
			})
			want := WriteStats{Supported: true, LogPage: tc.probes[len(tc.probes)-1], BytesFromHost: tc.host, BytesToMedium: tc.medium}
			if err != nil || st != want || !slices.Equal(probes, tc.probes) {
				t.Fatalf("got %+v, probes %x, error %v; want %+v, probes %x", st, probes, err, want, tc.probes)
			}
		})
	}

	missingResidual := bytes.Clone(raw[:len(raw)-8])
	missingResidual[3] -= 8
	overflow := bytes.Clone(sequential)
	overflow[8] = 0xff
	for _, invalid := range [][]byte{nil, raw[:len(raw)-1], missingResidual, overflow, {0x0c, 0, 0, 2, 0, 0}} {
		st, err := probeWriteStats(t.Context(), func(byte) ([]byte, error) { return invalid, nil })
		if err == nil || st.Supported || !strings.Contains(err.Error(), "0x32") {
			t.Fatalf("invalid page %x: got %+v, error %v", invalid, st, err)
		}
	}
}

// A variable-block drive returns one record per read. A small buffer
// leaves the record in place so the reader can retry with a larger one.
type tapeRecords [][]byte

func (r *tapeRecords) Read(p []byte) (int, error) {
	if len(*r) == 0 {
		return 0, io.EOF
	}
	block := (*r)[0]
	if len(p) < len(block) {
		return 0, syscall.ENOMEM
	}
	*r = (*r)[1:]
	return copy(p, block), nil
}

func (r *tapeRecords) Write(p []byte) (int, error) {
	*r = append(*r, bytes.Clone(p))
	return len(p), nil
}

func TestFragmentBlockSizeCompatibility(t *testing.T) {
	const legacy = 256 << 10
	payload := testPayload(4*legacy + 17)
	for _, tt := range []struct {
		name        string
		write, read int
		want        []int
	}{
		{"old tape with new defaults", legacy, 0, []int{4096, legacy, legacy, legacy, legacy, 17}},
		{"default writes with smaller read buffer", 0, legacy, []int{4096, 512 << 10, 512 << 10, 17}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var records tapeRecords
			hdr := sampleHeader()
			hdr.TotalFileSize = int64(len(payload))
			hdr.FileSHA256 = sha(payload)
			if _, _, err := WriteFragment(t.Context(), &records, bytes.NewReader(payload), hdr, tt.write, nil); err != nil {
				t.Fatal(err)
			}
			var sizes []int
			for _, record := range records {
				sizes = append(sizes, len(record))
			}
			if !slices.Equal(sizes, tt.want) {
				t.Fatalf("record sizes = %v, want %v", sizes, tt.want)
			}
			var dst bytes.Buffer
			got, n, digest, err := ReadFragment(t.Context(), &records, &dst, tt.read, nil)
			if err != nil || n != hdr.TotalFileSize || got.FileSHA256 != hdr.FileSHA256 || digest != hdr.FileSHA256 || !bytes.Equal(dst.Bytes(), payload) {
				t.Fatalf("read n=%d, digest=%s, err=%v", n, digest, err)
			}
		})
	}
}

func TestReadFragmentGrowsBufferOnENOMEM(t *testing.T) {
	hdrBlock, err := EncodeHeader(sampleHeader())
	if err != nil {
		t.Fatal(err)
	}
	payload := testPayload(12_000)
	src := tapeRecords{hdrBlock, payload}
	var dst bytes.Buffer
	_, n, sum, err := ReadFragment(t.Context(), &src, &dst, 1024, nil)
	if err != nil || n != int64(len(payload)) || sum != sha(payload) || !bytes.Equal(dst.Bytes(), payload) {
		t.Fatalf("ReadFragment ENOMEM growth: n=%d err=%v", n, err)
	}
}

func TestLinuxDriveReopensRDWRForOpenWrite(t *testing.T) {
	dev := filepath.Join(t.TempDir(), "nst0")
	if err := os.WriteFile(dev, []byte("existing"), 0o400); err != nil {
		t.Fatal(err)
	}
	d, err := NewLinuxDrive(LinuxDriveConfig{ID: "d0", Device: dev})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	// First OpenRead falls back to O_RDONLY on read-only file.
	r, err := d.OpenRead(t.Context())
	if err != nil {
		t.Fatalf("OpenRead: %v", err)
	}
	_ = r.Close()
	if !d.readOnly {
		t.Fatal("expected cached session to be readOnly")
	}
	// Make device writable again; OpenWrite must reopen O_RDWR instead of reusing O_RDONLY.
	if err := os.Chmod(dev, 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := d.OpenWrite(t.Context())
	if err != nil {
		t.Fatalf("OpenWrite after chmod: %v", err)
	}
	if _, err := w.Write([]byte("ok")); err != nil {
		t.Fatalf("Write after reopen: %v", err)
	}
	_ = w.Close()
	if d.readOnly {
		t.Fatal("expected readOnly=false after OpenWrite")
	}
}

func TestMockDriveCompressedCapacityAlignedWithWriteStats(t *testing.T) {
	const capBytes = 32 * 1024
	lib, d0, _ := newTestLibrary(t, t.TempDir(), capBytes, "OCT001L6")
	ctx := t.Context()
	if err := errors.Join(lib.Load(ctx, 1, 0), d0.SetCompression(ctx, true)); err != nil {
		t.Fatal(err)
	}
	// 128 KiB of zeros (4x raw tape capacity) should fit on a 32 KiB compressed mock tape.
	payload := make([]byte, 128*1024)
	n, err := writeFile(t, d0, payload, 16*1024)
	if err != nil || n != int64(len(payload)) {
		t.Fatalf("compressed write n=%d err=%v, want full %d bytes without ENOSPC", n, err, len(payload))
	}
	ws, err := d0.(*MockDrive).WriteStats(ctx)
	if err != nil || !ws.Supported || ws.BytesToMedium >= capBytes {
		t.Fatalf("WriteStats = %+v, err=%v", ws, err)
	}
}

func TestClassifyTransientToolErrors(t *testing.T) {
	tests := []struct {
		name          string
		stderr        string
		wantTransient bool
		wantUnitAttn  bool
	}{
		{"not ready becoming ready", "mtx: Request Sense: Sense Key=Not Ready\nAdditional Sense Code = 04\nLogical unit is in process of becoming ready", true, false},
		{"manual intervention", "mtx: Request Sense: Sense Key=Not Ready: Manual intervention required", true, false},
		{"door open", "mtx: medium changer door open", true, false},
		{"magazine missing", "mtx: Medium magazine not accessible", true, false},
		{"unit attention", "mtx: Request Sense: Sense Key=Unit Attention\nNot ready to ready change, medium may have changed", true, true},
		{"ie accessed", "Import or export element accessed", true, true},
		{"resource busy", "cannot open SCSI device '/dev/sg2' - Device or resource busy", true, false},
		{"reservation conflict", "SCSI status: Reservation Conflict", true, false},
		{"transport full", "Transport Element 0 is Full", true, false},
		{"illegal request", "mtx: Request Sense: Sense Key=Illegal Request\nSource Element Address 1 is Empty", false, false},
		{"missing device", "cannot open SCSI device '/dev/sg9' - No such file or directory", false, false},
		{"permission denied", "cannot open SCSI device '/dev/sg2' - Permission denied", false, false},
		{"hardware error", "mtx: Request Sense: Sense Key=Hardware Error", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isTransientToolStderr(tt.stderr); got != tt.wantTransient {
				t.Fatalf("isTransientToolStderr(%q) = %v, want %v", tt.stderr, got, tt.wantTransient)
			}
			if got := isUnitAttentionStderr(tt.stderr); got != tt.wantUnitAttn {
				t.Fatalf("isUnitAttentionStderr(%q) = %v, want %v", tt.stderr, got, tt.wantUnitAttn)
			}
		})
	}
}

func TestLinuxChangerUnitAttentionRetryAndBusyError(t *testing.T) {
	dir := t.TempDir()
	counterFile := filepath.Join(dir, "count")
	modeFile := filepath.Join(dir, "mode")
	script := filepath.Join(dir, "fake-mtx")
	body := `#!/bin/sh
mode=$(cat "` + modeFile + `")
count=0
if [ -f "` + counterFile + `" ]; then
  count=$(cat "` + counterFile + `")
fi
count=$((count + 1))
echo "$count" > "` + counterFile + `"
if [ "$mode" = "ua-once" ] && [ "$count" -eq 1 ]; then
  echo "mtx: Request Sense: Sense Key=Unit Attention" >&2
  exit 1
fi
if [ "$mode" = "not-ready" ]; then
  echo "mtx: Request Sense: Sense Key=Not Ready (Manual intervention required)" >&2
  exit 1
fi
if [ "$mode" = "illegal" ]; then
  echo "mtx: Request Sense: Sense Key=Illegal Request" >&2
  exit 1
fi
cat <<'EOF'
  Storage Changer /dev/sg2:1 Drives, 2 Slots ( 0 Import/Export )
Data Transfer Element 0:Empty
      Storage Element 1:Full :VolumeTag=OCT001L6
      Storage Element 2:Empty
EOF
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	ch, err := NewLinuxChanger(LinuxChangerConfig{MtxBinary: script, Device: "/dev/sg2", DefaultCapacity: 1024})
	if err != nil {
		t.Fatal(err)
	}

	// 1. One-shot Unit Attention clears on immediate retry and succeeds.
	if err := os.WriteFile(modeFile, []byte("ua-once"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := ch.Status(t.Context())
	if err != nil {
		t.Fatalf("Status with one-shot UA failed: %v", err)
	}
	if s := st.Slot(1); s == nil || s.VolumeTag != "OCT001L6" {
		t.Fatalf("slot 1 = %+v, want OCT001L6", s)
	}

	// 2. Persistent Not Ready wraps ErrDeviceBusy.
	if err := os.WriteFile(modeFile, []byte("not-ready"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ch.Status(t.Context()); !errors.Is(err, ErrDeviceBusy) {
		t.Fatalf("Not Ready error = %v, want ErrDeviceBusy", err)
	}

	// 3. Permanent Illegal Request does not wrap ErrDeviceBusy.
	if err := os.WriteFile(modeFile, []byte("illegal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ch.Status(t.Context()); err == nil || errors.Is(err, ErrDeviceBusy) {
		t.Fatalf("Illegal Request error = %v, want non-busy error", err)
	}
}

func TestLinuxDriveWriteEOFRequiresWritableSessionAndBoundsCount(t *testing.T) {
	bin, logPath := fakeTool(t, "")
	dev := filepath.Join(t.TempDir(), "nst0")
	if err := os.WriteFile(dev, []byte("ro"), 0o400); err != nil {
		t.Fatal(err)
	}
	d, err := NewLinuxDrive(LinuxDriveConfig{ID: "d0", Device: dev, MtBinary: bin})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()

	ctx := t.Context()
	r, err := d.OpenRead(ctx)
	if err != nil {
		t.Fatalf("OpenRead: %v", err)
	}
	_ = r.Close()
	if !d.readOnly {
		t.Fatal("expected read-only session after OpenRead on 0400 file")
	}
	// WriteEOF must not fall back to or reuse the read-only session descriptor.
	if err := d.WriteEOF(ctx, 1); err == nil {
		t.Fatal("expected WriteEOF on read-only device to fail")
	}
	if err := os.Chmod(dev, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.WriteEOF(ctx, 1); err != nil {
		t.Fatalf("WriteEOF after chmod 0600: %v", err)
	}
	if got := readCalls(t, logPath); !slices.Equal(got, []string{"-f " + dev + " weof 1"}) {
		t.Fatalf("mt calls = %q", got)
	}
	if strconv.IntSize > 32 {
		big := int64(math.MaxInt32) + 1
		if err := d.ForwardSpaceFiles(ctx, int(big)); err == nil || !strings.Contains(err.Error(), "exceeds int32") {
			t.Fatalf("ForwardSpaceFiles(>MaxInt32) err = %v", err)
		}
	}
}

func TestDecodeLogSenseTransfer(t *testing.T) {
	buf := make([]byte, 4096)
	copy(buf, []byte{0x0c, 0x00, 0x00, 0x04, 1, 2, 3, 4})

	out, err := decodeLogSenseTransfer(buf, 4096-8, 0, 0, 0, 0, nil)
	if err != nil || len(out) != 8 {
		t.Fatalf("valid transfer = len:%d err:%v", len(out), err)
	}
	for _, badResid := range []int32{-1, math.MinInt32, 4093, 5000} {
		if _, err := decodeLogSenseTransfer(buf, badResid, 0, 0, 0, 0, nil); err == nil {
			t.Fatalf("resid %d should fail", badResid)
		}
	}

	fixedSense := make([]byte, 18)
	fixedSense[0] = 0x70
	fixedSense[2] = 0x05  // Illegal Request
	fixedSense[12] = 0x24 // Invalid field in CDB
	fixedSense[13] = 0x00
	_, err = decodeLogSenseTransfer(buf, 0, 2, 0, 8, 18, fixedSense)
	if err == nil || !strings.Contains(err.Error(), "sense_key=0x5 asc=0x24 ascq=0x00") {
		t.Fatalf("fixed sense err = %v", err)
	}

	descSense := []byte{0x72, 0x02, 0x3a, 0x00, 0xaa, 0xbb}
	_, err = decodeLogSenseTransfer(buf, 0, 2, 0, 0, 4, descSense)
	if err == nil || !strings.Contains(err.Error(), "sense_key=0x2 asc=0x3a ascq=0x00 sense=72023a00") {
		t.Fatalf("descriptor sense err = %v", err)
	}

	_, err = decodeLogSenseTransfer(buf, 0, 2, 1, 0, 0, fixedSense)
	if err == nil || strings.Contains(err.Error(), "sense") {
		t.Fatalf("empty sense err = %v", err)
	}
}

func TestWriteJSONFileConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for i := range 16 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if err := WriteJSONFile(path, map[string]int{"n": n}, 0o640); err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent WriteJSONFile: %v", err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("stat = %v mode = %o", err, fi.Mode().Perm())
	}
}
