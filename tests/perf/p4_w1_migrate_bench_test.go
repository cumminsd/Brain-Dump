//go:build perf

package perf_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/migrate"
	"github.com/darin/braindump/internal/testkit"
)

func BenchmarkPhase4_MigrateScanVault(b *testing.B) {
	ctx := context.Background()
	vault := b.TempDir()
	for i := 0; i < 20; i++ {
		day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format("2006-01-02")
		p := filepath.Join(vault, "Daily Notes", day+".md")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatal(err)
		}
		body := fmt.Sprintf("# %s\n\n### [[Projects/Alpha]] 10:00 - Meeting %02d\nNotes.\n", day, i)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			b.Fatal(err)
		}
	}

	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	eventSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		b.Fatal(err)
	}
	migSvc, err := migrate.NewService(eventSvc, clock)
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := migSvc.Scan(ctx, vault, "BenchMind"); err != nil {
			b.Fatal(err)
		}
	}
}
