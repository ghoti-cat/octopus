// Command octopus runs the Octopus tape library management service.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ghoti-cat/octopus/internal/api"
	"github.com/ghoti-cat/octopus/internal/config"
	"github.com/ghoti-cat/octopus/internal/engine"
	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

func main() {
	configPath := flag.String("config", "", "path to the TOML configuration file (default $OCTOPUS_CONFIG or "+config.DefaultPath+")")
	flag.Parse()
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	slog.SetDefault(logger)

	if err := serve(config.ResolvePath(*configPath)); err != nil {
		slog.Error("octopus exited with error", "error", err)
		os.Exit(1)
	}
}

// serve runs the service until SIGINT or SIGTERM.
func serve(configPath string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return run(ctx, stop, configPath)
}

func run(ctx context.Context, stopSignals context.CancelFunc, configPath string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	changer, drives, err := openHardware(cfg.Hardware)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.Storage.DatabasePath)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	generated, err := st.EnsureBootstrapKey(ctx, cfg.Auth.BootstrapAPIKey)
	if err != nil {
		return fmt.Errorf("bootstrap API key: %w", err)
	}
	if generated != "" {
		slog.Warn("generated bootstrap full_access API key; store it now, it is shown only once", "api_key", generated)
	}

	eng, err := engine.New(st, changer, drives, engine.Options{
		StagingDir:           cfg.Storage.StagingDir,
		BlockSize:            cfg.Hardware.BlockSizeBytes,
		RestoreRetention:     cfg.Storage.RestoreRetention(),
		LogRetention:         cfg.Storage.LogRetention(),
		MultipartRetention:   cfg.Storage.MultipartRetention(),
		DefaultCapacityBytes: cfg.Hardware.DefaultTapeCapacityBytes,
		ShutdownDrainTimeout: 2 * time.Minute,
	})
	if err != nil {
		return err
	}
	if err := eng.Start(ctx); err != nil {
		return err
	}
	defer eng.Close()

	srv := api.New(st, eng, api.Options{Driver: cfg.Hardware.Driver, ChangerDevice: cfg.Hardware.ChangerDevice})
	httpServer := &http.Server{
		Addr:              cfg.Server.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	errc := make(chan error, 1)
	go func() {
		slog.Info("octopus listening", "addr", cfg.Server.ListenAddr, "driver", cfg.Hardware.Driver, "drives", len(drives))
		errc <- httpServer.ListenAndServe()
	}()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
	case <-ctx.Done():
		// Restore default signal handling so a second SIGINT/SIGTERM exits immediately.
		if stopSignals != nil {
			stopSignals()
		}
		slog.Info("shutting down")
	}
	// Stop dispatching new queued tasks before draining in-flight HTTP requests.
	eng.BeginDrain()
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return httpServer.Shutdown(shutdownCtx)
}

// openHardware constructs the changer and enabled drives for the configured
// driver.
func openHardware(hw config.HardwareConfig) (tape.Changer, []tape.Drive, error) {
	enabled := hw.EnabledDrives()
	if hw.Driver == config.DriverMock {
		mockDrives := make([]tape.MockDriveConfig, 0, len(enabled))
		for _, d := range enabled {
			mockDrives = append(mockDrives, tape.MockDriveConfig{
				ID: d.ID, ChangerAddress: d.ChangerAddress, Device: d.Device, SupportedMedia: d.SupportedMedia,
			})
		}
		lib, err := tape.NewMockLibrary(tape.MockConfig{
			RootDir: hw.Mock.RootDir, SlotCount: hw.Mock.SlotCount, TapeCapacityBytes: hw.Mock.TapeCapacityBytes,
			InitialTapes: hw.Mock.InitialTapes, Drives: mockDrives,
		})
		if err != nil {
			return nil, nil, err
		}
		return lib, lib.Drives(), nil
	}
	changer, err := tape.NewLinuxChanger(tape.LinuxChangerConfig{
		MtxBinary: hw.MtxBinary, Device: hw.ChangerDevice,
		DefaultCapacity: hw.DefaultTapeCapacityBytes, CommandTimeout: hw.CommandTimeout(),
	})
	if err != nil {
		return nil, nil, err
	}
	drives := make([]tape.Drive, 0, len(enabled))
	for _, d := range enabled {
		drv, err := tape.NewLinuxDrive(tape.LinuxDriveConfig{
			ID: d.ID, ChangerAddress: d.ChangerAddress, Device: d.Device, SupportedMedia: d.SupportedMedia,
			MtBinary: hw.MtBinary, CommandTimeout: hw.CommandTimeout(),
		})
		if err != nil {
			return nil, nil, err
		}
		if err := drv.CheckSGDevice(); err != nil {
			return nil, nil, fmt.Errorf("drive %q (%s) requires its paired SCSI generic device: %w", d.ID, d.Device, err)
		}
		drives = append(drives, drv)
	}
	return changer, drives, nil
}
