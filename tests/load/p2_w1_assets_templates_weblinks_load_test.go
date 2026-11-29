//go:build load

package load_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/templates"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/weblinks"
)

func TestPhase2W1_Load_ConcurrentIdenticalAssetRoutes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	router, _ := assets.NewRouter(fs, testkit.NewFixedClock(time.Now()))

	const workers = 64
	var wg sync.WaitGroup
	paths := make([]string, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := router.Route(ctx, "shared.png", []byte("same-bytes"))
			paths[i], errs[i] = res.RelPath, err
		}()
	}
	wg.Wait()
	for i := range paths {
		if errs[i] != nil || paths[i] != "assets/images/shared.png" {
			t.Fatalf("worker %d: %q %v", i, paths[i], errs[i])
		}
	}
	files, _ := fs.ListFiles(ctx)
	if len(files) != 1 {
		t.Fatalf("expected 1 asset, got %d", len(files))
	}
}

func TestPhase2W1_Load_ManyDistinctAssets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	router, _ := assets.NewRouter(fs, testkit.NewFixedClock(time.Now()))
	var wg sync.WaitGroup
	for i := 0; i < 2000; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := router.Route(ctx, fmt.Sprintf("f%d.docx", i%50), []byte(fmt.Sprintf("payload-%d", i))); err != nil {
				t.Errorf("route %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
	files, _ := fs.ListFiles(ctx)
	if len(files) != 2000 {
		t.Fatalf("each distinct payload must persist: got %d files, want 2000", len(files))
	}
}

func TestPhase2W1_Load_ConcurrentMaterializeDoesNotClobber(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	svc, _ := templates.NewService(testkit.NewFixedClock(time.Now()))

	var created atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			note, err := svc.MaterializeUnresolvedLink(ctx, fs, "[[Topics/Hot Link]]", "")
			if err != nil {
				t.Errorf("materialize: %v", err)
				return
			}
			if note.Created {
				created.Add(1)
			}
		}()
	}
	wg.Wait()
	if created.Load() != 1 {
		t.Fatalf("created %d times, want exactly once", created.Load())
	}
}

type countingFetcher struct{ calls atomic.Int32 }

func (f *countingFetcher) Fetch(_ context.Context, u string) (weblinks.Page, error) {
	f.calls.Add(1)
	return weblinks.Page{FinalURL: u, HTML: []byte(`<head><title>T</title></head>`)}, nil
}

func TestPhase2W1_Load_BookmarkCardsAcrossManyURLsAndReaders(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	fetcher := &countingFetcher{}
	svc, _ := weblinks.NewService(fetcher, fs)

	const urls = 300
	warm := func() {
		var wg sync.WaitGroup
		for i := 0; i < urls; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				card, err := svc.Card(ctx, fmt.Sprintf("https://site%d.example.com/p", i))
				if err != nil || card.Title != "T" || card.Fallback {
					t.Errorf("card %d: %+v %v", i, card, err)
				}
			}()
		}
		wg.Wait()
	}
	warm()
	after := fetcher.calls.Load()
	warm() // second pass is fully cached
	if fetcher.calls.Load() != after {
		t.Fatalf("cached pass fetched again: %d -> %d", after, fetcher.calls.Load())
	}
}
