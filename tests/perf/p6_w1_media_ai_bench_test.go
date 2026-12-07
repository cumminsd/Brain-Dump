//go:build perf

package perf_test

import (
	"fmt"
	"testing"

	"github.com/darin/braindump/internal/semantic"
)

func BenchmarkPhase6_SemanticChunkAndRRF(b *testing.B) {
	doc := "# Architecture\n\nSection one content about local-first storage.\n\n## Search\n\nHybrid search fuses FTS5 and MiniLM embeddings.\n"
	lex := make([]semantic.LexicalHit, 50)
	sem := make([]semantic.SemanticHit, 50)
	for i := 0; i < 50; i++ {
		p := fmt.Sprintf("Notes/doc-%02d.md", i)
		lex[i] = semantic.LexicalHit{Path: p, Title: p, Snippet: "s"}
		sem[i] = semantic.SemanticHit{Path: p, Title: p, Snippet: "s", Score: 0.85}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = semantic.ChunkMarkdown("Notes/arch.md", doc, 200)
		_ = semantic.ReciprocalRankFusion(lex, sem, 10)
	}
}
