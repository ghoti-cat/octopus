# AGENTS.md

## Repository Overview

Octopus is a Linux tape library management service for sequential archive storage (VM backups and surveillance video).

- **Backend**: Go 1.27 (`cmd/octopus`, `internal/{config,store,tape,engine,api}`, `web`), TOML configuration, SQLite (`modernc.org/sqlite` in WAL mode), Linux SCSI changer/tape tools (`mtx`, `mt-st`, Linux `st` ioctls, `/dev/nst*` block streaming) with a disk-backed mock driver, and `net/http` serving `/api/v1` and embedded frontend assets on a single port.
- **Frontend**: TypeScript, React 19, Material UI v6, and Vite (`frontend/`), supporting Light/Dark/System themes and English/Simplified Chinese (`en`/`zh`) localization initialized from the browser locale.
- **Specification**: Read `docs/ARCHITECTURE.md` for package layout, on-tape header framing, SQLite tables, and REST routes.

## Engineering Standards

- Keep the design simple, direct, and practical; build only what is needed for the specified behavior.
- Write idiomatic Go 1.27 code (`log/slog`, `context.Context`, `errors.Is`/`errors.AsType`, `slices`/`maps`, table-driven tests) that passes `go fix -diff ./...`.
- Write strict TypeScript and React code (`strict: true`, `noUncheckedIndexedAccess: true`, small functional components, explicit DTO types).
- Stream HTTP uploads, tape reads/writes, and HTTP downloads (`http.ServeContent`) through fixed-size buffers.
- Use non-rewinding tape device paths (`/dev/nst*`, `*-nst`), surface unlabeled and `CLN*` cleaning cartridges in hardware status as unsupported media, and restrict pool membership and data I/O to labeled data cartridges.

## Language Policy

- Write all code, comments, documentation, commit messages, configuration comments, logs, plans, and subagent communications in English.
- Place English (`en`) and Simplified Chinese (`zh`) UI strings in `frontend/src/i18n/`.
- Reply to the user in chat using the user's language.

## Subagent Workflow

- Delegate separable exploration, implementation, testing, and review tasks across clean package boundaries (`internal/config` + `store`, `internal/tape`, `internal/engine` + `api`, `frontend/`).
- Use the coordinator's model tier by default, or the specific model requested by the user.
- Provide concise English task briefs and require concise English completion reports listing changed files and verification results.

## Quality Commands

Run all relevant checks after every code edit and before every commit:

### Go Backend
- Format & modernize: `go fix ./...` and `gofmt -s -w .`
- Fix check: `go fix -diff ./...`
- Static check: `go vet ./...`
- Lint & duplication (`dupl`, `gocritic`, `revive`, `modernize`, `errorlint`): `golangci-lint run ./...`
- Dead code check: `deadcode -test ./...` (must produce empty output)
- Tests: `go test -race -v ./...`

### Frontend (`frontend/`)
- Format / check: `npm --prefix frontend run format` / `npm --prefix frontend run format:check`
- Type check: `npm --prefix frontend run typecheck`
- Lint (`eslint` + `typescript-eslint` + `sonarjs`): `npm --prefix frontend run lint`
- Dead code (`knip`): `npm --prefix frontend run deadcode`
- Duplication (`jscpd`): `npm --prefix frontend run dupl`
- Unit tests (`vitest`): `npm --prefix frontend test`
- Bundle build: `npm --prefix frontend run build`

### Unified Makefile
- Build single binary: `make build`
- Run full check suite: `make check`

## Testing Expectations

- Cover normal flows, boundary cases, and failure handling with deterministic tests using `t.TempDir()` and the mock tape driver: header checksum validation, multi-tape `ENOSPC` file spanning, catalog reconstruction via `scan_tape`, unlabeled/cleaning cartridge rejection, whole-tape FIFO eviction (`auto_evict_oldest`), scoped API keys, and frontend locale/theme/workflow tests.

## Commits

- Use Conventional Commits in English (e.g., `docs: add project specification`, `feat(tape): add header framing and linux mtx/mt driver`, `feat(web): add bilingual management console`).
