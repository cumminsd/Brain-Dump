package index

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/darin/braindump/internal/mdmeta"
	"github.com/darin/braindump/internal/ports"
)

// Indexer synchronizes Mind files into SQLite + FTS5 and exposes graph, timeline, todo, and search queries.
type Indexer struct {
	store    *Store
	mindFS   ports.MindFS
	clock    ports.Clock
	eventBus ports.WindowEventBus
}

func NewIndexer(deps IndexerDeps) (*Indexer, error) {
	if deps.Store == nil {
		return nil, errors.New("Store dependency is required")
	}
	if deps.MindFS == nil {
		return nil, errors.New("MindFS dependency is required")
	}
	if deps.Clock == nil {
		return nil, errors.New("Clock dependency is required")
	}
	if deps.EventBus == nil {
		return nil, errors.New("EventBus dependency is required")
	}
	return &Indexer{
		store:    deps.Store,
		mindFS:   deps.MindFS,
		clock:    deps.Clock,
		eventBus: deps.EventBus,
	}, nil
}

func (idx *Indexer) Store() *Store {
	return idx.store
}

func shouldSkipIndexPath(relPath string) bool {
	clean := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/"), "./")
	if clean == "" || clean == "." {
		return true
	}
	if clean == ".braindump" || strings.HasPrefix(clean, ".braindump/") {
		return true
	}
	if clean == "templates" || strings.HasPrefix(clean, "templates/") {
		return true
	}
	if ports.IsTransientLockFile(clean) {
		return true
	}
	base := path.Base(clean)
	return strings.HasPrefix(base, ".")
}

type preparedItem struct {
	path          string
	kind          FileKind
	assetCategory string
	title         string
	category      string
	aliasesJSON   string
	sha256Hex     string
	mtimeUnixNs   int64
	sizeBytes     int64
	ftsBody       string
	doc           *ParsedDocument
	diagnostic    *DiagnosticAlert
}

func (idx *Indexer) prepareEntry(ctx context.Context, relPath string, modTime time.Time) (*preparedItem, bool, error) {
	clean, err := ports.NormalizeMindPath(relPath, ports.WriteScopeSystem, false)
	if err != nil {
		return nil, false, err
	}
	if shouldSkipIndexPath(clean) {
		return nil, true, nil
	}

	mtimeNs := modTime.UnixNano()
	if mtimeNs <= 0 {
		mtimeNs = idx.clock.Now().UnixNano()
	}

	inEvents := clean == "events" || strings.HasPrefix(clean, "events/")
	isAsset := !inEvents && (strings.HasPrefix(clean, "assets/") || !strings.EqualFold(path.Ext(clean), ".md"))
	if isAsset {
		// Binary assets are only hashed, never parsed: stream them instead of loading into RAM.
		hash, sizeBytes, err := hashFile(ctx, idx.mindFS, clean)
		if err != nil {
			return nil, false, err
		}
		base := path.Base(clean)
		return &preparedItem{
			path:          clean,
			kind:          KindAsset,
			assetCategory: mdmeta.ClassifyAssetCategory(clean),
			title:         base,
			sha256Hex:     hash,
			mtimeUnixNs:   mtimeNs,
			sizeBytes:     sizeBytes,
			ftsBody:       base,
		}, false, nil
	}

	raw, err := idx.mindFS.ReadFile(ctx, clean)
	if err != nil {
		return nil, false, err
	}
	hash := sha256Hex(raw)
	sizeBytes := int64(len(raw))

	// Check guarded events/ directory strictly before indexing.
	if clean == "events" || strings.HasPrefix(clean, "events/") {
		if _, _, ok := ParseEventFilename(clean); !ok {
			return &preparedItem{
				path: clean,
				diagnostic: &DiagnosticAlert{
					Path:       clean,
					Reason:     "stray or malformed file in protected events/ directory (expected events/YYYY-MM-DDTHH-mm-ss.md)",
					DetectedAt: idx.clock.Now(),
				},
			}, false, nil
		}
		doc, err := ParseMarkdown(clean, raw)
		if err != nil {
			return nil, false, err
		}
		return &preparedItem{
			path:        clean,
			kind:        KindEvent,
			title:       doc.Title,
			category:    doc.Frontmatter.Category,
			aliasesJSON: encodeAliasesJSON(doc.Frontmatter.Aliases),
			sha256Hex:   hash,
			mtimeUnixNs: mtimeNs,
			sizeBytes:   sizeBytes,
			ftsBody:     doc.SearchBody,
			doc:         doc,
		}, false, nil
	}

	doc, err := ParseMarkdown(clean, raw)
	if err != nil {
		return nil, false, err
	}
	return &preparedItem{
		path:        clean,
		kind:        KindNote,
		title:       doc.Title,
		category:    doc.Frontmatter.Category,
		aliasesJSON: encodeAliasesJSON(doc.Frontmatter.Aliases),
		sha256Hex:   hash,
		mtimeUnixNs: mtimeNs,
		sizeBytes:   sizeBytes,
		ftsBody:     doc.SearchBody,
		doc:         doc,
	}, false, nil
}

