//go:build linux

package tape

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenPairedSG(t *testing.T) {
	sys, dev := t.TempDir(), t.TempDir()
	if f, err := openPairedSG(sys, dev); err == nil {
		_ = f.Close()
		t.Fatal("accepted a drive without a generic device")
	}
	if err := os.Mkdir(filepath.Join(sys, "sg1"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Use /dev/null as a stand-in for a read-only generic character device.
	if err := os.WriteFile(filepath.Join(sys, "sg1", "dev"), []byte("1:3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(dev, "sg1")
	if _, err := openPairedSG(sys, dev); !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), node) {
		t.Fatalf("missing node error = %v", err)
	}
	if err := os.Symlink("/dev/zero", node); err != nil {
		t.Fatal(err)
	}
	if _, err := openPairedSG(sys, dev); err == nil || !strings.Contains(err.Error(), "expected 1:3") {
		t.Fatalf("mismatched generic device error = %v", err)
	}
	if err := os.Remove(node); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/null", node); err != nil {
		t.Fatal(err)
	}
	f, err := openPairedSG(sys, dev)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
