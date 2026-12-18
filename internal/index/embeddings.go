package index

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/darin/braindump/internal/semantic"
)

var (
	indexerLoggerMu sync.RWMutex
	indexerLoggers  = make(map[*Indexer]*slog.Logger)
)

// SetLogger configures an optional structured logger for embedding sync and semantic search.
// Passing nil clears any custom logger and falls back to slog.Default().
func (idx *Indexer) SetLogger(logger *slog.Logger) {
	if idx == nil {
		return
	}
	indexerLoggerMu.Lock()
	if logger == nil {
		delete(indexerLoggers, idx)
	} else {
		indexerLoggers[idx] = logger
	}
	indexerLoggerMu.Unlock()
}

func (idx *Indexer) logger() *slog.Logger {
	if idx != nil {
		indexerLoggerMu.RLock()
		l := indexerLoggers[idx]
		indexerLoggerMu.RUnlock()
		if l != nil {
			return l
		}
	}
	return slog.Default()
}

type sequentialEmbedder interface {
	EmbedSequential(ctx context.Context, text string) ([]float32, error)
}

// ClearEmbeddings deletes cached file_embeddings rows for modelID (or all models if modelID is empty).
func (idx *Indexer) ClearEmbeddings(ctx context.Context, modelID string) error {
	idx.store.writeMu.Lock()
	defer idx.store.writeMu.Unlock()
	trimmed := strings.TrimSpace(modelID)
	if trimmed == "" {
		_, err := idx.store.db.ExecContext(ctx, `DELETE FROM file_embeddings`)
		return err
	}
	_, err := idx.store.db.ExecContext(ctx, `DELETE FROM file_embeddings WHERE model_id = ?`, trimmed)
	return err
}

// SyncEmbeddings updates derived chunk embeddings in file_embeddings for any Markdown file
// whose sha256 or model_id differs from the cached rows.
func (idx *Indexer) SyncEmbeddings(ctx context.Context, provider semantic.EmbeddingProvider) (int, error) {
	return idx.SyncEmbeddingsWithProgress(ctx, provider, nil)
}

// SyncEmbeddingsWithProgress updates derived chunk embeddings and invokes onProgress(completed, total)
// initially and after each committed batch.
func (idx *Indexer) SyncEmbeddingsWithProgress(
	ctx context.Context,
	provider semantic.EmbeddingProvider,
	onProgress func(completed, total int),
) (int, error) {
	return idx.syncEmbeddingsWithProgressThreshold(ctx, provider, 2*time.Second, onProgress)
}