// readerMindFS is implemented by MindFS adapters that can stream a file without loading it fully.
type readerMindFS interface {
	OpenReader(ctx context.Context, relPath string) (io.ReadCloser, error)
}

// statMindFS is an optional MindFS capability that returns file metadata without walking the Mind.
type statMindFS interface {
	Stat(ctx context.Context, relPath string) (ports.FileEntry, error)
}

// hashFile returns the SHA-256 and size of relPath, streaming when the MindFS supports it.
func hashFile(ctx context.Context, fs ports.MindFS, relPath string) (string, int64, error) {
	if rfs, ok := fs.(readerMindFS); ok {
		rc, err := rfs.OpenReader(ctx, relPath)
		if err != nil {
			return "", 0, err
		}
		defer rc.Close()
		h := sha256.New()
		n, err := io.Copy(h, rc)
		if err != nil {
			return "", 0, err
		}
		return hex.EncodeToString(h.Sum(nil)), n, nil
	}
	data, err := fs.ReadFile(ctx, relPath)
	if err != nil {
		return "", 0, err
	}
	return sha256Hex(data), int64(len(data)), nil
}

type txStmts struct {
	delFile     *sql.Stmt
	delFTS      *sql.Stmt
	delEvents   *sql.Stmt
	delLinks    *sql.Stmt
	delExtLinks *sql.Stmt
	delTodos    *sql.Stmt
	delTags     *sql.Stmt
	insFile     *sql.Stmt
	insFTS      *sql.Stmt
	insEvent    *sql.Stmt
	insLink     *sql.Stmt
	insExtLink  *sql.Stmt
	insTodo     *sql.Stmt
	insTag      *sql.Stmt
}

