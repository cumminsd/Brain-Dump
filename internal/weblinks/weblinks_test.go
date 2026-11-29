package weblinks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

const sampleHTML = `<!doctype html><html><head>
<meta charset="utf-8">
<title>  Plain   Title </title>
<meta name="description" content="Plain &amp; simple description">
<meta property="og:title" content="OG Title">
<meta property="og:description" content="OG description">
<link rel="stylesheet" href="/x.css">
<link rel="shortcut icon" href="/static/fav.png">
</head><body><title>ignored</title></body></html>`

func TestParseMetadataPrefersOpenGraph(t *testing.T) {
	m := ParseMetadata([]byte(sampleHTML), "https://example.com/a/b")
	if m.Title != "OG Title" || m.Description != "OG description" {
		t.Fatalf("meta = %+v", m)
	}
	if m.FaviconURL != "https://example.com/static/fav.png" {
		t.Fatalf("favicon = %q", m.FaviconURL)
	}
}

func TestParseMetadataFallsBackToPlainTags(t *testing.T) {
	html := `<head><TITLE>Hello &amp; Bye</TITLE><META NAME="Description" CONTENT='desc "quoted"'></head>`
	m := ParseMetadata([]byte(html), "https://example.com/")
	if m.Title != "Hello & Bye" || m.Description != `desc "quoted"` {
		t.Fatalf("meta = %+v", m)
	}
	if m.FaviconURL != "https://example.com/favicon.ico" {
		t.Fatalf("default favicon = %q", m.FaviconURL)
	}
}

func TestParseMetadataIgnoresBodyAndBoundsLength(t *testing.T) {
	html := `<head></head><body><title>Body</title><meta name="description" content="body"></body>`
	m := ParseMetadata([]byte(html), "https://example.com/")
	if m.Title != "" || m.Description != "" {
		t.Fatalf("body leaked: %+v", m)
	}
	long := `<head><meta name="description" content="` + strings.Repeat("x", 2000) + `"></head>`
	if got := ParseMetadata([]byte(long), "https://e.com/").Description; len([]rune(got)) > 300 {
		t.Fatalf("description not bounded: %d", len(got))
	}
}

func TestParseMetadataRejectsUnsafeFaviconScheme(t *testing.T) {
	html := `<head><link rel="icon" href="javascript:alert(1)"></head>`
	m := ParseMetadata([]byte(html), "https://example.com/")
	if m.FaviconURL != "https://example.com/favicon.ico" {
		t.Fatalf("favicon = %q", m.FaviconURL)
	}
}

func TestIsBlockedIP(t *testing.T) {
	blocked := []string{"127.0.0.1", "::1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254",
		"0.0.0.0", "100.64.0.1", "fe80::1", "fc00::1", "::ffff:127.0.0.1", "224.0.0.1"}
	for _, s := range blocked {
		if !IsBlockedIP(net.ParseIP(s)) {
			t.Errorf("%s should be blocked", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"} {
		if IsBlockedIP(net.ParseIP(s)) {
			t.Errorf("%s should be allowed", s)
		}
	}
}

func TestBlockPrivateHosts(t *testing.T) {
	for _, h := range []string{"127.0.0.1", "[::1]", "::1", "localhost", "foo.localhost", "10.0.0.5", "169.254.169.254"} {
		if err := BlockPrivateHosts(h); !errors.Is(err, ErrBlockedHost) {
			t.Errorf("BlockPrivateHosts(%q) = %v", h, err)
		}
	}
	for _, h := range []string{"example.com", "8.8.8.8"} {
		if err := BlockPrivateHosts(h); err != nil {
			t.Errorf("BlockPrivateHosts(%q) = %v", h, err)
		}
	}
}

func TestFetcherRequiresDeps(t *testing.T) {
	if _, err := NewHTTPFetcher(nil, BlockPrivateHosts, time.Second, 1024); !errors.Is(err, ErrNilHTTPClient) {
		t.Errorf("got %v", err)
	}
	if _, err := NewHTTPFetcher(http.DefaultClient, nil, time.Second, 1024); !errors.Is(err, ErrNilHostGuard) {
		t.Errorf("got %v", err)
	}
	if _, err := NewHTTPFetcher(http.DefaultClient, BlockPrivateHosts, 0, 1024); !errors.Is(err, ErrInvalidLimits) {
		t.Errorf("got %v", err)
	}
}

func allowAll(string) error { return nil }

func TestFetcherBlocksPrivateLiteralsBeforeAnyRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits.Add(1) }))
	defer srv.Close()
	f, _ := NewHTTPFetcher(srv.Client(), BlockPrivateHosts, time.Second, 1024)
	if _, err := f.Fetch(context.Background(), srv.URL); !errors.Is(err, ErrBlockedHost) {
		t.Fatalf("got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatal("request reached server")
	}
}

