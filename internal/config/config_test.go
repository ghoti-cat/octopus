package config

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadExampleConfigs(t *testing.T) {
	t.Setenv(EnvBootstrapAPIKey, "")
	tests := []struct {
		file       string
		driver     string
		drives     int
		bootstrap  string
		listenAddr string
	}{
		{"octopus.example.toml", DriverLinux, 1, "", "0.0.0.0:8080"},
		{"octopus.dev.toml", DriverMock, 2, "oct_dev_admin_key", "127.0.0.1:8080"},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			cfg, err := Load(filepath.Join("..", "..", "configs", tt.file))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Hardware.Driver != tt.driver {
				t.Errorf("driver = %q, want %q", cfg.Hardware.Driver, tt.driver)
			}
			if got := len(cfg.Hardware.EnabledDrives()); got != tt.drives {
				t.Errorf("enabled drives = %d, want %d", got, tt.drives)
			}
			if cfg.Auth.BootstrapAPIKey != tt.bootstrap {
				t.Errorf("bootstrap = %q, want %q", cfg.Auth.BootstrapAPIKey, tt.bootstrap)
			}
			if cfg.Server.ListenAddr != tt.listenAddr {
				t.Errorf("listen = %q, want %q", cfg.Server.ListenAddr, tt.listenAddr)
			}
			if cfg.Hardware.BlockSizeBytes != 512<<10 {
				t.Errorf("block size = %d", cfg.Hardware.BlockSizeBytes)
			}
			if cfg.Storage.RestoreRetention() != 60*time.Minute {
				t.Errorf("retention = %v", cfg.Storage.RestoreRetention())
			}
		})
	}
}

