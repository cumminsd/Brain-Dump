//go:build perf

package perf_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/templates"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/weblinks"
)

func BenchmarkPhase2W1_AssetRoute(b *testing.B) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	router, _ := assets.NewRouter(fs, testkit.NewFixedClock(time.Now()))
	payload := bytes.Repeat([]byte("x"), 64*1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Distinct names so each iteration exercises the create path.
		if _, err := router.Route(ctx, fmt.Sprintf("doc-%d.pdf", i), payload); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPhase2W1_SanitizeFilename(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = assets.SanitizeFilename("Screenshot 2026-11-28 at 2.30.05 PM (final)!.PNG")
	}
}

func BenchmarkPhase2W1_TemplateRender(b *testing.B) {
	svc, _ := templates.NewService(testkit.NewFixedClock(time.Now()))
	tpl := strings.Repeat("# {{title}}\nCreated {{datetime}} on {{date}} at {{time}}\n", 50)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = svc.Render(tpl, "Sara Chen")
	}
}

func BenchmarkPhase2W1_MaterializeUnresolvedLink(b *testing.B) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	svc, _ := templates.NewService(testkit.NewFixedClock(time.Now()))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.MaterializeUnresolvedLink(ctx, fs, fmt.Sprintf("[[People/P%d]]", i), ""); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPhase2W1_ParseMetadata256KB(b *testing.B) {
	doc := []byte(`<html><head><title>T</title><meta property="og:description" content="D"><link rel="icon" href="/i.png"></head><body>` +
		strings.Repeat("<p>filler paragraph</p>", 12_000) + `</body></html>`)
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = weblinks.ParseMetadata(doc, "https://example.com/")
	}
}

type benchFetcher struct{}

func (benchFetcher) Fetch(context.Context, string) (weblinks.Page, error) {
	return weblinks.Page{}, nil
}

func BenchmarkPhase2W1_BookmarkCacheHit(b *testing.B) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	svc, _ := weblinks.NewService(benchFetcher{}, fs)
	if _, err := svc.Card(ctx, "https://example.com/a"); err != nil {
		b.Fatal(err)
	}
	// benchFetcher returns an empty page which is cached as a (domain-titled) card.
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.Card(ctx, "https://example.com/a"); err != nil {
			b.Fatal(err)
		}
	}
}
