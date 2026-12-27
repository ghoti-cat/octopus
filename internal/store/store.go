// Package store is the authoritative SQLite catalog for pools, tapes, files,
// fragments, tasks, and API keys.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // SQLite driver.
)

const schema = `
CREATE TABLE IF NOT EXISTS pools (
	id                TEXT PRIMARY KEY,
	name              TEXT NOT NULL UNIQUE,
	description       TEXT NOT NULL DEFAULT '',
	compression       INTEGER NOT NULL DEFAULT 0,
	auto_evict_oldest INTEGER NOT NULL DEFAULT 0,
	created_at        INTEGER NOT NULL,
	updated_at        INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS tapes (
	volume_tag       TEXT PRIMARY KEY,
	pool_id          TEXT REFERENCES pools(id) ON DELETE SET NULL,
	pool_seq         INTEGER NOT NULL DEFAULT 0,
	media_type       TEXT NOT NULL DEFAULT '',
	status           TEXT NOT NULL DEFAULT 'blank',
	capacity_bytes   INTEGER NOT NULL DEFAULT 0,
	used_bytes       INTEGER NOT NULL DEFAULT 0,
	live_bytes       INTEGER NOT NULL DEFAULT 0,
	next_file_number INTEGER NOT NULL DEFAULT 0,
	location_type    TEXT NOT NULL DEFAULT 'offline',
	location_address INTEGER NOT NULL DEFAULT 0,
	last_seen_at     INTEGER,
	updated_at       INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS tapes_pool_seq ON tapes(pool_id, pool_seq);
CREATE TABLE IF NOT EXISTS files (
	id           TEXT PRIMARY KEY,
	pool_id      TEXT NOT NULL REFERENCES pools(id) ON DELETE CASCADE,
	object_key   TEXT NOT NULL,
	size_bytes   INTEGER NOT NULL DEFAULT 0,
	sha256       TEXT NOT NULL DEFAULT '',
	content_type TEXT NOT NULL DEFAULT '',
	metadata     TEXT NOT NULL DEFAULT '',
	compression  INTEGER NOT NULL DEFAULT 0,
	status       TEXT NOT NULL,
	created_at   INTEGER NOT NULL,
	stored_at    INTEGER,
	deleted_at   INTEGER
);
CREATE INDEX IF NOT EXISTS files_pool_key ON files(pool_id, object_key);
CREATE INDEX IF NOT EXISTS files_pool_status_created ON files(pool_id, status, created_at);
CREATE INDEX IF NOT EXISTS files_visible_page ON files(pool_id, object_key, created_at DESC) WHERE status NOT IN ('deleted','evicted');
CREATE INDEX IF NOT EXISTS files_folder_page ON files(pool_id, length(object_key) - length(replace(object_key, '/', '')), object_key, created_at DESC)
	WHERE status NOT IN ('deleted','evicted');
CREATE TABLE IF NOT EXISTS file_fragments (
	id               INTEGER PRIMARY KEY AUTOINCREMENT,
	file_id          TEXT NOT NULL REFERENCES files(id) ON DELETE CASCADE,
	fragment_index   INTEGER NOT NULL,
	volume_tag       TEXT NOT NULL,
	tape_file_number INTEGER NOT NULL,
	fragment_offset       INTEGER NOT NULL,
	size_bytes            INTEGER NOT NULL,
	compressed_size_bytes INTEGER NOT NULL DEFAULT 0,
	fragment_sha256       TEXT NOT NULL DEFAULT '',
	created_at       INTEGER NOT NULL,
	UNIQUE (file_id, fragment_offset)
);
CREATE INDEX IF NOT EXISTS file_fragments_tape ON file_fragments(volume_tag, tape_file_number);
CREATE TABLE IF NOT EXISTS tasks (
	id                  TEXT PRIMARY KEY,
	type                TEXT NOT NULL,
	pool_id             TEXT NOT NULL DEFAULT '',
	pool_name           TEXT NOT NULL DEFAULT '',
	file_id             TEXT NOT NULL DEFAULT '',
	object_key          TEXT NOT NULL DEFAULT '',
	target_volume_tag   TEXT NOT NULL DEFAULT '',
	target_slot         INTEGER NOT NULL DEFAULT 0,
	status              TEXT NOT NULL,
	stage               TEXT NOT NULL DEFAULT '',
	progress_bytes      INTEGER NOT NULL DEFAULT 0,
	total_bytes         INTEGER NOT NULL DEFAULT 0,
	speed_bps           INTEGER NOT NULL DEFAULT 0,
	drive_id            TEXT NOT NULL DEFAULT '',
	volume_tag          TEXT NOT NULL DEFAULT '',
	staging_path        TEXT NOT NULL DEFAULT '',
	download_expires_at INTEGER,
	reorg_force         INTEGER NOT NULL DEFAULT 0,
	error_message       TEXT NOT NULL DEFAULT '',
	created_at          INTEGER NOT NULL,
	started_at          INTEGER,
	finished_at         INTEGER,
	updated_at          INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS tasks_created ON tasks(created_at);
CREATE INDEX IF NOT EXISTS tasks_queued ON tasks(created_at, id) WHERE status = 'queued';
CREATE INDEX IF NOT EXISTS tasks_active_pool ON tasks(pool_id) WHERE status IN ('queued','running');
CREATE INDEX IF NOT EXISTS tasks_download_expiry ON tasks(download_expires_at) WHERE staging_path != '' AND download_expires_at IS NOT NULL;
CREATE TABLE IF NOT EXISTS api_keys (
	id           TEXT PRIMARY KEY,
	name         TEXT NOT NULL,
	key_prefix   TEXT NOT NULL,
	key_hash     TEXT NOT NULL UNIQUE,
	role         TEXT NOT NULL,
	last_used_at INTEGER,
	created_at   INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS api_key_permissions (
	api_key_id TEXT NOT NULL REFERENCES api_keys(id) ON DELETE CASCADE,
	pool_id    TEXT NOT NULL REFERENCES pools(id) ON DELETE CASCADE,
	can_read   INTEGER NOT NULL DEFAULT 0,
	can_write  INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (api_key_id, pool_id)
);
CREATE TABLE IF NOT EXISTS operation_logs (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	actor_id    TEXT NOT NULL DEFAULT '',
	actor_name  TEXT NOT NULL DEFAULT '',
	action      TEXT NOT NULL,
	target_type TEXT NOT NULL DEFAULT '',
	target_id   TEXT NOT NULL DEFAULT '',
	status      TEXT NOT NULL DEFAULT 'succeeded',
	detail      TEXT NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS operation_logs_created ON operation_logs(created_at DESC, id DESC);
CREATE TABLE IF NOT EXISTS multipart_uploads (
	id           TEXT PRIMARY KEY,
	pool_id      TEXT NOT NULL REFERENCES pools(id) ON DELETE CASCADE,
	object_key   TEXT NOT NULL,
	content_type TEXT NOT NULL DEFAULT 'application/octet-stream',
	metadata     TEXT NOT NULL DEFAULT '',
	created_at   INTEGER NOT NULL,
	updated_at   INTEGER NOT NULL,
	expires_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS multipart_uploads_pool ON multipart_uploads(pool_id, created_at);
CREATE INDEX IF NOT EXISTS multipart_uploads_expires ON multipart_uploads(expires_at);
CREATE TABLE IF NOT EXISTS multipart_upload_parts (
	upload_id   TEXT NOT NULL REFERENCES multipart_uploads(id) ON DELETE CASCADE,
	part_number INTEGER NOT NULL,
	size_bytes  INTEGER NOT NULL,
	etag        TEXT NOT NULL,
	uploaded_at INTEGER NOT NULL,
	PRIMARY KEY (upload_id, part_number)
);
`