func TestParseDefaultsAndEnvOverride(t *testing.T) {
	t.Setenv(EnvBootstrapAPIKey, "oct_env_key")
	cfg, err := Parse([]byte(`
[hardware]
driver = "mock"

[[hardware.drives]]
id = "d0"
device = "mock-nst0"

[[hardware.drives]]
id = "d1"
changer_address = 1
device = "mock-nst1"
enabled = false
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Auth.BootstrapAPIKey != "oct_env_key" {
		t.Errorf("bootstrap = %q", cfg.Auth.BootstrapAPIKey)
	}
	if !cfg.Hardware.Drives[0].Enabled || cfg.Hardware.Drives[1].Enabled {
		t.Errorf("enabled flags = %v, %v", cfg.Hardware.Drives[0].Enabled, cfg.Hardware.Drives[1].Enabled)
	}
	if cfg.Hardware.BlockSizeBytes != 512<<10 {
		t.Errorf("default block size = %d", cfg.Hardware.BlockSizeBytes)
	}
	if cfg.Hardware.CommandTimeout() != 600*time.Second {
		t.Errorf("timeout = %v", cfg.Hardware.CommandTimeout())
	}
	if cfg.Storage.DatabasePath == "" || cfg.Hardware.Mock.SlotCount != 8 {
		t.Errorf("defaults not applied: %+v", cfg)
	}
	if cfg.Storage.MultipartRetention() != 72*time.Hour {
		t.Errorf("multipart retention = %v, want 72h", cfg.Storage.MultipartRetention())
	}
}

func TestExplicitBlockSize(t *testing.T) {
	cfg, err := Parse([]byte(`[hardware]
driver = "mock"
block_size_bytes = 262144
[[hardware.drives]]
id = "d0"
device = "mock-nst0"`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Hardware.BlockSizeBytes != 256<<10 {
		t.Fatalf("configured block size = %d", cfg.Hardware.BlockSizeBytes)
	}
}

func TestValidateFailures(t *testing.T) {
	t.Setenv(EnvBootstrapAPIKey, "")
	tests := []struct {
		name string
		toml string
		want string
	}{
		{"bad driver", `[hardware]
driver = "scsi"`, "hardware.driver"},
		{"empty db", `[storage]
database_path = ""`, "database_path"},
		{"empty staging", `[storage]
staging_dir = ""`, "staging_dir"},
		{"bad multipart retention", `[storage]
multipart_retention_hours = 0`, "multipart_retention_hours"},
		{"small block", `[hardware]
changer_device = "/dev/sg2"
block_size_bytes = 512`, "block_size_bytes"},
		{"oversized block", `[hardware]
driver = "mock"
block_size_bytes = 33554432
[[hardware.drives]]
id = "d0"
device = "mock-nst0"`, "block_size_bytes"},
		{"unknown key", `[server]
listen_address = "127.0.0.1:9999"`, "unknown configuration key"},
		{"unknown drive key", `[hardware]
driver = "mock"
[[hardware.drives]]
id = "d0"
device = "mock-nst0"
bogus = true`, "unknown configuration key"},
		{"no enabled drives", `[hardware]
driver = "mock"
[[hardware.drives]]
id = "d0"
device = "mock-nst0"
enabled = false`, "at least one enabled drive"},
		{"rewinding device", `[hardware]
changer_device = "/dev/sg2"
[[hardware.drives]]
id = "d0"
device = "/dev/st0"`, "rewinding"},
		{"duplicate id", `[hardware]
driver = "mock"
[[hardware.drives]]
id = "d0"
device = "a"
[[hardware.drives]]
id = "d0"
changer_address = 1
device = "b"`, "id \"d0\" is duplicated"},
		{"duplicate device", `[hardware]
driver = "mock"
[[hardware.drives]]
id = "d0"
device = "a"
[[hardware.drives]]
id = "d1"
changer_address = 1
device = "a"`, "device \"a\" is duplicated"},
		{"duplicate address", `[hardware]
driver = "mock"
[[hardware.drives]]
id = "d0"
device = "a"
[[hardware.drives]]
id = "d1"
device = "b"`, "changer_address 0 is duplicated"},
		{"missing changer", `[hardware]
driver = "linux"`, "changer_device"},
		{"blank mtx_binary", `[hardware]
driver = "linux"
changer_device = "/dev/sg2"
mtx_binary = "   "
[[hardware.drives]]
id = "d0"
device = "/dev/nst0"`, "hardware.mtx_binary"},
		{"blank mt_binary", `[hardware]
driver = "linux"
changer_device = "/dev/sg2"
mt_binary = "   "
[[hardware.drives]]
id = "d0"
device = "/dev/nst0"`, "hardware.mt_binary"},
		{"blank drive id", `[hardware]
driver = "mock"
[[hardware.drives]]
id = "   "
device = "mock-nst0"`, "hardware.drives[0].id is required"},
		{"blank drive device", `[hardware]
driver = "mock"
[[hardware.drives]]
id = "d0"
device = "   "`, "hardware.drives[0].device is required"},
		{"trimmed duplicate drive id", `[hardware]
driver = "mock"
[[hardware.drives]]
id = "d0"
device = "a"
[[hardware.drives]]
id = " d0 "
changer_address = 1
device = "b"`, "id \"d0\" is duplicated"},
		{"mock initial_tapes exceeds slot_count", `[hardware]
driver = "mock"
[hardware.mock]
slot_count = 2
initial_tapes = ["OCT001L6", "OCT002L6", "OCT003L6"]
[[hardware.drives]]
id = "d0"
device = "mock-nst0"`, "hardware.mock.initial_tapes"},
		{"bad toml", `[hardware`, "parse toml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.toml))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestValidateAllowsDisabledDuplicatesAndMockStDevice(t *testing.T) {
	cfg := Default()
	cfg.Hardware.Driver = DriverMock
	cfg.Hardware.Drives = []DriveConfig{
		{ID: "d0", Device: "st0", Enabled: true},
		{ID: "d0", Device: "st0", Enabled: false},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	cfg.Hardware.Driver = DriverLinux
	cfg.Hardware.ChangerDevice = "/dev/sg2"
	cfg.Hardware.Drives[0].Device = "/dev/nst0"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate linux nst: %v", err)
	}
}

func TestResolvePath(t *testing.T) {
	t.Setenv(EnvConfigPath, "")
	if got := ResolvePath(""); got != DefaultPath {
		t.Errorf("default = %q", got)
	}
	t.Setenv(EnvConfigPath, "/tmp/env.toml")
	if got := ResolvePath(""); got != "/tmp/env.toml" {
		t.Errorf("env = %q", got)
	}
	if got := ResolvePath("/x.toml"); got != "/x.toml" {
		t.Errorf("explicit = %q", got)
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "missing.toml")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v", err)
	}
}
