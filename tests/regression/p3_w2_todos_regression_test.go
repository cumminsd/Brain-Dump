//go:build regression

package regression_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/todos"
)

func TestPhase3W2_Regression_GoldenMarkdownEdgeCases(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	svc, err := todos.NewService(fs, clk, bus)
	if err != nil {
		t.Fatal(err)
	}

	// CRLF + UTF-8 BOM + blockquote + inline code + [[WikiLink]] + fenced code blocks
	notePath := "notes/golden.md"
	raw := "\uFEFF# Golden\r\n" +
		">   - [ ] Check [[Design Doc]] and `[category:: Fake]` [category:: Arch] [custom_tag:: alpha-1]\r\n" +
		"```go\r\n" +
		"- [ ] Not a todo inside go block [category:: Fake]\r\n" +
		"```\r\n" +
		"~~~\r\n" +
		"- [ ] Not a todo inside tilde block [category:: Fake]\r\n" +
		"~~~\r\n"
	if err := fs.WriteFileAtomic(ctx, notePath, []byte(raw), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	parsed, err := todos.ParseDocument(notePath, []byte(raw))
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	if len(parsed) != 1 {
		t.Fatalf("expected 1 todo, got %d: %+v", len(parsed), parsed)
	}
	if parsed[0].Properties["custom_tag"] != "alpha-1" || parsed[0].Category != "Arch" {
		t.Fatalf("unexpected properties: %+v", parsed[0])
	}

	// Toggle must preserve BOM, CRLF, blockquote prefix, inline code, and WikiLink
	updated, err := svc.ToggleTodo(ctx, todos.ToggleRequest{
		SourcePath:      notePath,
		TodoID:          parsed[0].TodoID,
		LineNumber:      parsed[0].LineNumber,
		LineFingerprint: parsed[0].LineFingerprint,
		Completed:       true,
	})
	if err != nil {
		t.Fatalf("ToggleTodo: %v", err)
	}
	after, _ := fs.ReadFile(ctx, notePath)
	s := string(after)
	if !strings.HasPrefix(s, "\uFEFF# Golden\r\n>   - [x] Check [[Design Doc]] and `[category:: Fake]`") {
		t.Fatalf("BOM/CRLF/prefix/inline-code corrupted:\n%q", s)
	}
	if !strings.Contains(s, "[completed:: 2026-11-29]\r\n") {
		t.Fatalf("missing completed property with CRLF:\n%q", s)
	}

	// Stale fingerprint after toggle must return ErrTodoConflict and leave file unchanged
	_, err = svc.ToggleTodo(ctx, todos.ToggleRequest{
		SourcePath:      notePath,
		TodoID:          parsed[0].TodoID,
		LineNumber:      parsed[0].LineNumber,
		LineFingerprint: parsed[0].LineFingerprint, // stale!
		Completed:       false,
	})
	if !errors.Is(err, todos.ErrTodoConflict) {
		t.Fatalf("expected ErrTodoConflict on stale fingerprint, got %v", err)
	}
	afterConflict, _ := fs.ReadFile(ctx, notePath)
	if string(afterConflict) != s {
		t.Fatal("file changed on stale fingerprint conflict")
	}

	// Unchecking with updated fingerprint must succeed cleanly
	unchecked, err := svc.ToggleTodo(ctx, todos.ToggleRequest{
		SourcePath:      notePath,
		TodoID:          updated.TodoID,
		LineNumber:      updated.LineNumber,
		LineFingerprint: updated.LineFingerprint,
		Completed:       false,
	})
	if err != nil || unchecked.Completed {
		t.Fatalf("uncheck failed: %v %+v", err, unchecked)
	}
}
