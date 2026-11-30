package migrate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type listErrMindFS struct {
	*testkit.InMemoryMindFS
}

func (f *listErrMindFS) ListFiles(_ context.Context) ([]ports.FileEntry, error) {
	return nil, errors.New("disk list error")
}

func TestVerifyMigration_FailureModes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("missing asset and checksum mismatch", func(t *testing.T) {
		fs := testkit.NewInMemoryMindFS()
		if err := fs.WriteFileAtomic(ctx, "assets/images/pic.png", []byte("actual"), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
		wrongSum := sha256.Sum256([]byte("expected"))
		report, err := verifyMigration(ctx, fs, nil, nil, map[string]string{
			"assets/images/pic.png":     hex.EncodeToString(wrongSum[:]),
			"assets/images/missing.png": "deadbeef",
		}, 0)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if report.Passed || len(report.ChecksumMismatches) != 2 || len(report.FailureReasons) != 2 {
			t.Fatalf("expected 2 checksum/read failures, got %+v", report)
		}
	})

	t.Run("broken asset/event links and todo mismatch", func(t *testing.T) {
		fs := testkit.NewInMemoryMindFS()
		if err := fs.WriteFileAtomic(ctx, "notes/a.md", []byte("[[assets/images/missing.png]] [[events/2026-01-01T09-00]]\n- [ ] Only one\n"), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
		report, err := verifyMigration(ctx, fs, nil, []string{"notes/a.md"}, map[string]string{}, 2)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if report.Passed {
			t.Fatal("expected Passed=false")
		}
		if len(report.BrokenLinks) != 2 {
			t.Fatalf("expected 2 broken links, got %+v", report.BrokenLinks)
		}
		if report.ExpectedTodos != 2 || report.PreservedTodos != 1 {
			t.Fatalf("expected ExpectedTodos=2 PreservedTodos=1, got %+v", report)
		}
		if !strings.Contains(strings.Join(report.FailureReasons, "\n"), "todo count mismatch") {
			t.Fatalf("expected todo count mismatch reason, got %+v", report.FailureReasons)
		}
	})

	t.Run("propagates ListFiles error instead of swallowing", func(t *testing.T) {
		fs := &listErrMindFS{InMemoryMindFS: testkit.NewInMemoryMindFS()}
		if _, err := verifyMigration(ctx, fs, nil, nil, map[string]string{}, 0); err == nil {
			t.Fatal("expected ListFiles error to propagate")
		}
	})
}
