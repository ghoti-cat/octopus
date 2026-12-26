// Package config loads and validates the Octopus TOML configuration file.
package config

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/ghoti-cat/octopus/internal/tape"
)

// Environment variables recognized by the configuration loader.
const (
	EnvConfigPath      = "OCTOPUS_CONFIG"
	EnvBootstrapAPIKey = "OCTOPUS_BOOTSTRAP_API_KEY"
)

// DefaultPath is the configuration file used when neither an explicit path nor
// OCTOPUS_CONFIG is provided.
const DefaultPath = "/etc/octopus/octopus.toml"

// Supported hardware drivers.
const (
	DriverLinux = "linux"
	DriverMock  = "mock"
)

// MinBlockSizeBytes and MaxBlockSizeBytes bound the accepted tape block size.
const (
	MinBlockSizeBytes = 4096
	MaxBlockSizeBytes = tape.MaxBlockSize
)

// Config is the root Octopus configuration.
type Config struct {
	Server   ServerConfig   `toml:"server"`
	Storage  StorageConfig  `toml:"storage"`
	Auth     AuthConfig     `toml:"auth"`
	Hardware HardwareConfig `toml:"hardware"`
}

// ServerConfig configures the HTTP listener.
type ServerConfig struct {
	ListenAddr string `toml:"listen_addr"`
}

// StorageConfig configures the SQLite catalog and staging directory.
type StorageConfig struct {
	DatabasePath            string `toml:"database_path"`
	StagingDir              string `toml:"staging_dir"`
	RestoreRetentionMinutes int    `toml:"restore_retention_minutes"`
	LogRetentionDays        int    `toml:"log_retention_days"`
	MultipartRetentionHours int    `toml:"multipart_retention_hours"`
}

// RestoreRetention returns how long restored files stay downloadable.
func (s StorageConfig) RestoreRetention() time.Duration {
	return time.Duration(s.RestoreRetentionMinutes) * time.Minute
}

// LogRetention returns how long operation logs are retained before pruning.
func (s StorageConfig) LogRetention() time.Duration {
	return time.Duration(s.LogRetentionDays) * 24 * time.Hour
}

// MultipartRetention returns how long inactive multipart uploads are retained before cleanup.
func (s StorageConfig) MultipartRetention() time.Duration {
	return time.Duration(s.MultipartRetentionHours) * time.Hour
}

// AuthConfig configures API key bootstrap.
type AuthConfig struct {
	BootstrapAPIKey string `toml:"bootstrap_api_key"`
}

// HardwareConfig configures the tape library driver and drives.
type HardwareConfig struct {
	Driver                   string        `toml:"driver"`
	MtxBinary                string        `toml:"mtx_binary"`
	MtBinary                 string        `toml:"mt_binary"`
	ChangerDevice            string        `toml:"changer_device"`
	DefaultTapeCapacityBytes int64         `toml:"default_tape_capacity_bytes"`
	BlockSizeBytes           int           `toml:"block_size_bytes"`
	CommandTimeoutSec        int           `toml:"command_timeout_sec"`
	Mock                     MockConfig    `toml:"mock"`
	Drives                   []DriveConfig `toml:"drives"`
}

// CommandTimeout returns the timeout applied to external hardware commands.
func (h HardwareConfig) CommandTimeout() time.Duration {
	return time.Duration(h.CommandTimeoutSec) * time.Second
}

// EnabledDrives returns the drives with enabled = true.
func (h HardwareConfig) EnabledDrives() []DriveConfig {
	var out []DriveConfig
	for _, d := range h.Drives {
		if d.Enabled {
			out = append(out, d)
		}
	}
	return out
}

// MockConfig configures the disk-backed mock tape library.
type MockConfig struct {
	RootDir           string   `toml:"root_dir"`
	SlotCount         int      `toml:"slot_count"`
	TapeCapacityBytes int64    `toml:"tape_capacity_bytes"`
	InitialTapes      []string `toml:"initial_tapes"`
}

// DriveConfig describes one tape drive. Enabled defaults to true when omitted.
type DriveConfig struct {
	ID             string   `toml:"id"`
	ChangerAddress int      `toml:"changer_address"`
	Device         string   `toml:"device"`
	SupportedMedia []string `toml:"supported_media"`
	Enabled        bool     `toml:"enabled"`
}