const (
	txTimeout        = 30 * time.Second
	authQueryTimeout = 5 * time.Second
	lastUsedThrottle = time.Minute
)

// Store wraps the SQLite catalog database.
type Store struct {
	db  *sql.DB
	now func() time.Time

	lastUsedMu sync.Mutex
	lastUsed   map[string]time.Time
}

// querier is implemented by *sql.DB and *sql.Tx.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// sqliteDSN builds a modernc.org/sqlite URI so every opened or recycled
// connection inherits the required per-connection PRAGMAs.
func sqliteDSN(path string) string {
	const pragmas = "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	if path == ":memory:" {
		return ":memory:?" + pragmas
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	u := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(abs),
		RawQuery: pragmas,
	}
	return u.String()
}

// Open opens (creating if needed) the SQLite catalog at path in WAL mode and
// applies the schema. A single connection serializes all access.
func Open(ctx context.Context, path string) (*Store, error) {
	if path != ":memory:" {
		if dir := filepath.Dir(path); dir != "" {
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return nil, fmt.Errorf("create database dir: %w", err)
			}
		}
	}
	db, err := sql.Open("sqlite", sqliteDSN(path))
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init sqlite (%s): %w", firstLine(schema), err)
	}
	if err := migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{
		db:       db,
		now:      func() time.Time { return time.Now().UTC() },
		lastUsed: map[string]time.Time{},
	}, nil
}

