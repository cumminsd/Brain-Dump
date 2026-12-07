package semantic

import (
	"encoding/binary"
	"errors"
	"math"
	"sort"
)

// ErrInvalidVectorBlob indicates a serialized vector BLOB has an invalid byte length.
var ErrInvalidVectorBlob = errors.New("semantic: invalid vector blob length")

// CosineSimilarity computes the cosine similarity between two equal-length vectors.
func CosineSimilarity(a, b []float32) float32 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		fa := float64(a[i])
		fb := float64(b[i])
		dot += fa * fb
		normA += fa * fa
		normB += fb * fb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return float32(dot / (math.Sqrt(normA) * math.Sqrt(normB)))
}

// CosineSimilarityBlob computes the cosine similarity between query vector a and a
// little-endian float32 BLOB without allocating a decoded []float32 slice.
func CosineSimilarityBlob(a []float32, blob []byte) (float32, error) {
	if len(blob) == 0 || len(blob)%4 != 0 {
		return 0, ErrInvalidVectorBlob
	}
	n := len(blob) / 4
	if len(a) == 0 || len(a) != n {
		return 0, nil
	}
	var dot, normA, normB float64
	for i := 0; i < n; i++ {
		fa := float64(a[i])
		fb := float64(math.Float32frombits(binary.LittleEndian.Uint32(blob[i*4:])))
		dot += fa * fb
		normA += fa * fa
		normB += fb * fb
	}
	if normA == 0 || normB == 0 {
		return 0, nil
	}
	return float32(dot / (math.Sqrt(normA) * math.Sqrt(normB))), nil
}

// EncodeVector serializes a float32 slice as little-endian bytes for SQLite BLOB storage.
func EncodeVector(v []float32) []byte {
	out := make([]byte, len(v)*4)
	for i, val := range v {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(val))
	}
	return out
}

// DecodeVector deserializes a little-endian float32 BLOB.
func DecodeVector(b []byte) ([]float32, error) {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil, ErrInvalidVectorBlob
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out, nil
}

// ReciprocalRankFusion merges lexical and semantic hits using RRF (k = 60).
func ReciprocalRankFusion(lexical []LexicalHit, semantic []SemanticHit, limit int) []SearchResult {
	const (
		rrfK           = 60.0
		lexicalWeight  = 2.0
		semanticWeight = 1.0
	)
	type entry struct {
		result     SearchResult
		hasLexical bool
		hasSem     bool
	}
	byPath := make(map[string]*entry, len(lexical)+len(semantic))

	for rank, hit := range lexical {
		e, ok := byPath[hit.Path]
		if !ok {
			e = &entry{result: SearchResult{Path: hit.Path, Title: hit.Title, Snippet: hit.Snippet}}
			byPath[hit.Path] = e
		}
		e.hasLexical = true
		e.result.Score += lexicalWeight / (rrfK + float64(rank+1))
		if e.result.Snippet == "" {
			e.result.Snippet = hit.Snippet
		}
	}

	for rank, hit := range semantic {
		e, ok := byPath[hit.Path]
		if !ok {
			e = &entry{result: SearchResult{Path: hit.Path, Title: hit.Title, Snippet: hit.Snippet}}
			byPath[hit.Path] = e
		}
		e.hasSem = true
		e.result.Score += semanticWeight / (rrfK + float64(rank+1))
		e.result.Similarity = float64(hit.Score)
		if e.result.Title == "" {
			e.result.Title = hit.Title
		}
		if e.result.Snippet == "" {
			e.result.Snippet = hit.Snippet
		}
	}

	out := make([]SearchResult, 0, len(byPath))
	for _, e := range byPath {
		switch {
		case e.hasLexical && e.hasSem:
			e.result.MatchType = "hybrid"
		case e.hasSem:
			e.result.MatchType = "semantic"
		default:
			e.result.MatchType = "lexical"
		}
		out = append(out, e.result)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Path < out[j].Path
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}