// Default returns a configuration populated with default values.
func Default() Config {
	return Config{
		Server: ServerConfig{ListenAddr: "0.0.0.0:8080"},
		Storage: StorageConfig{
			DatabasePath:            "/var/lib/octopus/octopus.db",
			StagingDir:              "/var/lib/octopus/staging",
			RestoreRetentionMinutes: 60,
			LogRetentionDays:        365,
			MultipartRetentionHours: 72,
		},
		Hardware: HardwareConfig{
			Driver:                   DriverLinux,
			MtxBinary:                "mtx",
			MtBinary:                 "mt",
			DefaultTapeCapacityBytes: 2_500_000_000_000,
			BlockSizeBytes:           tape.DefaultBlockSize,
			CommandTimeoutSec:        600,
			Mock: MockConfig{
				RootDir:           "/var/lib/octopus/mock-library",
				SlotCount:         8,
				TapeCapacityBytes: 64 * 1024 * 1024,
			},
		},
	}
}

// ResolvePath returns explicit when set, otherwise OCTOPUS_CONFIG, otherwise
// DefaultPath.
func ResolvePath(explicit string) string {
	return cmp.Or(explicit, os.Getenv(EnvConfigPath), DefaultPath)
}

// Load reads, parses, and validates the configuration file at path.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return cfg, nil
}

// Parse decodes TOML data on top of the defaults, applies environment
// overrides, and validates the result.
func Parse(data []byte) (*Config, error) {
	cfg := Default()
	raw := struct {
		Server   ServerConfig  `toml:"server"`
		Storage  StorageConfig `toml:"storage"`
		Auth     AuthConfig    `toml:"auth"`
		Hardware struct {
			Driver                   string           `toml:"driver"`
			MtxBinary                string           `toml:"mtx_binary"`
			MtBinary                 string           `toml:"mt_binary"`
			ChangerDevice            string           `toml:"changer_device"`
			DefaultTapeCapacityBytes int64            `toml:"default_tape_capacity_bytes"`
			BlockSizeBytes           int              `toml:"block_size_bytes"`
			CommandTimeoutSec        int              `toml:"command_timeout_sec"`
			Mock                     MockConfig       `toml:"mock"`
			Drives                   []toml.Primitive `toml:"drives"`
		} `toml:"hardware"`
	}{
		Server:  cfg.Server,
		Storage: cfg.Storage,
		Auth:    cfg.Auth,
	}
	raw.Hardware.Driver = cfg.Hardware.Driver
	raw.Hardware.MtxBinary = cfg.Hardware.MtxBinary
	raw.Hardware.MtBinary = cfg.Hardware.MtBinary
	raw.Hardware.ChangerDevice = cfg.Hardware.ChangerDevice
	raw.Hardware.DefaultTapeCapacityBytes = cfg.Hardware.DefaultTapeCapacityBytes
	raw.Hardware.BlockSizeBytes = cfg.Hardware.BlockSizeBytes
	raw.Hardware.CommandTimeoutSec = cfg.Hardware.CommandTimeoutSec
	raw.Hardware.Mock = cfg.Hardware.Mock

	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return nil, fmt.Errorf("parse toml: %w", err)
	}
	cfg.Server = raw.Server
	cfg.Storage = raw.Storage
	cfg.Auth = raw.Auth
	cfg.Hardware = HardwareConfig{
		Driver:                   raw.Hardware.Driver,
		MtxBinary:                raw.Hardware.MtxBinary,
		MtBinary:                 raw.Hardware.MtBinary,
		ChangerDevice:            raw.Hardware.ChangerDevice,
		DefaultTapeCapacityBytes: raw.Hardware.DefaultTapeCapacityBytes,
		BlockSizeBytes:           raw.Hardware.BlockSizeBytes,
		CommandTimeoutSec:        raw.Hardware.CommandTimeoutSec,
		Mock:                     raw.Hardware.Mock,
	}
	for _, prim := range raw.Hardware.Drives {
		d := DriveConfig{Enabled: true}
		if err := md.PrimitiveDecode(prim, &d); err != nil {
			return nil, fmt.Errorf("parse toml: %w", err)
		}
		cfg.Hardware.Drives = append(cfg.Hardware.Drives, d)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = k.String()
		}
		return nil, fmt.Errorf("parse toml: unknown configuration key(s): %s", strings.Join(keys, ", "))
	}
	if key := os.Getenv(EnvBootstrapAPIKey); key != "" {
		cfg.Auth.BootstrapAPIKey = key
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Validate reports every configuration problem found, joined into one error.
func (c *Config) Validate() error {
	var errs []error
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}
	if strings.TrimSpace(c.Server.ListenAddr) == "" {
		add("server.listen_addr is required")
	}
	if strings.TrimSpace(c.Storage.DatabasePath) == "" {
		add("storage.database_path is required")
	}
	if strings.TrimSpace(c.Storage.StagingDir) == "" {
		add("storage.staging_dir is required")
	}
	if c.Storage.RestoreRetentionMinutes <= 0 {
		add("storage.restore_retention_minutes must be positive")
	}
	if c.Storage.LogRetentionDays <= 0 {
		add("storage.log_retention_days must be positive")
	}
	if c.Storage.MultipartRetentionHours <= 0 {
		add("storage.multipart_retention_hours must be positive")
	}
	errs = append(errs, validateHardware(c.Hardware)...)
	return errors.Join(errs...)
}

