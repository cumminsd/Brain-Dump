package index

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/darin/braindump/internal/semantic"
)

// SyncEmbeddings updates derived chunk embeddings in file_embeddings for any Markdown file
// whose sha256 or model_id differs from the cached rows.
func (idx *Indexer) SyncEmbeddings(ctx context.Context, provider semantic.EmbeddingProvider) (int, error) {
	if provider == nil {
		return 0, errors.New("index: embedding provider is required")
	}
	modelID := provider.ModelID()

	type fileRow struct {
		path   string
		sha256 string
	}
	rows, err := idx.store.db.QueryContext(ctx, `
		SELECT f.path, f.sha256
		FROM files f
		WHERE f.kind IN ('note', 'event')
		  AND NOT EXISTS (
			SELECT 1 FROM file_embeddings fe
			WHERE fe.path = f.path AND fe.sha256 = f.sha256 AND fe.model_id = ?
		  )
	`, modelID)
	if err != nil {
		return 0, err
	}
	var stale []fileRow
	for rows.Next() {
		var r fileRow
		if scanErr := rows.Scan(&r.path, &r.sha256); scanErr != nil {
			_ = rows.Close()
			return 0, scanErr
		}
		stale = append(stale, r)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	_ = rows.Close()

	updatedFiles := 0
	for _, f := range stale {
		if ctx.Err() != nil {
			return updatedFiles, ctx.Err()
		}
		raw, readErr := idx.mindFS.ReadFile(ctx, f.path)
		if readErr != nil {
			continue
		}
		chunks := semantic.ChunkMarkdown(f.path, string(raw), 800)
		type encodedChunk struct {
			chunkIndex int
			snippet    string
			vector     []byte
		}
		encoded := make([]encodedChunk, 0, len(chunks))
		for _, ch := range chunks {
			input := ch.Text
			if ch.Heading != "" {
				input = ch.Heading + "\n" + ch.Text
			}
			vec, embErr := provider.Embed(ctx, input)
			if embErr != nil {
				return updatedFiles, embErr
			}
			snippet := ch.Text
			if len(snippet) > 160 {
				snippet = strings.TrimSpace(snippet[:160]) + "..."
			}
			encoded = append(encoded, encodedChunk{
				chunkIndex: ch.ChunkIndex,
				snippet:    snippet,
				vector:     semantic.EncodeVector(vec),
			})
		}

		idx.store.writeMu.Lock()
		tx, txErr := idx.store.db.BeginTx(ctx, nil)
		if txErr != nil {
			idx.store.writeMu.Unlock()
			return updatedFiles, txErr
		}
		if _, delErr := tx.ExecContext(ctx, `DELETE FROM file_embeddings WHERE path = ?`, f.path); delErr != nil {
			_ = tx.Rollback()
			idx.store.writeMu.Unlock()
			return updatedFiles, delErr
		}
		for _, ec := range encoded {
			if _, insErr := tx.ExecContext(
				ctx,
				`INSERT INTO file_embeddings(path, chunk_index, sha256, model_id, snippet, vector) VALUES (?, ?, ?, ?, ?, ?)`,
				f.path, ec.chunkIndex, f.sha256, modelID, ec.snippet, ec.vector,
			); insErr != nil {
				_ = tx.Rollback()
				idx.store.writeMu.Unlock()
				return updatedFiles, insErr
			}
		}
		if commitErr := tx.Commit(); commitErr != nil {
			idx.store.writeMu.Unlock()
			return updatedFiles, commitErr
		}
		idx.store.writeMu.Unlock()
		updatedFiles++
	}
	return updatedFiles, nil
}

// SearchSemantic embeds query and ranks cached file_embeddings chunks by cosine similarity.
func (idx *Indexer) SearchSemantic(ctx context.Context, provider semantic.EmbeddingProvider, query string, limit int) ([]semantic.SemanticHit, error) {
	if provider == nil {
		return nil, errors.New("index: embedding provider is required")
	}
	if strings.TrimSpace(query) == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	qVec, err := provider.Embed(ctx, query)
	if err != nil {
		return nil, err
	}

	rows, err := idx.store.db.QueryContext(ctx, `
		SELECT path, snippet, vector
		FROM file_embeddings
		WHERE model_id = ?
	`, provider.ModelID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	bestByPath := make(map[string]semantic.SemanticHit)
	for rows.Next() {
		var p, snippet string
		var blob []byte
		if scanErr := rows.Scan(&p, &snippet, &blob); scanErr != nil {
			return nil, scanErr
		}
		vec, decErr := semantic.DecodeVector(blob)
		if decErr != nil {
			continue
		}
		score := semantic.CosineSimilarity(qVec, vec)
		if cur, exists := bestByPath[p]; !exists || score > cur.Score {
			bestByPath[p] = semantic.SemanticHit{
				Path:    p,
				Snippet: snippet,
				Score:   score,
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]semantic.SemanticHit, 0, len(bestByPath))
	for _, hit := range bestByPath {
		out = append(out, hit)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Path < out[j].Path
	})
	if len(out) == 0 {
		return nil, nil
	}
	const minSemanticScore float32 = 0.22
	cutoff := minSemanticScore
	if rel := out[0].Score * 0.65; rel > cutoff {
		cutoff = rel
	}
	filtered := out[:0]
	for _, hit := range out {
		if hit.Score >= cutoff {
			filtered = append(filtered, hit)
		}
	}
	out = filtered
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
