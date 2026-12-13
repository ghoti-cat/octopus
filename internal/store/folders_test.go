package store

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
)

func TestCatalogStatsUpgrade(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "catalog.db")
	db := must(sql.Open("sqlite", sqliteDSN(path)))
	must(db.ExecContext(ctx, schema+`
		PRAGMA user_version = 1;
		INSERT INTO pools (id,name,created_at,updated_at) VALUES ('p','vm',1,1);
		INSERT INTO tapes (volume_tag,pool_id,status,used_bytes,live_bytes,updated_at)
			VALUES ('AAA001L6','p','writable',8252,40,1);
		INSERT INTO files (id,pool_id,object_key,size_bytes,status,created_at) VALUES
			('a','p','dir/old',20,'deleted',1),
			('b','p','dir/sub/file',100,'stored',2),
			('c','p','dir/failed',15,'failed',3);
		INSERT INTO file_fragments (file_id,fragment_index,volume_tag,tape_file_number,fragment_offset,size_bytes,compressed_size_bytes,created_at)
			VALUES ('a',0,'AAA001L6',0,0,20,20,1), ('b',0,'AAA001L6',1,0,100,40,2);
	`))
	check(t, db.Close())

	for range 2 {
		s := must(Open(ctx, path))
		p := must(s.GetPool(ctx, "vm"))
		if p.FileCount != 1 || p.LogicalLiveBytes != 100 || p.LiveBytes != 40 || p.DeadBytes != 20+FragmentOverheadBytes {
			t.Fatalf("upgraded pool = %+v", p)
		}
		tapes := must(s.ListTapeSummaries(ctx, p.ID))
		if len(tapes) != 1 || tapes[0].Segments != nil || tapes[0].LogicalLiveBytes != 100 || tapes[0].DeadBytes != p.DeadBytes {
			t.Fatalf("tape summaries = %+v", tapes)
		}
		root := must(s.ListPoolFiles(ctx, FileListParams{PoolID: p.ID, Delimiter: "/"}))
		if root.Total != 0 || !slices.Equal(root.Folders, []FolderEntry{{Prefix: "dir/", Name: "dir", FileCount: 2, TotalBytes: 115}}) {
			t.Fatalf("upgraded listing = %+v", root)
		}
		all := must(s.ListPoolFiles(ctx, FileListParams{PoolID: p.ID, Prefix: "dir", IncludeDeleted: true, Limit: 1}))
		if all.Total != 3 || len(all.Files) != 1 {
			t.Fatalf("upgraded history = %+v", all)
		}
		check(t, s.Close())
	}
}

func TestFolderStatsFollowVersionsAndPurge(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	const tag = "AAA001L6"
	syncSlots(t, s, tag)
	p := setupPool(t, s, "vm", tag)
	const prefix = "数据/%_/"
	first := archive(t, s, p.ID, prefix+"a", t0, frag{tag, 10})
	check(t, s.SoftDeleteFile(ctx, p.ID, first.ID))
	archive(t, s, p.ID, prefix+"a", t0, frag{tag, 20})
	archive(t, s, p.ID, prefix+"nested/b", t0, frag{tag, 30})
	archive(t, s, p.ID, "数据/%_0/sibling", t0, frag{tag, 40})

	list := func(includeDeleted bool, count int, size int64) {
		t.Helper()
		parent := must(s.ListPoolFiles(ctx, FileListParams{PoolID: p.ID, Prefix: "数据", Delimiter: "/", IncludeDeleted: includeDeleted}))
		if len(parent.Folders) != 2 || parent.Folders[0] != (FolderEntry{Prefix: prefix, Name: "%_", FileCount: count, TotalBytes: size}) {
			t.Fatalf("parent listing = %+v", parent)
		}
		opts := FileListParams{PoolID: p.ID, Prefix: prefix, IncludeDeleted: includeDeleted}
		if got := must(s.ListPoolFiles(ctx, opts)); got.Total != count || len(got.Files) != count {
			t.Fatalf("recursive listing = %+v", got)
		}
		opts.Delimiter = "/"
		if got := must(s.ListPoolFiles(ctx, opts)); got.Total != count-1 || len(got.Files) != count-1 || len(got.Folders) != 1 {
			t.Fatalf("direct listing = %+v", got)
		}
	}
	list(false, 2, 50)
	list(true, 3, 60)
	must(s.PurgeDeadRecordsOnTape(ctx, tag))
	list(true, 2, 50)
	must(s.DeleteTapeConfirmed(ctx, tag))
	if got := must(s.ListPoolFiles(ctx, FileListParams{PoolID: p.ID, Delimiter: "/", IncludeDeleted: true})); got.Total != 0 || len(got.Folders) != 0 {
		t.Fatalf("stale totals after delete = %+v", got)
	}
}
