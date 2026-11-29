//go:build perf

package perf_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/todos"
)

func BenchmarkPhase3W2_ParseDocument_200Todos(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("# Large Todo Note\n\n")
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&sb, "- [ ] Task number %d [category:: Eng] [due:: 2026-12-05] [priority:: High]\n", i)
	}
	raw := []byte(sb.String())
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := todos.ParseDocument("notes/large.md", raw)
		if err != nil || len(got) != 200 {
			b.Fatalf("unexpected parse: %v %d", err, len(got))
		}
	}
}

func BenchmarkPhase3W2_ToggleTodo(b *testing.B) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	svc, _ := todos.NewService(fs, clk, bus)

	notePath := "notes/bench.md"
	content := "- [ ] Benchmark toggle [category:: Perf]\n"
	_ = fs.WriteFileAtomic(ctx, notePath, []byte(content), ports.WriteScopeUser)
	parsed, _ := todos.ParseDocument(notePath, []byte(content))
	cur := parsed[0]

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		next, err := svc.ToggleTodo(ctx, todos.ToggleRequest{
			SourcePath:      notePath,
			TodoID:          cur.TodoID,
			LineNumber:      cur.LineNumber,
			LineFingerprint: cur.LineFingerprint,
			Completed:       !cur.Completed,
		})
		if err != nil {
			b.Fatal(err)
		}
		cur = next
	}
}
