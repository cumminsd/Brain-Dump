package testkit_test

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestInMemoryMindFS_WithClockStampsDeterministicModTime(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	start := time.Date(2026, 1, 28, 12, 0, 0, 0, time.UTC)
	clock := testkit.NewFixedClock(start)
	fs := testkit.NewInMemoryMindFSWithClock(clock)

	if err := fs.WriteFileAtomic(ctx, "a.md", []byte("a"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Hour)
	if err := fs.WriteFileAtomic(ctx, "b.md", []byte("b"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	entries, err := fs.ListFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || !entries[0].ModTime.Equal(start) || !entries[1].ModTime.Equal(start.Add(time.Hour)) {
		t.Fatalf("unexpected mod times: %+v", entries)
	}
}

func TestNewInMemoryMindFS_DefaultsToWallClock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	before := time.Now().UTC().Add(-time.Second)
	if err := fs.WriteFileAtomic(ctx, "a.md", []byte("a"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	entries, _ := fs.ListFiles(ctx)
	if entries[0].ModTime.Before(before) {
		t.Fatalf("mod time %v is not recent", entries[0].ModTime)
	}
}

func TestNewInMemoryMindFSWithClock_NilClockPanics(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic for nil clock")
		}
	}()
	testkit.NewInMemoryMindFSWithClock(nil)
}

func TestInMemoryMindFS_OpenReader(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	if err := fs.WriteFileAtomic(ctx, "a.md", []byte("hello"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	r, err := fs.OpenReader(ctx, "a.md")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, _ := io.ReadAll(r)
	if string(got) != "hello" {
		t.Fatalf("got %q", got)
	}

	if _, err := fs.OpenReader(ctx, "missing.md"); err != ports.ErrFileNotFound {
		t.Fatalf("got %v, want ErrFileNotFound", err)
	}
	if _, err := fs.OpenReader(ctx, "../x"); err != ports.ErrPathOutsideMind {
		t.Fatalf("got %v, want ErrPathOutsideMind", err)
	}
}