func prepareTxStmts(ctx context.Context, tx *sql.Tx) (*txStmts, func(), error) {
	queries := []string{
		`DELETE FROM files WHERE path = ?`,
		`DELETE FROM files_fts WHERE path = ?`,
		`DELETE FROM events WHERE path = ?`,
		`DELETE FROM links WHERE source_path = ?`,
		`DELETE FROM external_links WHERE source_path = ?`,
		`DELETE FROM todos WHERE source_path = ?`,
		`DELETE FROM file_tags WHERE path = ?`,
		`INSERT INTO files(path, kind, asset_category, title, category, aliases_json, sha256, mtime_unix_ns, size_bytes) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(path) DO UPDATE SET kind=excluded.kind, asset_category=excluded.asset_category, title=excluded.title, category=excluded.category, aliases_json=excluded.aliases_json, sha256=excluded.sha256, mtime_unix_ns=excluded.mtime_unix_ns, size_bytes=excluded.size_bytes`,
		`INSERT INTO files_fts(path, title, body) VALUES (?, ?, ?)`,
		`INSERT INTO events(path, event_id, occurred_at_iso, event_date, audio_asset_path) VALUES (?, ?, ?, ?, ?)`,
		`INSERT INTO links(source_path, target_path, is_embed, line_number) VALUES (?, ?, ?, ?)`,
		`INSERT INTO external_links(source_path, url, domain, label, is_bookmark_card, line_number) VALUES (?, ?, ?, ?, ?, ?)`,
		`INSERT INTO todos(todo_id, source_path, line_number, line_fingerprint, completed, body, category, due_date, properties_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		`INSERT OR IGNORE INTO file_tags(path, tag) VALUES (?, ?)`,
	}
	stmts := make([]*sql.Stmt, 0, len(queries))
	closeAll := func() {
		for _, st := range stmts {
			_ = st.Close()
		}
	}
	for _, q := range queries {
		st, err := tx.PrepareContext(ctx, q)
		if err != nil {
			closeAll()
			return nil, nil, err
		}
		stmts = append(stmts, st)
	}
	return &txStmts{
		delFile:     stmts[0],
		delFTS:      stmts[1],
		delEvents:   stmts[2],
		delLinks:    stmts[3],
		delExtLinks: stmts[4],
		delTodos:    stmts[5],
		delTags:     stmts[6],
		insFile:     stmts[7],
		insFTS:      stmts[8],
		insEvent:    stmts[9],
		insLink:     stmts[10],
		insExtLink:  stmts[11],
		insTodo:     stmts[12],
		insTag:      stmts[13],
	}, closeAll, nil
}

func writePreparedItem(ctx context.Context, st *txStmts, item *preparedItem) error {
	if _, err := st.delFTS.ExecContext(ctx, item.path); err != nil {
		return err
	}
	if _, err := st.delEvents.ExecContext(ctx, item.path); err != nil {
		return err
	}
	if _, err := st.delLinks.ExecContext(ctx, item.path); err != nil {
		return err
	}
	if _, err := st.delExtLinks.ExecContext(ctx, item.path); err != nil {
		return err
	}
	if _, err := st.delTodos.ExecContext(ctx, item.path); err != nil {
		return err
	}
	if _, err := st.delTags.ExecContext(ctx, item.path); err != nil {
		return err
	}
	aliasesJSON := item.aliasesJSON
	if aliasesJSON == "" {
		aliasesJSON = "[]"
	}
	if _, err := st.insFile.ExecContext(
		ctx,
		item.path,
		string(item.kind),
		item.assetCategory,
		item.title,
		item.category,
		aliasesJSON,
		item.sha256Hex,
		item.mtimeUnixNs,
		item.sizeBytes,
	); err != nil {
		return err
	}
	if _, err := st.insFTS.ExecContext(ctx, item.path, item.title, item.ftsBody); err != nil {
		return err
	}

	if item.doc == nil {
		return nil
	}

	if item.kind == KindEvent && item.doc.EventMeta != nil {
		em := item.doc.EventMeta
		if _, err := st.insEvent.ExecContext(ctx, item.path, em.EventID, em.OccurredAtISO, em.EventDate, em.AudioAssetPath); err != nil {
			return err
		}
	}

	for _, l := range item.doc.Links {
		isEmbed := 0
		if l.IsEmbed {
			isEmbed = 1
		}
		if _, err := st.insLink.ExecContext(ctx, item.path, l.TargetPath, isEmbed, l.LineNumber); err != nil {
			return err
		}
	}

	for _, ext := range item.doc.ExternalLinks {
		isCard := 0
		if ext.IsBookmarkCard {
			isCard = 1
		}
		if _, err := st.insExtLink.ExecContext(ctx, item.path, ext.URL, ext.Domain, ext.Label, isCard, ext.LineNumber); err != nil {
			return err
		}
	}

	for _, td := range item.doc.Todos {
		comp := 0
		if td.Completed {
			comp = 1
		}
		if _, err := st.insTodo.ExecContext(
			ctx,
			td.TodoID,
			item.path,
			td.LineNumber,
			td.LineFingerprint,
			comp,
			td.Body,
			td.Category,
			td.DueDate,
			td.PropertiesJSON,
		); err != nil {
			return err
		}
	}

	for _, tag := range item.doc.Tags {
		if _, err := st.insTag.ExecContext(ctx, item.path, tag); err != nil {
			return err
		}
	}

	return nil
}

// IndexAll scans the entire Mind, parses files concurrently across CPU cores, and commits all index tables in a batch transaction.
// Files whose (mtime, size) match their existing index row are skipped.
func (idx *Indexer) IndexAll(ctx context.Context) (*IndexStats, error) {
	return idx.indexAll(ctx, false)
}

// IndexAllForce is IndexAll without the unchanged-file skip: every file is re-read and re-parsed.
func (idx *Indexer) IndexAllForce(ctx context.Context) (*IndexStats, error) {
	return idx.indexAll(ctx, true)
}

type fileSignature struct {
	mtimeUnixNs int64
	sizeBytes   int64
}

func (idx *Indexer) loadFileSignatures(ctx context.Context) (map[string]fileSignature, error) {
	rows, err := idx.store.db.QueryContext(ctx, `SELECT path, mtime_unix_ns, size_bytes FROM files`)
	if err != nil {
		return nil, fmt.Errorf("load indexed file signatures: %w", err)
	}
	defer rows.Close()
	out := make(map[string]fileSignature)
	for rows.Next() {
		var p string
		var sig fileSignature
		if err := rows.Scan(&p, &sig.mtimeUnixNs, &sig.sizeBytes); err != nil {
			return nil, err
		}
		out[p] = sig
	}
	return out, rows.Err()
}

func (idx *Indexer) indexAll(ctx context.Context, force bool) (*IndexStats, error) {
	start := idx.clock.Now()
	entries, err := idx.mindFS.ListFiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Mind files: %w", err)
	}

	var known map[string]fileSignature
	if !force {
		if known, err = idx.loadFileSignatures(ctx); err != nil {
			return nil, err
		}
	}

	skipped := 0
	filtered := make([]ports.FileEntry, 0, len(entries))
	presentOnDisk := make(map[string]bool, len(entries))
	for _, e := range entries {
		if shouldSkipIndexPath(e.RelPath) {
			continue
		}
		clean, normErr := ports.NormalizeMindPath(e.RelPath, ports.WriteScopeSystem, false)
		if normErr != nil {
			continue
		}
		presentOnDisk[clean] = true
		e.RelPath = clean
		if sig, ok := known[clean]; ok && e.ModTime.UnixNano() > 0 &&
			sig.mtimeUnixNs == e.ModTime.UnixNano() && sig.sizeBytes == e.SizeBytes {
			skipped++
			continue
		}
		filtered = append(filtered, e)
	}

	workers := runtime.GOMAXPROCS(0)
	if workers < 2 {
		workers = 2
	}
	if len(filtered) < workers {
		workers = maxInt(1, len(filtered))
	}

	results := make([]*preparedItem, len(filtered))
	errCh := make(chan error, 1)
	jobCh := make(chan int, len(filtered))
	for i := range filtered {
		jobCh <- i
	}
	close(jobCh)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idxPos := range jobCh {
				entry := filtered[idxPos]
				item, skipped, prepErr := idx.prepareEntry(ctx, entry.RelPath, entry.ModTime)
				if prepErr != nil {
					if errors.Is(prepErr, ports.ErrFileNotFound) {
						continue
					}
					select {
					case errCh <- prepErr:
					default:
					}
					return
				}
				if !skipped && item != nil {
					results[idxPos] = item
				}
			}
		}()
	}
	wg.Wait()

	select {
	case prepErr := <-errCh:
		return nil, prepErr
	default:
	}

	stats := &IndexStats{FilesSkipped: skipped}
	var alerts []DiagnosticAlert

	hasPrepared := false
	for _, item := range results {
		if item != nil {
			hasPrepared = true
			break
		}
	}
	hasStale := false
	if !force {
		for p := range known {
			if !presentOnDisk[p] {
				hasStale = true
				break
			}
		}
	}

	if force || hasPrepared || hasStale {
		err = idx.store.withWriteTx(ctx, func(tx *sql.Tx) error {
			rows, err := tx.QueryContext(ctx, `SELECT path FROM files`)
			if err != nil {
				return err
			}
			var stalePaths []string
			for rows.Next() {
				var p string
				if err := rows.Scan(&p); err != nil {
					_ = rows.Close()
					return err
				}
				if !presentOnDisk[p] {
					stalePaths = append(stalePaths, p)
				}
			}
			if err := rows.Close(); err != nil {
				return err
			}

			stmts, closeStmts, err := prepareTxStmts(ctx, tx)
			if err != nil {
				return err
			}
			defer closeStmts()

			for _, stale := range stalePaths {
				if _, err := stmts.delFile.ExecContext(ctx, stale); err != nil {
					return err
				}
				if _, err := stmts.delFTS.ExecContext(ctx, stale); err != nil {
					return err
				}
				stats.FilesRemoved++
			}

			for _, item := range results {
				if item == nil {
					continue
				}
				if item.diagnostic != nil {
					alerts = append(alerts, *item.diagnostic)
					stats.Diagnostics++
					if _, err := stmts.delFile.ExecContext(ctx, item.path); err != nil {
						return err
					}
					if _, err := stmts.delFTS.ExecContext(ctx, item.path); err != nil {
						return err
					}
					continue
				}

				if err := writePreparedItem(ctx, stmts, item); err != nil {
					return err
				}

				stats.FilesIndexed++
				switch item.kind {
				case KindNote:
					stats.NotesCount++
				case KindEvent:
					stats.EventsCount++
				case KindAsset:
					stats.AssetsCount++
				}
				if item.doc != nil {
					stats.LinksCount += len(item.doc.Links)
					stats.TodosCount += len(item.doc.Todos)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	for _, alert := range alerts {
		idx.eventBus.Emit(TopicIndexDiagnostic, alert)
	}

	stats.ElapsedMillis = idx.clock.Now().Sub(start).Milliseconds()
	return stats, nil
}

// IndexFile incrementally indexes a single created or updated Mind file.
func (idx *Indexer) IndexFile(ctx context.Context, relPath string) (*IndexDelta, error) {
	if shouldSkipIndexPath(relPath) {
		return nil, nil
	}
	cleanRel := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/"), "./")
	modTime := idx.clock.Now()
	if sfs, ok := idx.mindFS.(statMindFS); ok {
		entry, statErr := sfs.Stat(ctx, relPath)
		if statErr != nil {
			if errors.Is(statErr, ports.ErrFileNotFound) {
				return idx.RemoveFile(ctx, relPath)
			}
		} else if entry.ModTime.UnixNano() > 0 {
			modTime = entry.ModTime
			var knownMtime, knownSize int64
			if qErr := idx.store.db.QueryRowContext(
				ctx,
				`SELECT mtime_unix_ns, size_bytes FROM files WHERE path = ?`,
				cleanRel,
			).Scan(&knownMtime, &knownSize); qErr == nil &&
				knownMtime == entry.ModTime.UnixNano() &&
				knownSize == entry.SizeBytes {
				return nil, nil
			}
		}
	}
	item, skipped, err := idx.prepareEntry(ctx, relPath, modTime)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			return idx.RemoveFile(ctx, relPath)
		}
		return nil, err
	}
	if skipped || item == nil {
		return nil, nil
	}
	if item.diagnostic != nil {
		if err := idx.store.withWriteTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `DELETE FROM files WHERE path = ?`, item.path); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `DELETE FROM files_fts WHERE path = ?`, item.path)
			return err
		}); err != nil {
			return nil, fmt.Errorf("purge diagnostic file %s: %w", item.path, err)
		}
		idx.eventBus.Emit(TopicIndexDiagnostic, *item.diagnostic)
		return nil, nil
	}

	if err := idx.store.withWriteTx(ctx, func(tx *sql.Tx) error {
		stmts, closeStmts, prepErr := prepareTxStmts(ctx, tx)
		if prepErr != nil {
			return prepErr
		}
		defer closeStmts()
		return writePreparedItem(ctx, stmts, item)
	}); err != nil {
		return nil, err
	}

	delta := &IndexDelta{
		Path:       item.path,
		Action:     DeltaUpserted,
		Kind:       item.kind,
		Title:      item.title,
		OccurredAt: idx.clock.Now(),
	}
	if item.doc != nil {
		delta.OutgoingLinks = len(item.doc.Links)
		delta.TodosCount = len(item.doc.Todos)
	}
	return delta, nil
}

// RemoveFile incrementally purges a deleted file and its cascaded rows from SQLite and FTS5.
func (idx *Indexer) RemoveFile(ctx context.Context, relPath string) (*IndexDelta, error) {
	if shouldSkipIndexPath(relPath) {
		return nil, nil
	}
	clean, err := ports.NormalizeMindPath(relPath, ports.WriteScopeSystem, false)
	if err != nil {
		return nil, err
	}

	var affected int64
	err = idx.store.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, execErr := tx.ExecContext(ctx, `DELETE FROM files WHERE path = ?`, clean)
		if execErr != nil {
			return execErr
		}
		affected, _ = res.RowsAffected()
		if _, execErr := tx.ExecContext(ctx, `DELETE FROM files_fts WHERE path = ?`, clean); execErr != nil {
			return execErr
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, nil
	}
	return &IndexDelta{
		Path:       clean,
		Action:     DeltaRemoved,
		OccurredAt: idx.clock.Now(),
	}, nil
}

func buildSafeFTSQuery(raw string) string {
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, `"`+cur.String()+`"*`)
			cur.Reset()
		}
	}
	for _, r := range raw {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return strings.Join(tokens, " AND ")
}

func (idx *Indexer) SearchFTS(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	ftsExpr := buildSafeFTSQuery(query)
	if ftsExpr == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}

	const q = `
SELECT
	f.path,
	f.kind,
	f.title,
	snippet(files_fts, 2, '<mark>', '</mark>', '…', 16) AS snip,
	bm25(files_fts) AS score
FROM files_fts
JOIN files f ON f.path = files_fts.path
WHERE files_fts MATCH ?
ORDER BY score ASC, f.path ASC
LIMIT ?`

	rows, err := idx.store.db.QueryContext(ctx, q, ftsExpr, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SearchResult
	for rows.Next() {
		var r SearchResult
		var kindStr string
		if err := rows.Scan(&r.Path, &kindStr, &r.Title, &r.Snippet, &r.Rank); err != nil {
			return nil, err
		}
		r.Kind = FileKind(kindStr)
		out = append(out, r)
	}
	return out, rows.Err()
}

func normalizeQueryTarget(rawPath string) (string, error) {
	target, ok := NormalizeLinkTarget("", rawPath)
	if !ok {
		return "", ports.ErrPathOutsideMind
	}
	return target, nil
}

func (idx *Indexer) GetOutgoingLinks(ctx context.Context, sourcePath string) ([]LinkRecord, error) {
	norm, err := normalizeQueryTarget(sourcePath)
	if err != nil {
		return nil, err
	}

	const q = `
SELECT
	l.id,
	l.source_path,
	sf.kind,
	l.target_path,
	l.is_embed,
	l.line_number,
	EXISTS(SELECT 1 FROM files tf WHERE tf.path = l.target_path)
FROM links l
JOIN files sf ON sf.path = l.source_path
WHERE l.source_path = ?
ORDER BY l.line_number ASC, l.id ASC`

	rows, err := idx.store.db.QueryContext(ctx, q, norm)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []LinkRecord
	for rows.Next() {
		var rec LinkRecord
		var srcKind string
		var embedInt, existsInt int
		if err := rows.Scan(&rec.ID, &rec.SourcePath, &srcKind, &rec.TargetPath, &embedInt, &rec.LineNumber, &existsInt); err != nil {
			return nil, err
		}
		rec.SourceKind = FileKind(srcKind)
		rec.IsEmbed = embedInt == 1
		rec.TargetExists = existsInt == 1
		out = append(out, rec)
	}
	return out, rows.Err()
}

// GetOutgoingLinkTargets returns distinct non-embed target paths linked from any of sourcePaths.
func (idx *Indexer) GetOutgoingLinkTargets(ctx context.Context, sourcePaths []string) ([]string, error) {
	if len(sourcePaths) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(sourcePaths))
	for _, p := range sourcePaths {
		norm, err := normalizeQueryTarget(p)
		if err != nil {
			continue
		}
		args = append(args, norm)
	}
	if len(args) == 0 {
		return nil, nil
	}
	placeholders := strings.Repeat("?,", len(args))
	placeholders = placeholders[:len(placeholders)-1]
	q := `SELECT DISTINCT target_path FROM links WHERE is_embed = 0 AND source_path IN (` + placeholders + `)`
	rows, err := idx.store.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var targets []string
	for rows.Next() {
		var t string
		if scanErr := rows.Scan(&t); scanErr != nil {
			return nil, scanErr
		}
		if t != "" {
			targets = append(targets, t)
		}
	}
	return targets, rows.Err()
}

func (idx *Indexer) GetIncomingLinks(ctx context.Context, targetPath string) ([]LinkRecord, error) {
	norm, err := normalizeQueryTarget(targetPath)
	if err != nil {
		return nil, err
	}

	const q = `
SELECT
	l.id,
	l.source_path,
	sf.kind,
	l.target_path,
	l.is_embed,
	l.line_number,
	EXISTS(SELECT 1 FROM files tf WHERE tf.path = l.target_path)
FROM links l
JOIN files sf ON sf.path = l.source_path
WHERE l.target_path = ?
ORDER BY l.source_path ASC, l.line_number ASC, l.id ASC`

	rows, err := idx.store.db.QueryContext(ctx, q, norm)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []LinkRecord
	for rows.Next() {
		var rec LinkRecord
		var srcKind string
		var embedInt, existsInt int
		if err := rows.Scan(&rec.ID, &rec.SourcePath, &srcKind, &rec.TargetPath, &embedInt, &rec.LineNumber, &existsInt); err != nil {
			return nil, err
		}
		rec.SourceKind = FileKind(srcKind)
		rec.IsEmbed = embedInt == 1
		rec.TargetExists = existsInt == 1
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ListEventsByDate returns all Events on dateISO (YYYY-MM-DD) sorted oldest-first for virtual Daily Notes.
func (idx *Indexer) ListEventsByDate(ctx context.Context, dateISO string) ([]EventRecord, error) {
	trimmed := strings.TrimSpace(dateISO)
	if _, err := time.Parse("2006-01-02", trimmed); err != nil {
		return nil, fmt.Errorf("invalid dateISO %q (expected YYYY-MM-DD): %w", dateISO, err)
	}

	const q = `
SELECT
	e.path,
	e.event_id,
	f.title,
	e.occurred_at_iso,
	e.event_date,
	e.audio_asset_path,
	f.sha256,
	f.mtime_unix_ns,
	f.size_bytes
FROM events e
JOIN files f ON f.path = e.path
WHERE e.event_date = ?
ORDER BY e.occurred_at_iso ASC, e.path ASC`

	rows, err := idx.store.db.QueryContext(ctx, q, trimmed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []EventRecord
	for rows.Next() {
		var ev EventRecord
		if err := rows.Scan(
			&ev.Path,
			&ev.EventID,
			&ev.Title,
			&ev.OccurredAtISO,
			&ev.EventDate,
			&ev.AudioAssetPath,
			&ev.SHA256,
			&ev.MtimeUnixNs,
			&ev.SizeBytes,
		); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// ListEventsForNote returns all Events linking to notePath sorted newest-first for the ## Events footer.
func (idx *Indexer) ListEventsForNote(ctx context.Context, notePath string) ([]EventRecord, error) {
	norm, err := normalizeQueryTarget(notePath)
	if err != nil {
		return nil, err
	}
	base := path.Base(norm)
	if base == norm {
		base = ""
	}

	const q = `
SELECT DISTINCT
	e.path,
	e.event_id,
	f.title,
	e.occurred_at_iso,
	e.event_date,
	e.audio_asset_path,
	f.sha256,
	f.mtime_unix_ns,
	f.size_bytes
FROM links l
JOIN events e ON e.path = l.source_path
JOIN files f ON f.path = e.path
WHERE (l.target_path = ? OR (? <> '' AND l.target_path = ?))
ORDER BY e.occurred_at_iso DESC, e.path DESC`

	rows, err := idx.store.db.QueryContext(ctx, q, norm, base, base)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []EventRecord
	for rows.Next() {
		var ev EventRecord
		if err := rows.Scan(
			&ev.Path,
			&ev.EventID,
			&ev.Title,
			&ev.OccurredAtISO,
			&ev.EventDate,
			&ev.AudioAssetPath,
			&ev.SHA256,
			&ev.MtimeUnixNs,
			&ev.SizeBytes,
		); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (idx *Indexer) QueryTodos(ctx context.Context, filter TodoFilter) ([]TodoRecord, error) {
	var sb strings.Builder
	var args []any

	sb.WriteString(`
SELECT
	t.todo_id,
	t.source_path,
	f.kind,
	t.line_number,
	t.line_fingerprint,
	t.completed,
	t.body,
	t.category,
	t.due_date,
	t.properties_json
FROM todos t
JOIN files f ON f.path = t.source_path
WHERE 1=1`)

	if filter.Completed != nil {
		compInt := 0
		if *filter.Completed {
			compInt = 1
		}
		sb.WriteString(` AND t.completed = ?`)
		args = append(args, compInt)
	}
	if strings.TrimSpace(filter.Category) != "" {
		sb.WriteString(` AND t.category = ?`)
		args = append(args, strings.TrimSpace(filter.Category))
	}
	if strings.TrimSpace(filter.DueDate) != "" {
		sb.WriteString(` AND t.due_date = ?`)
		args = append(args, strings.TrimSpace(filter.DueDate))
	}
	if strings.TrimSpace(filter.DueOnOrBefore) != "" {
		sb.WriteString(` AND t.due_date != '' AND t.due_date <= ?`)
		args = append(args, strings.TrimSpace(filter.DueOnOrBefore))
	}
	if strings.TrimSpace(filter.SourcePath) != "" {
		norm, err := normalizeQueryTarget(filter.SourcePath)
		if err != nil {
			return nil, err
		}
		sb.WriteString(` AND t.source_path = ?`)
		args = append(args, norm)
	}
	if filter.SourceKind != "" {
		sb.WriteString(` AND f.kind = ?`)
		args = append(args, string(filter.SourceKind))
	}
	if len(filter.PropertyMatch) > 0 {
		keys := make([]string, 0, len(filter.PropertyMatch))
		for k := range filter.PropertyMatch {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			sb.WriteString(` AND json_extract(t.properties_json, ?) = ?`)
			args = append(args, "$."+k, filter.PropertyMatch[k])
		}
	}

	sb.WriteString(` ORDER BY t.completed ASC, CASE WHEN t.due_date = '' THEN 1 ELSE 0 END ASC, t.due_date ASC, t.source_path ASC, t.line_number ASC`)

	rows, err := idx.store.db.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TodoRecord
	for rows.Next() {
		var rec TodoRecord
		var kindStr string
		var compInt int
		if err := rows.Scan(
			&rec.TodoID,
			&rec.SourcePath,
			&kindStr,
			&rec.LineNumber,
			&rec.LineFingerprint,
			&compInt,
			&rec.Body,
			&rec.Category,
			&rec.DueDate,
			&rec.PropertiesJSON,
		); err != nil {
			return nil, err
		}
		rec.SourceKind = FileKind(kindStr)
		rec.Completed = compInt == 1
		rec.Properties = make(map[string]string)
		if rec.PropertiesJSON != "" && rec.PropertiesJSON != "{}" {
			if err := json.Unmarshal([]byte(rec.PropertiesJSON), &rec.Properties); err != nil {
				return nil, fmt.Errorf("decode properties of todo %s: %w", rec.TodoID, err)
			}
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// FindUnreferencedAssets returns all asset files with zero incoming references across Notes and Events.
func (idx *Indexer) FindUnreferencedAssets(ctx context.Context) ([]FileRecord, error) {
	const q = `
SELECT
	f.path,
	f.kind,
	f.asset_category,
	f.title,
	f.sha256,
	f.mtime_unix_ns,
	f.size_bytes
FROM files f
WHERE f.kind = 'asset'
  AND NOT EXISTS (
      SELECT 1 FROM links l WHERE l.target_path = f.path
  )
  AND NOT EXISTS (
      SELECT 1 FROM events e WHERE e.audio_asset_path = f.path
  )
ORDER BY f.path ASC`

	rows, err := idx.store.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []FileRecord
	for rows.Next() {
		var rec FileRecord
		var kindStr string
		if err := rows.Scan(
			&rec.Path,
			&kindStr,
			&rec.AssetCategory,
			&rec.Title,
			&rec.SHA256,
			&rec.MtimeUnixNs,
			&rec.SizeBytes,
		); err != nil {
			return nil, err
		}
		rec.Kind = FileKind(kindStr)
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (idx *Indexer) GetFileTags(ctx context.Context, relPath string) ([]string, error) {
	norm, err := normalizeQueryTarget(relPath)
	if err != nil {
		return nil, err
	}
	rows, err := idx.store.db.QueryContext(ctx, `SELECT tag FROM file_tags WHERE path = ? ORDER BY tag ASC`, norm)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tags []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	return tags, rows.Err()
}

func (idx *Indexer) GetExternalLinks(ctx context.Context, sourcePath string) ([]ExternalLinkRecord, error) {
	norm, err := normalizeQueryTarget(sourcePath)
	if err != nil {
		return nil, err
	}
	const q = `
SELECT id, source_path, url, domain, label, is_bookmark_card, line_number
FROM external_links
WHERE source_path = ?
ORDER BY line_number ASC, id ASC`

	rows, err := idx.store.db.QueryContext(ctx, q, norm)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ExternalLinkRecord
	for rows.Next() {
		var rec ExternalLinkRecord
		var cardInt int
		if err := rows.Scan(&rec.ID, &rec.SourcePath, &rec.URL, &rec.Domain, &rec.Label, &cardInt, &rec.LineNumber); err != nil {
			return nil, err
		}
		rec.IsBookmarkCard = cardInt == 1
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ListIndexedFiles returns metadata for all files currently in the SQLite index.
func (idx *Indexer) ListIndexedFiles(ctx context.Context) ([]FileRecord, error) {
	const q = `
SELECT
	path,
	kind,
	asset_category,
	title,
	category,
	aliases_json,
	sha256,
	mtime_unix_ns,
	size_bytes
FROM files
ORDER BY path ASC`
	rows, err := idx.store.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []FileRecord
	for rows.Next() {
		var rec FileRecord
		var kindStr, aliasesJSON string
		if err := rows.Scan(
			&rec.Path,
			&kindStr,
			&rec.AssetCategory,
			&rec.Title,
			&rec.Category,
			&aliasesJSON,
			&rec.SHA256,
			&rec.MtimeUnixNs,
			&rec.SizeBytes,
		); err != nil {
			return nil, err
		}
		rec.Kind = FileKind(kindStr)
		if aliasesJSON != "" && aliasesJSON != "[]" {
			_ = json.Unmarshal([]byte(aliasesJSON), &rec.Aliases)
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// FindSearchCandidatePaths returns paths of indexed notes/events whose path, title, or body
// contains the case-insensitive substring query.
func (idx *Indexer) FindSearchCandidatePaths(ctx context.Context, query string, limit int) ([]string, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 200
	}
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
	pattern := "%" + escaped + "%"

	const sqlQ = `
SELECT f.path
FROM files f
JOIN files_fts fts ON fts.path = f.path
WHERE f.kind IN ('note', 'event')
  AND (
    lower(f.path) LIKE ? ESCAPE '\'
    OR lower(f.title) LIKE ? ESCAPE '\'
    OR lower(fts.body) LIKE ? ESCAPE '\'
  )
ORDER BY f.path ASC
LIMIT ?`

	rows, err := idx.store.db.QueryContext(ctx, sqlQ, pattern, pattern, pattern, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func encodeAliasesJSON(aliases []string) string {
	if len(aliases) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(aliases)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// SearchUnresolvedLinkTargets returns distinct Markdown note targets referenced in links
// that do not yet exist as indexed files, optionally filtered by a case-insensitive substring.
func (idx *Indexer) SearchUnresolvedLinkTargets(ctx context.Context, query string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 200
	}
	trimmed := strings.ToLower(strings.TrimSpace(query))
	const qAll = `
SELECT DISTINCT l.target_path
FROM links l
WHERE l.target_path LIKE '%.md'
  AND l.target_path NOT LIKE 'events/%'
  AND NOT EXISTS (SELECT 1 FROM files f WHERE f.path = l.target_path)
ORDER BY l.target_path ASC
LIMIT ?`
	const qFiltered = `
SELECT DISTINCT l.target_path
FROM links l
WHERE l.target_path LIKE '%.md'
  AND l.target_path NOT LIKE 'events/%'
  AND NOT EXISTS (SELECT 1 FROM files f WHERE f.path = l.target_path)
  AND LOWER(l.target_path) LIKE ?
ORDER BY l.target_path ASC
LIMIT ?`

	var (
		rows *sql.Rows
		err  error
	)
	if trimmed == "" {
		rows, err = idx.store.db.QueryContext(ctx, qAll, limit)
	} else {
		rows, err = idx.store.db.QueryContext(ctx, qFiltered, "%"+trimmed+"%", limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UnresolvedLinkRef summarizes links targeting a path that does not exist in indexed files.
type UnresolvedLinkRef struct {
	TargetPath  string
	Count       int
	SamplePaths []string
}

// ListNotePaths returns all indexed non-event Markdown note paths in sorted order.
func (idx *Indexer) ListNotePaths(ctx context.Context) ([]string, error) {
	rows, err := idx.store.db.QueryContext(ctx, `
SELECT path
FROM files
WHERE kind != 'asset'
  AND path LIKE '%.md'
  AND path NOT LIKE 'events/%'
ORDER BY path ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListUnresolvedLinkRefs returns distinct unresolved Markdown targets with reference counts and sample sources.
func (idx *Indexer) ListUnresolvedLinkRefs(ctx context.Context) ([]UnresolvedLinkRef, error) {
	rows, err := idx.store.db.QueryContext(ctx, `
SELECT l.target_path, COUNT(*) AS ref_count, GROUP_CONCAT(DISTINCT l.source_path) AS sources
FROM links l
WHERE l.target_path LIKE '%.md'
  AND l.target_path NOT LIKE 'events/%'
  AND NOT EXISTS (SELECT 1 FROM files f WHERE f.path = l.target_path)
GROUP BY l.target_path
ORDER BY l.target_path ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []UnresolvedLinkRef
	for rows.Next() {
		var (
			target  string
			count   int
			sources sql.NullString
		)
		if err := rows.Scan(&target, &count, &sources); err != nil {
			return nil, err
		}
		var samples []string
		if sources.Valid && sources.String != "" {
			parts := strings.Split(sources.String, ",")
			sort.Strings(parts)
			if len(parts) > 3 {
				parts = parts[:3]
			}
			samples = parts
		}
		out = append(out, UnresolvedLinkRef{
			TargetPath:  target,
			Count:       count,
			SamplePaths: samples,
		})
	}
	return out, rows.Err()
}
