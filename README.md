# Octopus

Octopus is a Linux tape library management service for sequential archive workloads such as virtual machine backups and surveillance video retention. It provides a Go 1.27 backend (`mtx` + `mt-st` + `/dev/nst*` streaming, SQLite catalog, TOML config) and an embedded React + Material UI console served on a single port.

## Features

- **Storage Pools**: Group labeled cartridges by `VolumeTag` into object-storage-style pools. Unlabeled and cleaning (`CLN*`) cartridges appear in hardware inventory as unsupported media.
- **Per-Pool Policies**:
  - **Drive Compression**: Enable or disable LTO hardware compression (`mt compression`) for newly written files in the pool.
  - **FIFO Oldest-File Eviction**: When a pool runs out of writable tape capacity, automatically delete the oldest archived files until a cartridge has zero live files left, then rewind and reuse that cartridge from the beginning of tape (BOT).
- **Self-Describing Tape Files & Multi-Tape Spanning**: Every file (or multi-tape fragment on `ENOSPC`) is written as a native tape file starting with a 4 KiB JSON metadata header followed by the raw file stream and an EOF filemark, allowing index recovery directly from tape.
- **Async Staged Upload & Restore API**: Upload and restore operations run asynchronously through a local staging directory (`submit task -> poll status -> stream download` with HTTP `Range` support).
- **Scoped API Keys**: `full_access` keys for administration and `pool_scoped` keys with per-pool read/write permissions.
- **Embedded Web Console**: Light / Dark / System theme and English / Simplified Chinese UI following browser locale by default.

## Project Layout

```text
cmd/octopus/        Server entrypoint
internal/
  config/           TOML configuration loader and validation
  store/            SQLite schema and queries
  tape/             4 KiB on-tape header framing, Linux mtx/mt driver, disk mock
  engine/           Async task runner, drive scheduler, spanning, FIFO eviction
  api/              Auth middleware, /api/v1 REST handlers, embedded SPA server
web/                Embedded frontend bundle (//go:embed all:dist)
frontend/           TypeScript + React 19 + MUI v6 + Vite SPA
configs/            Example production and local mock TOML configs
docs/               Architecture and API specification
```

## Quick Start

### Local Development (Mock Tape Library)

```bash
make build
./bin/octopus -config ./configs/octopus.dev.toml
```

### Docker Compose (Linux SCSI Tape Library)

```bash
sudo mkdir -p /etc/octopus /var/lib/octopus/staging
sudo cp configs/octopus.example.toml /etc/octopus/octopus.toml
# Edit changer_device (/dev/sg*) and drive devices (/dev/nst*) in octopus.toml and docker-compose.yml
docker compose up -d --build
```

On first startup without `bootstrap_api_key`, Octopus generates an initial `full_access` API key and logs it on startup. Open `http://<host>:8080` to sign in.

## API Example

```bash
# Stream a file to staging and queue an archive task (returns 202 Accepted)
curl -X POST "http://127.0.0.1:8080/api/v1/pools/vm-backups/files?key=pve/vm101.vma.zst" \
  -H "Authorization: Bearer $OCTOPUS_KEY" \
  --data-binary @vm101.vma.zst

# Queue a restore task from tape to staging, poll status, then download
curl -X POST "http://127.0.0.1:8080/api/v1/pools/vm-backups/files/<fileId>/restore" \
  -H "Authorization: Bearer $OCTOPUS_KEY"
curl "http://127.0.0.1:8080/api/v1/tasks/<taskId>" \
  -H "Authorization: Bearer $OCTOPUS_KEY"
curl -C - -o vm101.vma.zst "http://127.0.0.1:8080/api/v1/tasks/<taskId>/download" \
  -H "Authorization: Bearer $OCTOPUS_KEY"
```

## Quality Checks

```bash
make check          # Run all backend and frontend checks and unit tests
make format         # Apply go fix, gofmt, and prettier
```

- **Backend (Go 1.27)**: `gofmt`, `go fix -diff ./...`, `go vet ./...`, `golangci-lint run ./...` (includes `dupl`, `gocritic`, `revive`, `modernize`), `deadcode -test ./...`, `go test -race ./...`
- **Frontend**: `prettier`, `tsc --noEmit`, `eslint` (`typescript-eslint` + `sonarjs`), `knip` (deadcode), `jscpd` (duplication), `vitest`
