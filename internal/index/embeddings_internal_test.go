package index

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type slowWarningEmbedder struct {
	delay time.Duration
}

func (s *slowWarningEmbedder) ModelID() string { return "test-slow-warn" }
func (s *slowWarningEmbedder) Dimensions() int { return 3 }
func (s *slowWarningEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	return s.EmbedSequential(ctx, text)
}
func (s *slowWarningEmbedder) EmbedSequential(ctx context.Context, _ string) ([]float32, error) {
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return []float32{1, 0, 0}, nil
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestSyncEmbeddingsWithProgress_LogsSlowFileWarning(t *testing.T) {
	t.Parallel()
	bg := context.Background()
	fs := testkit.NewInMemoryMindFS()
	if err := fs.WriteFileAtomic(bg, "notes/slow.md", []byte("# Slow\n\nBody text.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	clock := testkit.NewFixedClock(time.Date(2026, 12, 18, 14, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	store, err := OpenStore(bg, filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	idx, err := NewIndexer(IndexerDeps{Store: store, MindFS: fs, EventBus: bus, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	var logOut syncBuffer
	idx.SetLogger(slog.New(slog.NewTextHandler(&logOut, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer idx.SetLogger(nil)

	if _, err := idx.IndexAll(bg); err != nil {
		t.Fatal(err)
	}

	if _, err := idx.syncEmbeddingsWithProgressThreshold(bg, &slowWarningEmbedder{delay: 40 * time.Millisecond}, 10*time.Millisecond, nil); err != nil {
		t.Fatalf("syncEmbeddingsWithProgressThreshold: %v", err)
	}

	logs := logOut.String()
	if !strings.Contains(logs, "embedding sync slow file") || !strings.Contains(logs, "notes/slow.md") || !strings.Contains(logs, "embed") {
		t.Fatalf("expected slow-file warning log with path and stage, got: %s", logs)
	}
}