func TestFetcherBoundsBodyAndChecksContentType(t *testing.T) {
	big := "<head><title>T</title></head>" + strings.Repeat("a", 10_000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
			return
		}
		if r.URL.Path == "/500" {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(big))
	}))
	defer srv.Close()
	f, _ := NewHTTPFetcher(srv.Client(), allowAll, time.Second, 256)

	page, err := f.Fetch(context.Background(), srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.HTML) != 256 {
		t.Fatalf("body len = %d, want 256", len(page.HTML))
	}
	if _, err := f.Fetch(context.Background(), srv.URL+"/json"); !errors.Is(err, ErrNotHTML) {
		t.Errorf("json: %v", err)
	}
	if _, err := f.Fetch(context.Background(), srv.URL+"/500"); !errors.Is(err, ErrBadStatus) {
		t.Errorf("500: %v", err)
	}
}

func TestFetcherEnforcesTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	f, _ := NewHTTPFetcher(srv.Client(), allowAll, 50*time.Millisecond, 1024)
	start := time.Now()
	if _, err := f.Fetch(context.Background(), srv.URL); err == nil {
		t.Fatal("expected timeout")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("timeout not enforced")
	}
}

func TestSafeHTTPClientBlocksLoopbackAtDialTime(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<head><title>x</title></head>"))
	}))
	defer srv.Close()
	// Guard allows the literal, so only the dial-time control can stop the connection.
	f, _ := NewHTTPFetcher(NewSafeHTTPClient(), allowAll, time.Second, 1024)
	if _, err := f.Fetch(context.Background(), srv.URL); err == nil || !strings.Contains(err.Error(), ErrBlockedHost.Error()) {
		t.Fatalf("expected dial-time block, got %v", err)
	}
}

func TestSafeHTTPClientBlocksRedirectToPrivateTarget(t *testing.T) {
	client := NewSafeHTTPClient()
	req, _ := http.NewRequest(http.MethodGet, "http://169.254.169.254/latest", nil)
	if err := client.CheckRedirect(req, nil); !errors.Is(err, ErrBlockedHost) {
		t.Errorf("private redirect: %v", err)
	}
	req, _ = http.NewRequest(http.MethodGet, "file:///etc/passwd", nil)
	if err := client.CheckRedirect(req, nil); !errors.Is(err, ports.ErrDisallowedURLScheme) {
		t.Errorf("scheme redirect: %v", err)
	}
	req, _ = http.NewRequest(http.MethodGet, "https://example.com/", nil)
	via := make([]*http.Request, 5)
	if err := client.CheckRedirect(req, via); !errors.Is(err, ErrTooManyRedirects) {
		t.Errorf("redirect cap: %v", err)
	}
}

type stubFetcher struct {
	page  Page
	err   error
	calls atomic.Int32
}

func (s *stubFetcher) Fetch(_ context.Context, _ string) (Page, error) {
	s.calls.Add(1)
	return s.page, s.err
}

