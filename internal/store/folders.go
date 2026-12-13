package store

import (
	"context"
	"database/sql"
	"strings"
)

// Folder totals include every descendant. Keep hidden versions separate so
// both normal and include_deleted listings can read exact counts by prefix.
const folderSchema = `
CREATE TABLE folder_stats (
	pool_id TEXT NOT NULL,
	prefix TEXT NOT NULL,
	parent TEXT,
	hidden INTEGER NOT NULL,
	file_count INTEGER NOT NULL,
	direct_count INTEGER NOT NULL,
	total_bytes INTEGER NOT NULL,
	stored_count INTEGER NOT NULL,
	PRIMARY KEY (pool_id, prefix, hidden)
) WITHOUT ROWID;
CREATE INDEX folder_children ON folder_stats(pool_id, parent, hidden, prefix);
CREATE TRIGGER remove_empty_folder AFTER UPDATE ON folder_stats WHEN NEW.file_count = 0 BEGIN
	DELETE FROM folder_stats WHERE pool_id = NEW.pool_id AND prefix = NEW.prefix AND hidden = NEW.hidden;
END;
`

// Expand a file into its containing folders, including the pool root. The
// migration and triggers use the same accounting, with negative deltas for
// removed rows. File names, pool IDs and sizes are immutable after insertion.
func folderDelta(rows string) string {
	return `
	INSERT INTO folder_stats (pool_id, prefix, parent, hidden, file_count, direct_count, total_bytes, stored_count)
	WITH RECURSIVE paths(pool_id, prefix, parent, rest, size, status, delta) AS (
		` + rows + `
		UNION ALL
		SELECT pool_id, prefix || substr(rest, 1, instr(rest, '/')), prefix,
			substr(rest, instr(rest, '/') + 1), size, status, delta
		FROM paths WHERE instr(rest, '/') > 0
	)
	SELECT pool_id, prefix, parent, status IN ('deleted','evicted') AS hidden,
		SUM(delta), SUM(delta * (instr(rest, '/') = 0)), SUM(delta * size), SUM(delta * (status = 'stored'))
	FROM paths GROUP BY pool_id, prefix, hidden
	ON CONFLICT(pool_id, prefix, hidden) DO UPDATE SET
		file_count = file_count + excluded.file_count,
		direct_count = direct_count + excluded.direct_count,
		total_bytes = total_bytes + excluded.total_bytes,
		stored_count = stored_count + excluded.stored_count;
	`
}

func migrateFolders(ctx context.Context, tx *sql.Tx) error {
	const add = `SELECT NEW.pool_id, '', NULL, NEW.object_key, NEW.size_bytes, NEW.status, 1`
	const remove = `SELECT OLD.pool_id, '', NULL, OLD.object_key, OLD.size_bytes, OLD.status, -1`
	_, err := tx.ExecContext(ctx, folderSchema+
		folderDelta(`SELECT pool_id, '', NULL, object_key, size_bytes, status, 1 FROM files`)+
		`CREATE TRIGGER file_added AFTER INSERT ON files BEGIN `+folderDelta(add)+` END;
		CREATE TRIGGER file_removed AFTER DELETE ON files BEGIN `+folderDelta(remove)+` END;
		CREATE TRIGGER file_visibility AFTER UPDATE OF status ON files
		WHEN (NEW.status = 'stored') != (OLD.status = 'stored')
			OR (NEW.status IN ('deleted','evicted')) != (OLD.status IN ('deleted','evicted'))
		BEGIN `+folderDelta(remove+" UNION ALL "+add)+` END;`)
	return err
}

func listFolders(ctx context.Context, q querier, poolID, prefix string, includeDeleted bool) ([]FolderEntry, error) {
	query := `SELECT prefix, SUM(file_count), SUM(total_bytes) FROM folder_stats WHERE pool_id = ? AND parent = ?`
	if !includeDeleted {
		query += ` AND hidden = 0`
	}
	return queryAll(ctx, q, func(rows *sql.Rows) (FolderEntry, error) {
		var e FolderEntry
		if err := rows.Scan(&e.Prefix, &e.FileCount, &e.TotalBytes); err != nil {
			return FolderEntry{}, err
		}
		e.Name = strings.TrimSuffix(strings.TrimPrefix(e.Prefix, prefix), "/")
		return e, nil
	}, query+` GROUP BY prefix ORDER BY prefix`, poolID, prefix)
}
