//go:build perf

package perf_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func BenchmarkPhase3W1_StreamEventBufferDelta(b *testing.B) {
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	svc, _ := events.NewService(clk, bus)

	raw := `---
type: event
id: evt_bench
created_at: 2026-11-28T14:30:00Z
title: Architecture Review
links:
  - "[[Projects/Alpha]]"
  - "[[People/Sarah]]"
---

Discussed [[Projects/Beta]] and [[Projects/Gamma]] with [[People/Alex]].
`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.StreamEventBufferDelta(ctx, "events/2026-11-28T14-30-00.md", raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPhase3W1_ReconcileNoteFooter_100Events(b *testing.B) {
	clk := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	svc, _ := events.NewService(clk, bus)

	refs := make([]events.LinkedEventRef, 100)
	base := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	for i := range refs {
		ts := base.Add(time.Duration(i) * time.Hour)
		refs[i] = events.LinkedEventRef{
			RelPath:    fmt.Sprintf("events/%s.md", ts.Format("2006-01-02T15-04-05")),
			OccurredAt: ts,
			Title:      fmt.Sprintf("Sync %d", i),
		}
	}
	note := "# Project Alpha\n\nBody text.\n"

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = svc.ReconcileNoteFooter(note, refs)
	}
}

func BenchmarkPhase3W1_RescheduleEvent_500Backlinks(b *testing.B) {
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	svc, _ := events.NewService(clk, bus)

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		fs := testkit.NewInMemoryMindFSWithClock(clk)
		_ = fs.WriteFileAtomic(ctx, "events/2026-11-28T14-30-00.md", []byte("---\ntype: event\nid: evt_1\ncreated_at: 2026-11-28T14:30:00Z\ntitle: Sync\n---\n\nBody\n"), ports.WriteScopeEventEngine)
		for j := 0; j < 500; j++ {
			note := fmt.Sprintf("# Note %d\n\n<!-- braindump:events:start -->\n## Events\n\n- [[events/2026-11-28T14-30-00|2026-11-28 14:30 — Sync]]\n<!-- braindump:events:end -->\n", j)
			_ = fs.WriteFileAtomic(ctx, fmt.Sprintf("Notes/N%03d.md", j), []byte(note), ports.WriteScopeUser)
		}
		b.StartTimer()

		if _, err := svc.RescheduleEvent(ctx, fs, "events/2026-11-28T14-30-00.md", time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)); err != nil {
			b.Fatal(err)
		}
	}
}