type schemaMigration struct {
	version int
	apply   func(context.Context, *sql.Tx) error
}

var migrations = []schemaMigration{
	{
		version: 1,
		apply: func(ctx context.Context, db *sql.Tx) error {
			for _, col := range []struct{ table, column, def string }{
				{"tasks", "target_slot", "INTEGER NOT NULL DEFAULT 0"},
				{"tasks", "reorg_force", "INTEGER NOT NULL DEFAULT 0"},
				{"file_fragments", "compressed_size_bytes", "INTEGER NOT NULL DEFAULT 0"},
			} {
				if err := ensureColumn(ctx, db, col.table, col.column, col.def); err != nil {
					return err
				}
			}
			if err := ensureUniqueIndexIfClean(ctx, db,
				`SELECT COUNT(*) FROM (SELECT 1 FROM api_keys GROUP BY LOWER(name) HAVING COUNT(*) > 1)`,
				`CREATE UNIQUE INDEX IF NOT EXISTS api_keys_name_unique ON api_keys(LOWER(name))`,
				"api_keys_name_unique",
			); err != nil {
				return err
			}
			return ensureUniqueIndexIfClean(ctx, db,
				`SELECT COUNT(*) FROM (SELECT 1 FROM files WHERE status IN `+activeStatuses+` GROUP BY pool_id, object_key HAVING COUNT(*) > 1)`,
				`CREATE UNIQUE INDEX IF NOT EXISTS files_pool_active_key ON files(pool_id, object_key) WHERE status IN `+activeStatuses,
				"files_pool_active_key",
			)
		},
	},
	{version: 2, apply: migrateTapeStats},
	{version: 3, apply: migrateFolders},
	{version: 4, apply: migrateFileMetadata},
}

