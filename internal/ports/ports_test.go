package ports_test

import (
	"context"
	"errors"
	"testing"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestMindFS_ConfinementAndProtectedEventsGuard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()

	t.Run("writes and reads regular Note atomically", func(t *testing.T) {
		err := fs.WriteFileAtomic(ctx, "Projects/Project-Alpha.md", []byte("# Alpha\n"), ports.WriteScopeUser)
		if err != nil {
			t.Fatalf("unexpected write error: %v", err)
		}

		got, err := fs.ReadFile(ctx, "Projects/Project-Alpha.md")
		if err != nil {
			t.Fatalf("unexpected read error: %v", err)
		}
		if string(got) != "# Alpha\n" {
			t.Fatalf("got %q, want %q", string(got), "# Alpha\n")
		}
	})

	t.Run("rejects path traversal outside Mind root", func(t *testing.T) {
		err := fs.WriteFileAtomic(ctx, "../escape.md", []byte("bad"), ports.WriteScopeUser)
		if !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Fatalf("expected ErrPathOutsideMind, got %v", err)
		}
	})

	t.Run("blocks direct user writes into guarded events directory", func(t *testing.T) {
		err := fs.WriteFileAtomic(ctx, "events/2026-11-28T10-00-00.md", []byte("event"), ports.WriteScopeUser)
		if !errors.Is(err, ports.ErrProtectedEventsDir) {
			t.Fatalf("expected ErrProtectedEventsDir, got %v", err)
		}
	})

	t.Run("allows EventService scope to write inside guarded events directory", func(t *testing.T) {
		err := fs.WriteFileAtomic(ctx, "events/2026-11-28T10-00-00.md", []byte("# Sync\n"), ports.WriteScopeEventEngine)
		if err != nil {
			t.Fatalf("expected EventEngine write to succeed, got %v", err)
		}
	})
}

func TestBrowserOpener_SchemeAllowlist(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	opener := testkit.NewFakeBrowserOpener()

	if err := opener.OpenURL(ctx, "javascript:alert(1)"); !errors.Is(err, ports.ErrDisallowedURLScheme) {
		t.Fatalf("expected ErrDisallowedURLScheme for javascript URL, got %v", err)
	}
	if err := opener.OpenURL(ctx, "file:///etc/passwd"); !errors.Is(err, ports.ErrDisallowedURLScheme) {
		t.Fatalf("expected ErrDisallowedURLScheme for file URL, got %v", err)
	}
	if err := opener.OpenURL(ctx, "https://gocloud.dev/howto/blob/"); err != nil {
		t.Fatalf("expected https URL to succeed, got %v", err)
	}
	if len(opener.OpenedURLs()) != 1 || opener.OpenedURLs()[0] != "https://gocloud.dev/howto/blob/" {
		t.Fatalf("unexpected opened URLs: %v", opener.OpenedURLs())
	}
}
