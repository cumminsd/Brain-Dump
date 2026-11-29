//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/templates"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/weblinks"
)

func p2w1Clock() *testkit.FixedClock {
	return testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 5, 0, time.UTC))
}

func TestPhase2W1_Integration_AssetRouterOnSandboxedMindFS(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	mindFS, err := localfs.NewSandboxedMindFS(root)
	if err != nil {
		t.Fatal(err)
	}
	router, err := assets.NewRouter(mindFS, p2w1Clock())
	if err != nil {
		t.Fatal(err)
	}

	files := map[string]string{
		"shot.png": "assets/images", "Spec.pdf": "assets/pdfs", "memo.docx": "assets/word",
		"data.csv": "assets/excel", "deck.pptx": "assets/powerpoint", "talk.opus": "assets/audio",
		"archive.zip": "assets/other",
	}
	for name, dir := range files {
		res, err := router.Route(ctx, name, []byte("content-of-"+name))
		if err != nil {
			t.Fatalf("Route(%s): %v", name, err)
		}
		if filepath.Dir(res.RelPath) != dir {
			t.Errorf("%s routed to %s, want %s", name, res.RelPath, dir)
		}
		onDisk, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(res.RelPath)))
		if err != nil || string(onDisk) != "content-of-"+name {
			t.Errorf("%s on disk = %q, %v", name, onDisk, err)
		}
	}

	// Collision preserves the original on disk.
	res, err := router.Route(ctx, "shot.png", []byte("different"))
	if err != nil || res.RelPath == "assets/images/shot.png" {
		t.Fatalf("collision: %+v %v", res, err)
	}
	orig, _ := os.ReadFile(filepath.Join(root, "assets", "images", "shot.png"))
	if !bytes.Equal(orig, []byte("content-of-shot.png")) {
		t.Fatalf("original overwritten: %q", orig)
	}
}

type recordingOpener struct{ opened atomic.Pointer[string] }

func (r *recordingOpener) OpenFile(_ context.Context, rel string) error {
	r.opened.Store(&rel)
	return nil
}

func TestPhase2W1_Integration_ExternalOpenConfinement(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	mindFS, _ := localfs.NewSandboxedMindFS(root)
	router, _ := assets.NewRouter(mindFS, p2w1Clock())
	res, _ := router.Route(ctx, "Spec.pdf", []byte("%PDF"))

	op := &recordingOpener{}
	svc, err := assets.NewExternalOpenService(mindFS, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Open(ctx, res.RelPath); err != nil {
		t.Fatal(err)
	}
	if got := op.opened.Load(); got == nil || *got != res.RelPath {
		t.Fatalf("opened = %v", got)
	}
	if err := svc.Open(ctx, "../outside.pdf"); !errors.Is(err, ports.ErrPathOutsideMind) {
		t.Fatalf("traversal: %v", err)
	}
}

func TestPhase2W1_Integration_MaterializeOnClickWithTemplate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	mindFS, _ := localfs.NewSandboxedMindFS(root)
	svc, err := templates.NewService(p2w1Clock())
	if err != nil {
		t.Fatal(err)
	}
	if err := mindFS.WriteFileAtomic(ctx, "templates/Person.md", []byte("# {{title}}\n_{{datetime}}_\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	names, err := svc.List(ctx, mindFS)
	if err != nil || len(names) != 1 || names[0] != "Person" {
		t.Fatalf("List = %v, %v", names, err)
	}
	// Nothing exists until the click.
	if _, err := os.Stat(filepath.Join(root, "People", "Sara.md")); !os.IsNotExist(err) {
		t.Fatalf("note exists before click: %v", err)
	}
	note, err := svc.MaterializeUnresolvedLink(ctx, mindFS, "[[People/Sara]]", "Person")
	if err != nil || !note.Created {
		t.Fatalf("materialize: %+v %v", note, err)
	}
	disk, _ := os.ReadFile(filepath.Join(root, "People", "Sara.md"))
	if string(disk) != "# Sara\n_2026-11-28T14:30_\n" {
		t.Fatalf("disk = %q", disk)
	}
	if _, err := svc.MaterializeUnresolvedLink(ctx, mindFS, "[[events/2026-11-28T10-00-00]]", ""); !errors.Is(err, ports.ErrProtectedEventsDir) {
		t.Fatalf("events: %v", err)
	}
}

func TestPhase2W1_Integration_BookmarkCardCachedOnDiskThenOffline(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	mindFS, _ := localfs.NewSandboxedMindFS(root)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Go CDK</title><meta name="description" content="Blob storage"><link rel="icon" href="/i.png"></head></html>`))
	}))
	fetcher, _ := weblinks.NewHTTPFetcher(srv.Client(), func(string) error { return nil }, 2*time.Second, 256*1024)
	svc, err := weblinks.NewService(fetcher, mindFS)
	if err != nil {
		t.Fatal(err)
	}

	card, err := svc.Card(ctx, srv.URL+"/docs")
	if err != nil || card.Title != "Go CDK" || card.Description != "Blob storage" || card.FaviconURL != srv.URL+"/i.png" {
		t.Fatalf("card = %+v, %v", card, err)
	}
	cached, _ := filepath.Glob(filepath.Join(root, ".braindump", "cache", "bookmarks", "*.json"))
	if len(cached) != 1 {
		t.Fatalf("cache files = %v", cached)
	}

	srv.Close() // go offline
	again, err := svc.Card(ctx, srv.URL+"/docs")
	if err != nil || again != card {
		t.Fatalf("offline cached = %+v, %v", again, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits = %d", hits.Load())
	}
	uncached, err := svc.Card(ctx, srv.URL+"/never-seen")
	if err != nil || !uncached.Fallback || uncached.Domain == "" {
		t.Fatalf("fallback = %+v, %v", uncached, err)
	}
}

func TestPhase2W1_Integration_DefaultSafeStackBlocksLoopbackServer(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<head><title>secret</title></head>"))
	}))
	defer srv.Close()
	fetcher, _ := weblinks.NewHTTPFetcher(weblinks.NewSafeHTTPClient(), weblinks.BlockPrivateHosts, time.Second, 1024)
	svc, _ := weblinks.NewService(fetcher, testkit.NewInMemoryMindFS())
	if _, err := svc.Card(context.Background(), srv.URL); !errors.Is(err, weblinks.ErrBlockedHost) {
		t.Fatalf("want ErrBlockedHost, got %v", err)
	}
}
