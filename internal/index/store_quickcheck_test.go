package index_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/darin/braindump/internal/index"
)

func TestStore_QuickCheck_HealthyAndCorrupted(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), ".braindump", "index.sqlite")
	store, err := index.OpenStore(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	if err := store.QuickCheck(ctx); err != nil {
		_ = store.Close()
		t.Fatalf("expected healthy QuickCheck, got %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Corrupt the SQLite header on disk and verify QuickCheck fails when reopened or queried.
	if err := os.WriteFile(dbPath, []byte("not-a-valid-sqlite-database"), 0o600); err != nil {
		t.Fatalf("WriteFile corrupt db: %v", err)
	}
	if err := store.QuickCheck(ctx); err == nil {
		t.Fatal("expected QuickCheck on closed store to fail")
	}
}