func (idx *Indexer) syncEmbeddingsWithProgressThreshold(
	ctx context.Context,
	provider semantic.EmbeddingProvider,
	slowFileThreshold time.Duration,
	onProgress func(completed, total int),
) (int, error) {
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

	var totalFiles int
	if cntErr := idx.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM files WHERE kind IN ('note', 'event')`).Scan(&totalFiles); cntErr != nil {
		return 0, cntErr
	}

	if len(stale) == 0 {
		return 0, nil
	}
	alreadyIndexed := totalFiles - len(stale)
	if alreadyIndexed < 0 {
		alreadyIndexed = 0
		totalFiles = len(stale)
	}
	if onProgress != nil {
		onProgress(alreadyIndexed, totalFiles)
	}

	type encodedChunk struct {
		chunkIndex int
		snippet    string
		vector     []byte
	}
	type encodedFile struct {
		path    string
		sha256  string
		chunks  []encodedChunk
		skipped bool
	}

	embedFn := provider.Embed
	workers := 1
	if seq, ok := provider.(sequentialEmbedder); ok {
		embedFn = seq.EmbedSequential
		procs := runtime.GOMAXPROCS(0)
		workers = procs / 2
		if workers < 2 {
			workers = 2
		}
		if workers > 6 {
			workers = 6
		}
		if procs < workers {
			workers = procs
		}
		if len(stale) < workers {
			workers = len(stale)
		}
	}

	workerCtx, cancelWorkers := context.WithCancel(ctx)
	defer cancelWorkers()

	jobs := make(chan fileRow, len(stale))
	for _, f := range stale {
		jobs <- f
	}
	close(jobs)

	results := make(chan encodedFile, workers*2)
	var errMu sync.Mutex
	var firstErr error
	setErr := func(e error) {
		if e == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = e
			cancelWorkers()
		}
		errMu.Unlock()
	}

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			withLowPriorityThread(func() {
				for f := range jobs {
					if workerCtx.Err() != nil {
						setErr(workerCtx.Err())
						return
					}
					var stage atomic.Int32 // 0 = read, 1 = embed
					var slowTimer *time.Timer
					if slowFileThreshold > 0 {
						filePath := f.path
						slowTimer = time.AfterFunc(slowFileThreshold, func() {
							stageName := "read"
							if stage.Load() == 1 {
								stageName = "embed"
							}
							idx.logger().Warn("embedding sync slow file", "path", filePath, "modelId", modelID, "stage", stageName, "elapsed", slowFileThreshold)
						})
					}
					stopSlowTimer := func() {
						if slowTimer != nil {
							slowTimer.Stop()
						}
					}
					raw, readErr := idx.mindFS.ReadFile(workerCtx, f.path)
					if readErr != nil {
						stopSlowTimer()
						if workerCtx.Err() != nil {
							setErr(workerCtx.Err())
							return
						}
						idx.logger().Warn("embedding sync skipped unreadable file", "path", f.path, "modelId", modelID, "error", readErr)
						select {
						case results <- encodedFile{path: f.path, sha256: f.sha256, skipped: true}:
						case <-workerCtx.Done():
							setErr(workerCtx.Err())
							return
						}
						continue
					}
					stage.Store(1)
					chunks := semantic.ChunkMarkdown(f.path, string(raw), 800)
					const maxEmbeddingChunksPerFile = 16
					if len(chunks) > maxEmbeddingChunksPerFile {
						chunks = chunks[:maxEmbeddingChunksPerFile]
					}
					encoded := make([]encodedChunk, 0, len(chunks))
					for _, ch := range chunks {
						input := ch.Text
						if ch.Heading != "" {
							input = ch.Heading + "\n" + ch.Text
						}
						vec, embErr := embedFn(workerCtx, input)
						if embErr != nil {
							stopSlowTimer()
							setErr(embErr)
							return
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
					stopSlowTimer()
					select {
					case results <- encodedFile{path: f.path, sha256: f.sha256, chunks: encoded}:
					case <-workerCtx.Done():
						setErr(workerCtx.Err())
						return
					}
					runtime.Gosched()
				}
			})
		}()
	}

	go func() {
		wg.Wait()
		close(results)
	}()

	const commitBatchSize = 5
	batch := make([]encodedFile, 0, commitBatchSize)
	updatedFiles := 0
	processedFiles := 0

	flushBatch := func() error {
		if len(batch) == 0 {
			return nil
		}
		idx.store.writeMu.Lock()
		defer idx.store.writeMu.Unlock()

		// Persist already-computed embeddings even if ctx was canceled (e.g. paused for sync)
		// so resume continues from the committed progress instead of repeating work.
		writeCtx := context.WithoutCancel(ctx)
		tx, txErr := idx.store.db.BeginTx(writeCtx, nil)
		if txErr != nil {
			return txErr
		}
		delStmt, err := tx.PrepareContext(writeCtx, `DELETE FROM file_embeddings WHERE path = ?`)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		insStmt, err := tx.PrepareContext(writeCtx, `INSERT INTO file_embeddings(path, chunk_index, sha256, model_id, snippet, vector) VALUES (?, ?, ?, ?, ?, ?)`)
		if err != nil {
			_ = delStmt.Close()
			_ = tx.Rollback()
			return err
		}
		batchUpdated := 0
		for _, ef := range batch {
			if ef.skipped {
				continue
			}
			batchUpdated++
			if _, delErr := delStmt.ExecContext(writeCtx, ef.path); delErr != nil {
				_ = delStmt.Close()
				_ = insStmt.Close()
				_ = tx.Rollback()
				return delErr
			}
			if len(ef.chunks) == 0 {
				// Record a sentinel row for empty/whitespace-only files so they are not repeatedly re-scanned as stale.
				if _, insErr := insStmt.ExecContext(writeCtx, ef.path, -1, ef.sha256, modelID, "", []byte{}); insErr != nil {
					_ = delStmt.Close()
					_ = insStmt.Close()
					_ = tx.Rollback()
					return insErr
				}
				continue
			}
			for _, ec := range ef.chunks {
				if _, insErr := insStmt.ExecContext(writeCtx, ef.path, ec.chunkIndex, ef.sha256, modelID, ec.snippet, ec.vector); insErr != nil {
					_ = delStmt.Close()
					_ = insStmt.Close()
					_ = tx.Rollback()
					return insErr
				}
			}
		}
		_ = delStmt.Close()
		_ = insStmt.Close()
		if commitErr := tx.Commit(); commitErr != nil {
			return commitErr
		}
		updatedFiles += batchUpdated
		processedFiles += len(batch)
		batch = batch[:0]
		if onProgress != nil {
			onProgress(alreadyIndexed+processedFiles, totalFiles)
		}
		return nil
	}

	for {
		var (
			ef encodedFile
			ok bool
		)
		if len(batch) > 0 {
			select {
			case ef, ok = <-results:
				if !ok {
					goto doneResults
				}
			default:
				if flushErr := flushBatch(); flushErr != nil {
					cancelWorkers()
					for range results {
					}
					return updatedFiles, flushErr
				}
				continue
			}
		} else {
			ef, ok = <-results
			if !ok {
				break
			}
		}
		batch = append(batch, ef)
		if len(batch) >= commitBatchSize {
			if flushErr := flushBatch(); flushErr != nil {
				cancelWorkers()
				for range results {
				}
				return updatedFiles, flushErr
			}
		}
	}
doneResults:
	if flushErr := flushBatch(); flushErr != nil {
		return updatedFiles, flushErr
	}

	errMu.Lock()
	errOut := firstErr
	errMu.Unlock()
	if errOut != nil {
		return updatedFiles, errOut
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
		SELECT fe.path, COALESCE(f.title, ''), fe.snippet, fe.vector
		FROM file_embeddings fe
		LEFT JOIN files f ON f.path = fe.path
		WHERE fe.model_id = ? AND fe.chunk_index >= 0
	`, provider.ModelID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	bestByPath := make(map[string]semantic.SemanticHit)
	for rows.Next() {
		var p, title, snippet string
		var blob []byte
		if scanErr := rows.Scan(&p, &title, &snippet, &blob); scanErr != nil {
			return nil, scanErr
		}
		score, decErr := semantic.CosineSimilarityBlob(qVec, blob)
		if decErr != nil {
			idx.logger().Warn("semantic search skipped corrupt vector", "path", p, "modelId", provider.ModelID(), "error", decErr)
			continue
		}
		if cur, exists := bestByPath[p]; !exists || score > cur.Score {
			bestByPath[p] = semantic.SemanticHit{
				Path:    p,
				Title:   title,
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
	const minSemanticScore float32 = 0.36
	cutoff := minSemanticScore
	if rel := out[0].Score * 0.75; rel > cutoff {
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