func migrateFileMetadata(ctx context.Context, db *sql.Tx) error {
	for _, table := range []string{"files", "multipart_uploads"} {
		if err := ensureColumn(ctx, db, table, "metadata", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	return nil
}

func migrateTapeStats(ctx context.Context, db *sql.Tx) error {
	for _, col := range []string{"logical_live_bytes", "live_fragments"} {
		if err := ensureColumn(ctx, db, "tapes", col, "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	_, err := db.ExecContext(ctx, recomputeTapeStats)
	return err
}

func migrate(ctx context.Context, db *sql.DB) error {
	var current int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&current); err != nil {
		return fmt.Errorf("read sqlite user_version: %w", err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, m := range migrations {
		if m.version <= current {
			continue
		}
		if err := m.apply(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, m.version)); err != nil {
			return fmt.Errorf("set sqlite user_version=%d: %w", m.version, err)
		}
	}
	return tx.Commit()
}

func ensureUniqueIndexIfClean(ctx context.Context, db *sql.Tx, dupCheckSQL, createIndexSQL, label string) error {
	var dups int
	if err := db.QueryRowContext(ctx, dupCheckSQL).Scan(&dups); err != nil {
		return fmt.Errorf("check duplicates for %s: %w", label, err)
	}
	if dups > 0 {
		return nil
	}
	if _, err := db.ExecContext(ctx, createIndexSQL); err != nil {
		return fmt.Errorf("create %s index: %w", label, err)
	}
	return nil
}

func ensureColumn(ctx context.Context, db *sql.Tx, table, column, definition string) error {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return fmt.Errorf("inspect %s columns: %w", table, err)
	}
	defer closeQuietly(rows)
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return fmt.Errorf("scan %s column info: %w", table, err)
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate %s columns: %w", table, err)
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE `+table+` ADD COLUMN `+column+` `+definition); err != nil {
		return fmt.Errorf("add column %s.%s: %w", table, column, err)
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error {
	return s.db.Close()
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// withTx runs fn inside a transaction, committing on success. The transaction
// runs under a detached bounded context so an HTTP client disconnect cannot
// cancel SQLite mid-statement or mid-commit and leave a dangling transaction
// on the single connection.
func (s *Store) withTx(ctx context.Context, fn func(ctx context.Context, tx *sql.Tx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	txCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), txTimeout)
	defer cancel()

	tx, err := s.db.BeginTx(txCtx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	if err := fn(txCtx, tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			s.resetDanglingTx()
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		s.resetDanglingTx()
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// resetDanglingTx defensively rolls back any uncommitted transaction left on
// the single SQLite connection after a failed Commit or Rollback.
func (s *Store) resetDanglingTx() {
	_, _ = s.db.ExecContext(context.Background(), "ROLLBACK")
}

func toNanos(t time.Time) int64 {
	return t.UTC().UnixNano()
}

func fromNanos(n int64) time.Time {
	return time.Unix(0, n).UTC()
}

func fromNullNanos(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := fromNanos(n.Int64)
	return &t
}

func toNullNanos(t *time.Time) sql.NullInt64 {
	if t == nil || t.IsZero() {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: toNanos(*t), Valid: true}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// notFound maps sql.ErrNoRows to a wrapped ErrNotFound.
func notFound(err error, what string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%s: %w", what, ErrNotFound)
	}
	return err
}

// inClause builds "<expr> IN (?, ?, ...)" together with its bound argument slice.
func inClause(expr string, vals []string) (string, []any) {
	if len(vals) == 0 {
		return "0 = 1", nil
	}
	return buildInClause(expr, "IN", vals)
}

// notInClause builds "<expr> NOT IN (?, ?, ...)" together with its bound argument slice.
func notInClause(expr string, vals []string) (string, []any) {
	if len(vals) == 0 {
		return "1 = 1", nil
	}
	return buildInClause(expr, "NOT IN", vals)
}

func buildInClause(expr, op string, vals []string) (string, []any) {
	args := make([]any, len(vals))
	for i, v := range vals {
		args[i] = v
	}
	return expr + " " + op + " (" + strings.Repeat("?,", len(vals)-1) + "?)", args
}

// deadBytes computes reclaimable space on a tape or pool after excluding live
// data and live fragment header overhead.
func deadBytes(used, live int64, liveFrags int) int64 {
	return max(0, used-live-int64(liveFrags)*FragmentOverheadBytes)
}

// nextPoolSeqTx returns the next pool_seq value for a tape joining poolID.
func nextPoolSeqTx(ctx context.Context, q querier, poolID string) (int, error) {
	var seq int
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(MAX(pool_seq), 0) + 1 FROM tapes WHERE pool_id = ?`, poolID).Scan(&seq); err != nil {
		return 0, err
	}
	return seq, nil
}

// appendUnique appends each value in vals not already present in s.
func appendUnique[T comparable](s []T, vals ...T) []T {
	for _, v := range vals {
		if !slices.Contains(s, v) {
			s = append(s, v)
		}
	}
	return s
}

// closeQuietly closes c, ignoring the error (used for read-only rows).
func closeQuietly(c io.Closer) {
	_ = c.Close()
}

// queryAll runs query, scans every row via scan into a non-nil slice, and
// closes rows before returning so follow-up queries on the single SQLite
// connection remain safe.
func queryAll[T any](ctx context.Context, q querier, scan func(*sql.Rows) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, v)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// queryStrings runs a query returning a single text column.
func queryStrings(ctx context.Context, q querier, query string, args ...any) ([]string, error) {
	return queryAll(ctx, q, func(rows *sql.Rows) (string, error) {
		var v string
		return v, rows.Scan(&v)
	}, query, args...)
}
