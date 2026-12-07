//go:build regression

package regression_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ai"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/semantic"
	"github.com/darin/braindump/internal/testkit"
)

type regAIProvider struct{}

func (regAIProvider) Complete(_ context.Context, _ ai.CompletionRequest) (ai.CompletionResponse, error) {
	return ai.CompletionResponse{Text: "rewritten line", Model: "fake"}, nil
}

type regWebFetcher struct {
	called bool
}

func (f *regWebFetcher) Fetch(_ context.Context, _ string) (string, error) {
	f.called = true
	return "should never be reached", nil
}

func TestPhase6_Regression_AIRewriteReadOnlyAndSSRFGuardAndChunker(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	if err := fs.WriteFileAtomic(ctx, "Notes/orig.md", []byte("original line"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	fetcher := &regWebFetcher{}
	svc, err := ai.NewService(ai.Deps{
		Provider:   regAIProvider{},
		MindFS:     fs,
		Clock:      clock,
		WebFetcher: fetcher,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Rewrite must not mutate MindFS.
	if _, err := svc.Rewrite(ctx, ai.RewriteRequest{Text: "original line", Instruction: "tighten"}); err != nil {
		t.Fatalf("Rewrite: %v", err)
	}
	got, err := fs.ReadFile(ctx, "Notes/orig.md")
	if err != nil || string(got) != "original line" {
		t.Fatalf("Rewrite mutated MindFS: got %q, err=%v", string(got), err)
	}

	// Research with metadata SSRF URL must fail fast before calling WebFetcher.
	_, err = svc.Research(ctx, ai.ResearchRequest{
		Prompt:         "Check metadata",
		TargetNotePath: "Notes/research.md",
		WebURLs:        []string{"http://169.254.169.254/latest/meta-data/"},
	})
	if !errors.Is(err, ports.ErrDisallowedURLHost) {
		t.Fatalf("expected ErrDisallowedURLHost, got %v", err)
	}
	if fetcher.called {
		t.Fatal("WebFetcher should not be called for disallowed SSRF URL")
	}

	// ChunkMarkdown must skip frontmatter, fenced code, and event footers.
	md := "---\ntitle: Test\n---\n# Real Heading\nReal body.\n```go\nfunc secretCode() {}\n```\n<!-- braindump:events:start -->\n## Events\n- [[events/2026-12-01T10-00-00]]\n<!-- braindump:events:end -->\n"
	chunks := semantic.ChunkMarkdown("Notes/test.md", md, 500)
	if len(chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d: %+v", len(chunks), chunks)
	}
	if strings.Contains(chunks[0].Text, "title: Test") ||
		strings.Contains(chunks[0].Text, "secretCode") ||
		strings.Contains(chunks[0].Text, "events/2026-12-01") {
		t.Fatalf("chunker leaked excluded block: %q", chunks[0].Text)
	}
}
