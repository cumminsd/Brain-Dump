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

const schemaVersion = 2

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

CREATE TABLE IF NOT EXISTS file_embeddings (
	path TEXT NOT NULL REFERENCES files(path) ON DELETE CASCADE,
	chunk_index INTEGER NOT NULL,
	sha256 TEXT NOT NULL,
	model_id TEXT NOT NULL,
	snippet TEXT NOT NULL DEFAULT '',
	vector BLOB NOT NULL,
	PRIMARY KEY (path, chunk_index)
);
CREATE INDEX IF NOT EXISTS idx_file_embeddings_model ON file_embeddings(model_id);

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
		return nil, fmt.Errorf("migrate SQLite schema v1: %w", err)
	}

	var currentVersion int
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 1) FROM schema_migrations`).Scan(&currentVersion); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("read schema version: %w", err)
	}
	if currentVersion < 2 {
		const migrationV2SQL = `
ALTER TABLE files ADD COLUMN category TEXT NOT NULL DEFAULT '';
ALTER TABLE files ADD COLUMN aliases_json TEXT NOT NULL DEFAULT '[]';
UPDATE files SET mtime_unix_ns = 0;
INSERT OR IGNORE INTO schema_migrations(version) VALUES (2);
`
		if _, err := db.ExecContext(ctx, migrationV2SQL); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("migrate SQLite schema v%d: %w", schemaVersion, err)
		}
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

// QuickCheck runs SQLite's fast structural integrity check on the open database.
func (s *Store) QuickCheck(ctx context.Context) error {
	if s == nil || s.db == nil {
		return errors.New("index store is not open")
	}
	var result string
	if err := s.db.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&result); err != nil {
		return fmt.Errorf("sqlite quick_check: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("sqlite quick_check failed: %s", result)
	}
	return nil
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
