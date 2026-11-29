package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

const schemaVersion = 1

const migrationV1SQL = `
CREATE TABLE IF NOT EXISTS schema_migrations (
	version INTEGER PRIMARY KEY
);

CREATE TABLE IF NOT EXISTS files (
	path TEXT PRIMARY KEY,
	kind TEXT NOT NULL CHECK (kind IN ('note', 'event', 'asset')),
	asset_category TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL DEFAULT '',
	sha256 TEXT NOT NULL,
	mtime_unix_ns INTEGER NOT NULL,
	size_bytes INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_files_kind ON files(kind);

CREATE TABLE IF NOT EXISTS events (
	path TEXT PRIMARY KEY REFERENCES files(path) ON DELETE CASCADE,
	event_id TEXT NOT NULL DEFAULT '',
	occurred_at_iso TEXT NOT NULL,
	event_date TEXT NOT NULL,
	audio_asset_path TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_events_date_occurred ON events(event_date, occurred_at_iso);
CREATE INDEX IF NOT EXISTS idx_events_occurred ON events(occurred_at_iso);
CREATE INDEX IF NOT EXISTS idx_events_audio ON events(audio_asset_path);

CREATE TABLE IF NOT EXISTS links (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	source_path TEXT NOT NULL REFERENCES files(path) ON DELETE CASCADE,
	target_path TEXT NOT NULL,
	is_embed INTEGER NOT NULL DEFAULT 0 CHECK (is_embed IN (0, 1)),
	line_number INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_links_source ON links(source_path);
CREATE INDEX IF NOT EXISTS idx_links_target ON links(target_path);

CREATE TABLE IF NOT EXISTS external_links (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	source_path TEXT NOT NULL REFERENCES files(path) ON DELETE CASCADE,
	url TEXT NOT NULL,
	domain TEXT NOT NULL,
	label TEXT NOT NULL DEFAULT '',
	is_bookmark_card INTEGER NOT NULL DEFAULT 0 CHECK (is_bookmark_card IN (0, 1)),
	line_number INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_external_links_source ON external_links(source_path);
CREATE INDEX IF NOT EXISTS idx_external_links_domain ON external_links(domain);

CREATE TABLE IF NOT EXISTS todos (
	todo_id TEXT PRIMARY KEY,
	source_path TEXT NOT NULL REFERENCES files(path) ON DELETE CASCADE,
	line_number INTEGER NOT NULL,
	line_fingerprint TEXT NOT NULL,
	completed INTEGER NOT NULL DEFAULT 0 CHECK (completed IN (0, 1)),
	body TEXT NOT NULL,
	category TEXT NOT NULL DEFAULT '',
	due_date TEXT NOT NULL DEFAULT '',
	properties_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_todos_source ON todos(source_path);
CREATE INDEX IF NOT EXISTS idx_todos_completed_category_due ON todos(completed, category, due_date);

CREATE TABLE IF NOT EXISTS file_tags (
	path TEXT NOT NULL REFERENCES files(path) ON DELETE CASCADE,
	tag TEXT NOT NULL,
	PRIMARY KEY (path, tag)
);
CREATE INDEX IF NOT EXISTS idx_file_tags_tag ON file_tags(tag);

CREATE TABLE IF NOT EXISTS trash_items (
	trash_path TEXT PRIMARY KEY,
	original_path TEXT NOT NULL,
	item_kind TEXT NOT NULL CHECK (item_kind IN ('note', 'event', 'asset')),
	sha256 TEXT NOT NULL,
	trashed_at_unix INTEGER NOT NULL,
	purge_after_unix INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_trash_items_original ON trash_items(original_path);
CREATE INDEX IF NOT EXISTS idx_trash_items_purge_after ON trash_items(purge_after_unix);

CREATE TABLE IF NOT EXISTS file_history (
	snapshot_id TEXT PRIMARY KEY,
	path TEXT NOT NULL,
	sha256 TEXT NOT NULL,
	blob_path TEXT NOT NULL,
	created_at_unix INTEGER NOT NULL,
	purge_after_unix INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_file_history_path ON file_history(path);
CREATE INDEX IF NOT EXISTS idx_file_history_purge_after ON file_history(purge_after_unix);

CREATE TABLE IF NOT EXISTS sync_ledger (
	path TEXT PRIMARY KEY,
	last_synced_sha256 TEXT NOT NULL DEFAULT '',
	remote_etag TEXT NOT NULL DEFAULT '',
	synced_at_unix INTEGER NOT NULL DEFAULT 0,
	state TEXT NOT NULL CHECK (state IN ('clean', 'dirty', 'conflict', 'pending_delete'))
);
CREATE INDEX IF NOT EXISTS idx_sync_ledger_state ON sync_ledger(state);

CREATE VIRTUAL TABLE IF NOT EXISTS files_fts USING fts5(
	path,
	title,
	body,
	tokenize='porter unicode61'
);

INSERT OR IGNORE INTO schema_migrations(version) VALUES (1);
`

// Store wraps a pure-Go SQLite connection with WAL concurrency and FTS5 schema migrations.
type Store struct {
	db      *sql.DB
	writeMu sync.Mutex
}

// OpenStore opens (or creates) the Mind's SQLite database, sets WAL & FK pragmas, and runs migrations.
func OpenStore(ctx context.Context, dbPath string) (*Store, error) {
	trimmed := strings.TrimSpace(dbPath)
	if trimmed == "" {
		return nil, errors.New("dbPath must not be empty")
	}

	isMemory := trimmed == ":memory:" || strings.HasPrefix(trimmed, "file::memory:")
	var dsn string
	if isMemory {
		dsn = trimmed
	} else {
		if err := os.MkdirAll(filepath.Dir(trimmed), 0o750); err != nil {
			return nil, fmt.Errorf("create SQLite directory: %w", err)
		}
		dsn = trimmed + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	if isMemory {
		db.SetMaxOpenConns(1)
	} else {
		db.SetMaxOpenConns(8)
	}

	pragmas := []string{
		"PRAGMA foreign_keys = ON;",
		"PRAGMA busy_timeout = 5000;",
	}
	if !isMemory {
		pragmas = append(pragmas, "PRAGMA journal_mode = WAL;", "PRAGMA synchronous = NORMAL;")
	}
	for _, p := range pragmas {
		if _, err := db.ExecContext(ctx, p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("apply pragma %q: %w", p, err)
		}
	}

	if _, err := db.ExecContext(ctx, migrationV1SQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate SQLite schema v%d: %w", schemaVersion, err)
	}

	return &Store{db: db}, nil
}

func (s *Store) DB() *sql.DB {
	return s.db
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) withWriteTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
