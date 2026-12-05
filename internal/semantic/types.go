package semantic

import "context"

// EmbeddingProvider generates fixed-dimension L2-normalized embeddings for text.
type EmbeddingProvider interface {
	ModelID() string
	Dimensions() int
	Embed(ctx context.Context, text string) ([]float32, error)
}

// Chunk represents a semantic slice of a Markdown document.
type Chunk struct {
	Path       string
	ChunkIndex int
	Heading    string
	Text       string
}

// LexicalHit represents an FTS5 / keyword match from the index.
type LexicalHit struct {
	Path    string
	Title   string
	Snippet string
}

// SemanticHit represents a vector cosine-similarity match.
type SemanticHit struct {
	Path    string
	Title   string
	Snippet string
	Score   float32
}

// SearchResult represents a ranked result after hybrid fusion.
type SearchResult struct {
	Path       string
	Title      string
	Snippet    string
	Score      float64
	Similarity float64
	MatchType  string // "hybrid", "lexical", or "semantic"
}
