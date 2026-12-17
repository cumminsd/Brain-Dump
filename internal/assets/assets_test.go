package assets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func newRouter(t *testing.T) (*Router, *testkit.InMemoryMindFS) {
	t.Helper()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 5, 0, time.UTC))
	r, err := NewRouter(fs, clock)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return r, fs
}

func TestCategoryForExt(t *testing.T) {
	cases := map[string]Category{
		"a.png": CategoryImages, "a.JPG": CategoryImages, "a.jpeg": CategoryImages, "a.gif": CategoryImages,
		"a.webp": CategoryImages, "a.svg": CategoryImages,
		"a.pdf":  CategoryPDFs,
		"a.docx": CategoryWord, "a.doc": CategoryWord,
		"a.xlsx": CategoryExcel, "a.xls": CategoryExcel, "a.csv": CategoryExcel,
		"a.pptx": CategoryPowerPoint, "a.ppt": CategoryPowerPoint,
		"a.opus": CategoryAudio, "a.wav": CategoryAudio, "a.mp3": CategoryAudio, "a.m4a": CategoryAudio,
		"a.zip": CategoryOther, "noext": CategoryOther, "a.": CategoryOther,
	}
	for name, want := range cases {
		if got := CategoryForFilename(name); got != want {
			t.Errorf("CategoryForFilename(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestSanitizeFilename(t *testing.T) {
	cases := map[string]string{
		"Spec Final.PDF":       "Spec-Final.pdf",
		"../../etc/passwd":     "passwd",
		`C:\Users\x\evil.docx`: "evil.docx",
		".hidden.png":          "hidden.png",
		"we!rd*name?.xlsx":     "we-rd-name.xlsx",
		"":                     "file",
		"///":                  "file",
		"résumé.pdf":           "résumé.pdf",
		"multi   space.png":    "multi-space.png",
		"UPPER.JPeG":           "UPPER.jpeg",
		"a\x00b.png":           "a-b.png",
	}
	for in, want := range cases {
		if got := SanitizeFilename(in); got != want {
			t.Errorf("SanitizeFilename(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("a", 500) + ".png"
	if got := SanitizeFilename(long); len([]rune(got)) > 104 || !strings.HasSuffix(got, ".png") {
		t.Errorf("long name not bounded: %d runes", len([]rune(got)))
	}
}

func TestNewRouterRequiresDeps(t *testing.T) {
	if _, err := NewRouter(nil, testkit.NewFixedClock(time.Now())); !errors.Is(err, ErrNilMindFS) {
		t.Errorf("want ErrNilMindFS, got %v", err)
	}
	if _, err := NewRouter(testkit.NewInMemoryMindFS(), nil); !errors.Is(err, ErrNilClock) {
		t.Errorf("want ErrNilClock, got %v", err)
	}
}

func TestRouteWritesIntoCategoryFolder(t *testing.T) {
	r, fs := newRouter(t)
	ctx := context.Background()
	res, err := r.Route(ctx, "Spec Final.pdf", []byte("%PDF-1.7"))
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	if res.RelPath != "assets/pdfs/Spec-Final.pdf" || res.Category != CategoryPDFs || !res.Created {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.LinkMarkdown != "[[assets/pdfs/Spec-Final.pdf]]" || res.EmbedMarkdown != "![[assets/pdfs/Spec-Final.pdf]]" {
		t.Fatalf("unexpected markdown: %+v", res)
	}
	got, err := fs.ReadFile(ctx, res.RelPath)
	if err != nil || string(got) != "%PDF-1.7" {
		t.Fatalf("stored content = %q, %v", got, err)
	}
}

func TestRouteIdempotentForIdenticalContent(t *testing.T) {
	r, _ := newRouter(t)
	ctx := context.Background()
	first, _ := r.Route(ctx, "a.png", []byte("one"))
	second, err := r.Route(ctx, "a.png", []byte("one"))
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	if second.RelPath != first.RelPath || second.Created {
		t.Fatalf("want idempotent reuse, got %+v (first %+v)", second, first)
	}
}

func TestRouteCollisionAppendsShortSHAAndNeverOverwrites(t *testing.T) {
	r, fs := newRouter(t)
	ctx := context.Background()
	if _, err := r.Route(ctx, "a.png", []byte("one")); err != nil {
		t.Fatal(err)
	}
	res, err := r.Route(ctx, "a.png", []byte("two"))
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	sum := sha256.Sum256([]byte("two"))
	want := "assets/images/a-" + hex.EncodeToString(sum[:])[:8] + ".png"
	if res.RelPath != want || !res.Created {
		t.Fatalf("RelPath = %q, want %q (%+v)", res.RelPath, want, res)
	}
	orig, _ := fs.ReadFile(ctx, "assets/images/a.png")
	if string(orig) != "one" {
		t.Fatalf("original overwritten: %q", orig)
	}
	again, err := r.Route(ctx, "a.png", []byte("two"))
	if err != nil || again.RelPath != want || again.Created {
		t.Fatalf("collision route not idempotent: %+v %v", again, err)
	}
}

func TestRouteRejectsEmptyContent(t *testing.T) {
	r, _ := newRouter(t)
	if _, err := r.Route(context.Background(), "a.png", nil); !errors.Is(err, ErrEmptyContent) {
		t.Fatalf("want ErrEmptyContent, got %v", err)
	}
}

func TestRouteHonorsCancelledContext(t *testing.T) {
	r, _ := newRouter(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Route(ctx, "a.png", []byte("x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
}

func TestRoutePastedImageUsesClockTimestamp(t *testing.T) {
	r, _ := newRouter(t)
	res, err := r.RoutePastedImage(context.Background(), []byte("png-bytes"))
	if err != nil {
		t.Fatalf("RoutePastedImage: %v", err)
	}
	if res.RelPath != "assets/images/paste-2026-11-28T14-30-05.png" {
		t.Fatalf("RelPath = %q", res.RelPath)
	}
	if res.EmbedMarkdown != "![[assets/images/paste-2026-11-28T14-30-05.png]]" {
		t.Fatalf("EmbedMarkdown = %q", res.EmbedMarkdown)
	}
}

type fakeOpener struct {
	opened []string
	err    error
}

func (f *fakeOpener) OpenFile(_ context.Context, relPath string) error {
	if f.err != nil {
		return f.err
	}
	f.opened = append(f.opened, relPath)
	return nil
}

func TestExternalOpenerConfinementAndExistence(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	_ = fs.WriteFileAtomic(ctx, "assets/pdfs/a.pdf", []byte("x"), ports.WriteScopeUser)
	_ = fs.WriteFileAtomic(ctx, "assets/other/run.sh", []byte("x"), ports.WriteScopeUser)
	op := &fakeOpener{}
	svc, err := NewExternalOpenService(fs, op)
	if err != nil {
		t.Fatal(err)
	}

	if err := svc.Open(ctx, "assets/pdfs/a.pdf"); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if len(op.opened) != 1 || op.opened[0] != "assets/pdfs/a.pdf" {
		t.Fatalf("opened = %v", op.opened)
	}
	for _, bad := range []string{"../secret.pdf", "/etc/passwd", "assets/../../x", ""} {
		if err := svc.Open(ctx, bad); !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Errorf("Open(%q) = %v, want ErrPathOutsideMind", bad, err)
		}
	}
	if err := svc.Open(ctx, "assets/pdfs/missing.pdf"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Errorf("missing: %v", err)
	}
	if err := svc.Open(ctx, "assets/other/run.sh"); !errors.Is(err, ErrExecutableBlocked) {
		t.Errorf("executable: %v", err)
	}
	for _, name := range []string{"a.py", "a.svg", "a.lnk", "noext", "a.sh.", "a.sh ", "a.zip", "a.PS1"} {
		rel := "assets/other/" + name
		_ = fs.WriteFileAtomic(ctx, rel, []byte("x"), ports.WriteScopeUser)
		if err := svc.Open(ctx, rel); !errors.Is(err, ErrExecutableBlocked) {
			t.Errorf("Open(%q) = %v, want ErrExecutableBlocked", rel, err)
		}
	}

	_ = fs.WriteFileAtomic(ctx, "assets/html/report.html", []byte("<h1>Hi</h1>"), ports.WriteScopeUser)
	if err := svc.Open(ctx, "assets/html/report.html"); err != nil {
		t.Errorf("expected HTML asset to be allowlisted, got %v", err)
	}
	_ = fs.WriteFileAtomic(ctx, "assets/pdfs/B.PDF", []byte("x"), ports.WriteScopeUser)
	if err := svc.Open(ctx, "assets/pdfs/B.PDF"); err != nil {
		t.Errorf("uppercase allowed ext: %v", err)
	}
	if len(op.opened) != 3 {
		t.Fatalf("rejected paths reached opener: %v", op.opened)
	}
}

func TestNewExternalOpenServiceRequiresDeps(t *testing.T) {
	if _, err := NewExternalOpenService(nil, &fakeOpener{}); !errors.Is(err, ErrNilMindFS) {
		t.Errorf("got %v", err)
	}
	if _, err := NewExternalOpenService(testkit.NewInMemoryMindFS(), nil); !errors.Is(err, ErrNilOpener) {
		t.Errorf("got %v", err)
	}
}
