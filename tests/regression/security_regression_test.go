//go:build regression

package regression_test

import (
	"context"
	"errors"
	"testing"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/ports"
)

func TestSecurityRegression_PathTraversalAndEventsVariants(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mindFS, err := localfs.NewSandboxedMindFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewSandboxedMindFS: %v", err)
	}

	traversalInputs := []string{
		"../secret.md",
		"Projects/../../outside.md",
		"/etc/passwd",
		"\\..\\windows-escape.md",
	}
	for _, badPath := range traversalInputs {
		if err := mindFS.WriteFileAtomic(ctx, badPath, []byte("x"), ports.WriteScopeUser); !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Errorf("path %q: expected ErrPathOutsideMind, got %v", badPath, err)
		}
	}

	protectedInputs := []string{
		"events/2026-11-28T10-00-00.md",
		"./events/nested/sneaky.md",
		"Projects/../events/2026-11-28T10-00-00.md",
	}
	for _, evPath := range protectedInputs {
		if err := mindFS.WriteFileAtomic(ctx, evPath, []byte("x"), ports.WriteScopeUser); !errors.Is(err, ports.ErrProtectedEventsDir) {
			t.Errorf("path %q: expected ErrProtectedEventsDir, got %v", evPath, err)
		}
	}
}