func newService(t *testing.T, f PageFetcher, fs ports.MindFS) *Service {
	t.Helper()
	svc, err := NewService(f, fs)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestNewServiceRequiresDeps(t *testing.T) {
	if _, err := NewService(nil, testkit.NewInMemoryMindFS()); !errors.Is(err, ErrNilFetcher) {
		t.Errorf("got %v", err)
	}
	if _, err := NewService(&stubFetcher{}, nil); !errors.Is(err, ErrNilMindFS) {
		t.Errorf("got %v", err)
	}
}

func TestCardRejectsDisallowedSchemes(t *testing.T) {
	f := &stubFetcher{}
	svc := newService(t, f, testkit.NewInMemoryMindFS())
	for _, u := range []string{"javascript:alert(1)", "file:///etc/passwd", "ftp://x.com", "not a url"} {
		if _, err := svc.Card(context.Background(), u); !errors.Is(err, ports.ErrDisallowedURLScheme) {
			t.Errorf("Card(%q) = %v", u, err)
		}
	}
	if f.calls.Load() != 0 {
		t.Fatal("fetcher invoked for invalid URL")
	}
}

func TestCardFetchesCachesAndServesOffline(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	f := &stubFetcher{page: Page{FinalURL: "https://Example.com/post", HTML: []byte(sampleHTML)}}
	svc := newService(t, f, fs)
	url := "https://Example.com/post"

	card, err := svc.Card(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if card.Title != "OG Title" || card.Domain != "example.com" || card.URL != url || card.Fallback {
		t.Fatalf("card = %+v", card)
	}

	sum := sha256.Sum256([]byte(url))
	cachePath := ".braindump/cache/bookmarks/" + hex.EncodeToString(sum[:]) + ".json"
	if _, err := fs.ReadFile(ctx, cachePath); err != nil {
		t.Fatalf("cache not written at %s: %v", cachePath, err)
	}

	// Go offline: a fresh service sharing only the cache must still render.
	offline := &stubFetcher{err: errors.New("network down")}
	again, err := newService(t, offline, fs).Card(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if again != card {
		t.Fatalf("cached card differs: %+v vs %+v", again, card)
	}
	if offline.calls.Load() != 0 {
		t.Fatal("cache hit still fetched")
	}
}

func TestCardDegradesWhenOfflineWithoutCache(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	f := &stubFetcher{err: errors.New("dial tcp: no route")}
	svc := newService(t, f, fs)
	card, err := svc.Card(ctx, "https://docs.example.org/a/b?q=1")
	if err != nil {
		t.Fatal(err)
	}
	if !card.Fallback || card.Title != "docs.example.org" || card.Domain != "docs.example.org" ||
		card.URL != "https://docs.example.org/a/b?q=1" || !strings.Contains(card.Reason, "no route") {
		t.Fatalf("card = %+v", card)
	}
	if files, _ := fs.ListFiles(ctx); len(files) != 0 {
		t.Fatalf("fallback card was cached: %v", files)
	}
	// Next call retries the network and can recover.
	f.err = nil
	f.page = Page{FinalURL: "https://docs.example.org/a/b?q=1", HTML: []byte(sampleHTML)}
	card, err = svc.Card(ctx, "https://docs.example.org/a/b?q=1")
	if err != nil || card.Fallback || card.Title != "OG Title" {
		t.Fatalf("recovery: %+v %v", card, err)
	}
}

func TestCardSurfacesBlockedHostAndCancellation(t *testing.T) {
	fs := testkit.NewInMemoryMindFS()
	svc := newService(t, &stubFetcher{err: ErrBlockedHost}, fs)
	if _, err := svc.Card(context.Background(), "http://10.0.0.1/admin"); !errors.Is(err, ErrBlockedHost) {
		t.Errorf("blocked: %v", err)
	}
	svc = newService(t, &stubFetcher{err: context.Canceled}, fs)
	if _, err := svc.Card(context.Background(), "https://example.com"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancel: %v", err)
	}
}

func TestCardTreatsCorruptCacheAsMiss(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	url := "https://example.com/"
	sum := sha256.Sum256([]byte(url))
	_ = fs.WriteFileAtomic(ctx, ".braindump/cache/bookmarks/"+hex.EncodeToString(sum[:])+".json", []byte("{not json"), ports.WriteScopeSystem)
	f := &stubFetcher{page: Page{FinalURL: url, HTML: []byte(sampleHTML)}}
	card, err := newService(t, f, fs).Card(ctx, url)
	if err != nil || card.Title != "OG Title" || f.calls.Load() != 1 {
		t.Fatalf("card=%+v err=%v calls=%d", card, err, f.calls.Load())
	}
}
