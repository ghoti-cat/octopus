package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingDriveSGStopsStartupBeforeCatalog(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "catalog.db")
	device := filepath.Join(dir, "example-nst")
	path := filepath.Join(dir, "octopus.toml")
	cfg := fmt.Sprintf(`
[storage]
database_path = %q
staging_dir = %q
[hardware]
driver = "linux"
changer_device = "/dev/sg2"
[[hardware.drives]]
id = "unused"
device = "/dev/nst1"
enabled = false
[[hardware.drives]]
id = "data-drive"
device = %q
enabled = true
`, db, dir, device)
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	err := run(t.Context(), nil, path)
	if err == nil || !strings.Contains(err.Error(), "data-drive") || !strings.Contains(err.Error(), device) ||
		!strings.Contains(err.Error(), "paired SCSI generic device") {
		t.Fatalf("startup error = %v", err)
	}
	if _, err := os.Stat(db); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected no catalog, stat returned %v", err)
	}
}
