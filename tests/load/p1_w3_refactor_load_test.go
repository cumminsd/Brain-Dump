//go:build load

package load_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/refactor"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/updater"
)

func TestLoad_HighVolumeRefactorAndConcurrentBacklinks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()
	svc, err := refactor.NewService(bus)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	var refactorNotifications atomic.Int64
	unsub := bus.Subscribe(refactor.TopicRefactorMoved, func(_ any) {
		refactorNotifications.Add(1)
	})
	defer unsub()

	// Seed 20 people notes, 800 project notes, and 400 events.
	const peopleCount = 20
	const noteCount = 800
	const eventCount = 400

	for p := 0; p < peopleCount; p++ {
		rel := fmt.Sprintf("People/Person-%02d.md", p)
		body := fmt.Sprintf("# Person %02d\n\nMember of [Note 0](../Projects/Note-0000.md).\n", p)
		if err := fs.WriteFileAtomic(ctx, rel, []byte(body), ports.WriteScopeUser); err != nil {
			t.Fatalf("seed person: %v", err)
		}
	}
	for i := 0; i < noteCount; i++ {
		rel := fmt.Sprintf("Projects/Note-%04d.md", i)
		personIdx := i % peopleCount
		body := fmt.Sprintf(
			"# Note %04d\n\nAssigned to [[People/Person-%02d|P%02d]] and [Profile](../People/Person-%02d.md).\n",
			i, personIdx, personIdx, personIdx,
		)
		if err := fs.WriteFileAtomic(ctx, rel, []byte(body), ports.WriteScopeUser); err != nil {
			t.Fatalf("seed note: %v", err)
		}
	}
	for e := 0; e < eventCount; e++ {
		rel := fmt.Sprintf("events/2026-11-28T12-%02d-%02d-%04d.md", (e/60)%60, e%60, e)
		personIdx := e % peopleCount
		body := fmt.Sprintf("---\ntype: event\nlinks: [\"[[People/Person-%02d]]\"]\n---\n\nSync with [[Person-%02d]].\n", personIdx, personIdx)
		if err := fs.WriteFileAtomic(ctx, rel, []byte(body), ports.WriteScopeEventEngine); err != nil {
			t.Fatalf("seed event: %v", err)
		}
	}

	// Move entire People/ subtree to Org/Staff/ while concurrent readers query NoteBacklinks.
	var wg sync.WaitGroup
	errCh := make(chan error, 32)

	for r := 0; r < 12; r++ {
		wg.Add(1)
		go func(readerID int) {
			defer wg.Done()
			for k := 0; k < 10; k++ {
				target := fmt.Sprintf("Projects/Note-%04d.md", (readerID*10+k)%noteCount)
				if _, err := svc.NoteBacklinks(ctx, fs, target); err != nil {
					errCh <- err
					return
				}
			}
		}(r)
	}

	res, err := svc.MoveOrRename(ctx, fs, "People/", "Org/Staff/")
	if err != nil {
		t.Fatalf("MoveOrRename subtree under load: %v", err)
	}
	if len(res.RewrittenFiles) != peopleCount+noteCount+eventCount {
		t.Fatalf("rewritten count = %d, want %d", len(res.RewrittenFiles), peopleCount+noteCount+eventCount)
	}

	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("concurrent NoteBacklinks error: %v", e)
	}

	// Verify backlinks for every relocated person note equal exactly noteCount/peopleCount = 40.
	for p := 0; p < peopleCount; p++ {
		links, err := svc.NoteBacklinks(ctx, fs, fmt.Sprintf("Org/Staff/Person-%02d.md", p))
		if err != nil {
			t.Fatalf("NoteBacklinks Person-%02d: %v", p, err)
		}
		if len(links) != noteCount/peopleCount {
			t.Fatalf("Person-%02d backlinks = %d, want %d", p, len(links), noteCount/peopleCount)
		}
	}

	if got := refactorNotifications.Load(); got != 1 {
		t.Fatalf("notifications = %d, want 1", got)
	}
}

func TestLoad_ConcurrentUpdaterChecksStagesAndStatusReads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	binary := []byte("load-test-signed-binary-v0.3.0")
	sum := sha256.Sum256(binary)
	url := "https://releases.example.com/v0.3.0/braindump"

	m := updater.ReleaseManifest{
		Version:     "v0.3.0",
		PublishedAt: "2026-11-28T15:00:00Z",
		Artifacts: []updater.PlatformArtifact{{
			OS:        "linux",
			Arch:      "amd64",
			URL:       url,
			SHA256:    hex.EncodeToString(sum[:]),
			Signature: ed25519.Sign(priv, binary),
			SizeBytes: int64(len(binary)),
		}},
	}
	raw, _ := json.Marshal(m)
	signed := updater.SignedManifest{RawManifest: raw, Signature: ed25519.Sign(priv, raw)}

	bus := testkit.NewInMemoryEventBus()
	var statusEvents atomic.Int64
	unsub := bus.Subscribe(updater.TopicUpdateStatus, func(_ any) {
		statusEvents.Add(1)
	})
	defer unsub()

	svc, err := updater.NewService(updater.Config{
		CurrentVersion: "v0.1.0",
		PublicKey:      pub,
		StagingDir:     t.TempDir(),
		TargetOS:       "linux",
		TargetArch:     "amd64",
	}, updater.Dependencies{
		ManifestClient: &loadManifestClient{m: signed},
		Downloader:     &loadDownloader{data: binary},
		Applier:        &loadApplier{},
		EventBus:       bus,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	const workers = 24
	var wg sync.WaitGroup
	errCh := make(chan error, workers)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				if id%2 == 0 {
					if _, err := svc.CheckAndStage(ctx); err != nil {
						errCh <- err
						return
					}
				} else {
					_ = svc.CurrentStatus()
				}
			}
		}(w)
	}

	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("concurrent CheckAndStage error: %v", e)
	}

	final := svc.CurrentStatus()
	if final.State != updater.StateReadyToApply {
		t.Fatalf("final state = %q, want %q", final.State, updater.StateReadyToApply)
	}
	if statusEvents.Load() == 0 {
		t.Fatalf("expected non-zero status events")
	}
}

type loadManifestClient struct{ m updater.SignedManifest }

func (c *loadManifestClient) FetchLatestManifest(_ context.Context) (updater.SignedManifest, error) {
	return c.m, nil
}

type loadDownloader struct{ data []byte }

func (d *loadDownloader) DownloadArtifact(_ context.Context, _ string) ([]byte, error) {
	return d.data, nil
}

type loadApplier struct{}

func (a *loadApplier) ApplyStagedBinary(_ context.Context, _ string) error { return nil }