func validateHardware(h HardwareConfig) []error {
	var errs []error
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}
	switch h.Driver {
	case DriverLinux:
		if strings.TrimSpace(h.MtxBinary) == "" {
			add("hardware.mtx_binary is required for the linux driver")
		}
		if strings.TrimSpace(h.MtBinary) == "" {
			add("hardware.mt_binary is required for the linux driver")
		}
		if strings.TrimSpace(h.ChangerDevice) == "" {
			add("hardware.changer_device is required for the linux driver")
		}
	case DriverMock:
		if strings.TrimSpace(h.Mock.RootDir) == "" {
			add("hardware.mock.root_dir is required for the mock driver")
		}
		if h.Mock.SlotCount <= 0 {
			add("hardware.mock.slot_count must be positive")
		} else if len(h.Mock.InitialTapes) > h.Mock.SlotCount {
			add("hardware.mock.initial_tapes (%d) exceeds hardware.mock.slot_count (%d)", len(h.Mock.InitialTapes), h.Mock.SlotCount)
		}
		if h.Mock.TapeCapacityBytes <= 0 {
			add("hardware.mock.tape_capacity_bytes must be positive")
		}
	default:
		add("hardware.driver must be %q or %q, got %q", DriverLinux, DriverMock, h.Driver)
	}
	if h.BlockSizeBytes < MinBlockSizeBytes || h.BlockSizeBytes > MaxBlockSizeBytes {
		add("hardware.block_size_bytes must be between %d and %d", MinBlockSizeBytes, MaxBlockSizeBytes)
	}
	if h.DefaultTapeCapacityBytes <= 0 {
		add("hardware.default_tape_capacity_bytes must be positive")
	}
	if h.CommandTimeoutSec <= 0 {
		add("hardware.command_timeout_sec must be positive")
	}
	if len(h.EnabledDrives()) == 0 {
		add("at least one enabled drive is required in hardware.drives")
	}
	return append(errs, validateDrives(h.Driver, h.Drives)...)
}

func validateDrives(driver string, drives []DriveConfig) []error {
	var errs []error
	ids := map[string]bool{}
	devices := map[string]bool{}
	addrs := map[int]bool{}
	for i, d := range drives {
		if !d.Enabled {
			continue
		}
		name := fmt.Sprintf("hardware.drives[%d]", i)
		id := strings.TrimSpace(d.ID)
		if id == "" {
			errs = append(errs, fmt.Errorf("%s.id is required", name))
		} else if ids[id] {
			errs = append(errs, fmt.Errorf("%s.id %q is duplicated", name, id))
		}
		dev := strings.TrimSpace(d.Device)
		if dev == "" {
			errs = append(errs, fmt.Errorf("%s.device is required", name))
		} else if devices[dev] {
			errs = append(errs, fmt.Errorf("%s.device %q is duplicated", name, dev))
		}
		if addrs[d.ChangerAddress] {
			errs = append(errs, fmt.Errorf("%s.changer_address %d is duplicated", name, d.ChangerAddress))
		}
		if d.ChangerAddress < 0 {
			errs = append(errs, fmt.Errorf("%s.changer_address must be >= 0", name))
		}
		if driver == DriverLinux && dev != "" {
			if err := tape.ValidateNonRewindingDevice(dev); err != nil {
				errs = append(errs, fmt.Errorf("%s.device: %w", name, err))
			}
		}
		if id != "" {
			ids[id] = true
		}
		if dev != "" {
			devices[dev] = true
		}
		addrs[d.ChangerAddress] = true
	}
	return errs
}
