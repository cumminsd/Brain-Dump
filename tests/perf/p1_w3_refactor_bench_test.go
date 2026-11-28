//go:build perf

package perf_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/refactor"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/updater"
)

func seedMindWithReferencingFiles(tb testing.TB, count int) *testkit.InMemoryMindFS {
	tb.Helper()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()

	if err := fs.WriteFileAtomic(ctx, "People/Sara.md", []byte("# Sara\n\nEngineering lead for [Alpha](../Projects/Note-0000.md).\n"), ports.WriteScopeUser); err != nil {
		tb.Fatalf("seed Sara.md: %v", err)
	}

	half := count / 2
	for i := 0; i < half; i++ {
		notePath := fmt.Sprintf("Projects/Note-%04d.md", i)
		body := fmt.Sprintf(
			"# Project Note %d\n\nCollaborating with [[People/Sara|Sara]], [[Sara#Bio]], and [Sara Profile](../People/Sara.md).\n\n```md\n[[People/Sara]]\n```\n",
			i,
		)
		if err := fs.WriteFileAtomic(ctx, notePath, []byte(body), ports.WriteScopeUser); err != nil {
			tb.Fatalf("seed %s: %v", notePath, err)
		}
	}
	for i := half; i < count; i++ {
		evPath := fmt.Sprintf("events/2026-11-28T10-%02d-%02d-%04d.md", (i/60)%60, i%60, i)
		body := fmt.Sprintf(
			"---\ntype: event\nlinks:\n  - \"[[People/Sara]]\"\n---\n\n# Event %d\n\nAction items reviewed with [[People/Sara]].\n",
			i,
		)
		if err := fs.WriteFileAtomic(ctx, evPath, []byte(body), ports.WriteScopeEventEngine); err != nil {
			tb.Fatalf("seed %s: %v", evPath, err)
		}
	}
	return fs
}

func BenchmarkRefactor_MoveOrRename_500ReferencingFiles(b *testing.B) {
	ctx := context.Background()
	svc, err := refactor.NewService(testkit.NewInMemoryEventBus())
	if err != nil {
		b.Fatalf("NewService: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		fs := seedMindWithReferencingFiles(b, 500)
		b.StartTimer()

		res, err := svc.MoveOrRename(ctx, fs, "People/Sara.md", "Coworkers/Sarah-Chen.md")
		if err != nil {
			b.Fatalf("MoveOrRename: %v", err)
		}
		if len(res.RewrittenFiles) != 501 {
			b.Fatalf("rewritten = %d, want 501", len(res.RewrittenFiles))
		}
	}
}

func BenchmarkRefactor_MoveOrRename_1000ReferencingFiles(b *testing.B) {
	ctx := context.Background()
	svc, err := refactor.NewService(testkit.NewInMemoryEventBus())
	if err != nil {
		b.Fatalf("NewService: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		fs := seedMindWithReferencingFiles(b, 1000)
		b.StartTimer()

		res, err := svc.MoveOrRename(ctx, fs, "People/Sara.md", "Coworkers/Sarah-Chen.md")
		if err != nil {
			b.Fatalf("MoveOrRename: %v", err)
		}
		if len(res.RewrittenFiles) != 1001 {
			b.Fatalf("rewritten = %d, want 1001", len(res.RewrittenFiles))
		}
	}
}

func BenchmarkRefactor_NoteBacklinks_1000Files(b *testing.B) {
	ctx := context.Background()
	fs := seedMindWithReferencingFiles(b, 1000)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		links, err := refactor.NoteBacklinks(ctx, fs, "People/Sara.md")
		if err != nil {
			b.Fatalf("NoteBacklinks: %v", err)
		}
		if len(links) != 500 {
			b.Fatalf("backlinks = %d, want 500", len(links))
		}
	}
}

func BenchmarkUpdater_VerifyAndStage(b *testing.B) {
	ctx := context.Background()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	payload := make([]byte, 64*1024)
	_, _ = rand.Read(payload)
	sum := sha256.Sum256(payload)
	url := "https://releases.example.com/v0.2.0/braindump"

	manifest := updater.ReleaseManifest{
		Version:     "v0.2.0",
		PublishedAt: "2026-11-28T12:00:00Z",
		Artifacts: []updater.PlatformArtifact{{
			OS:        "linux",
			Arch:      "amd64",
			URL:       url,
			SHA256:    hex.EncodeToString(sum[:]),
			Signature: ed25519.Sign(priv, payload),
			SizeBytes: int64(len(payload)),
		}},
	}
	raw, _ := json.Marshal(manifest)
	signed := updater.SignedManifest{RawManifest: raw, Signature: ed25519.Sign(priv, raw)}

	stagingDir := b.TempDir()
	svc, err := updater.NewService(updater.Config{
		CurrentVersion: "v0.1.0",
		PublicKey:      pub,
		StagingDir:     stagingDir,
		TargetOS:       "linux",
		TargetArch:     "amd64",
	}, updater.Dependencies{
		ManifestClient: &perfManifestClient{m: signed},
		Downloader:     &perfDownloader{data: payload},
		Applier:        &perfApplier{},
		EventBus:       testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		b.Fatalf("NewService: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.CheckAndStage(ctx); err != nil {
			b.Fatalf("CheckAndStage: %v", err)
		}
	}
}

func TestPerf_MoveOrRename_1000ReferencingFiles_BudgetUnder150ms(t *testing.T) {
	ctx := context.Background()
	fs := seedMindWithReferencingFiles(t, 1000)
	svc, err := refactor.NewService(testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	start := time.Now()
	res, err := svc.MoveOrRename(ctx, fs, "People/Sara.md", "Org/Coworkers/Sarah-Chen.md")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("MoveOrRename failed: %v", err)
	}
	if len(res.RewrittenFiles) != 1001 {
		t.Fatalf("rewritten %d files, want 1001", len(res.RewrittenFiles))
	}

	t.Logf("Rewrote 1,000 referencing files + moved note in %v (budget <150ms)", elapsed)
	if elapsed >= 150*time.Millisecond {
		t.Fatalf("1,000-file Mind link rewrite took %v, exceeds 150ms budget", elapsed)
	}
}

type perfManifestClient struct{ m updater.SignedManifest }

func (c *perfManifestClient) FetchLatestManifest(_ context.Context) (updater.SignedManifest, error) {
	return c.m, nil
}

type perfDownloader struct{ data []byte }

func (d *perfDownloader) DownloadArtifact(_ context.Context, _ string) ([]byte, error) {
	return d.data, nil
}

type perfApplier struct{}

func (a *perfApplier) ApplyStagedBinary(_ context.Context, _ string) error { return nil }
