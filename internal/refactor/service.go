package refactor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/darin/braindump/internal/ports"
)

const TopicRefactorMoved = "refactor.moved"

var (
	ErrNilEventBus         = errors.New("refactor: WindowEventBus dependency is required")
	ErrNilMindFS           = errors.New("refactor: MindFS is required")
	ErrTargetAlreadyExists = errors.New("refactor: target path already exists")
	ErrInvalidMoveTarget   = errors.New("refactor: invalid move target")
)

// MovedEvent is broadcast on TopicRefactorMoved when files or folders move/rename.
type MovedEvent struct {
	OldPath        string   `json:"oldPath"`
	NewPath        string   `json:"newPath"`
	RewrittenFiles []string `json:"rewrittenFiles"`
}

// Backlink represents an incoming Note-to-Note reference for the UI Backlinks Inspector.
type Backlink struct {
	SourcePath string `json:"sourcePath"`
	LineNumber int    `json:"lineNumber"`
	Snippet    string `json:"snippet"`
}

// Service performs link-aware file/folder moves and dynamic Note-to-Note backlink queries.
type Service struct {
	mu       sync.Mutex
	eventBus ports.WindowEventBus
}

// NewService constructs a link-aware refactoring service with explicit dependencies.
func NewService(eventBus ports.WindowEventBus) (*Service, error) {
	if eventBus == nil {
		return nil, ErrNilEventBus
	}
	return &Service{eventBus: eventBus}, nil
}

// MoveOrRename moves/renames a single Note or directory subtree and rewrites links Mind-wide.
func (s *Service) MoveOrRename(ctx context.Context, mindFS ports.MindFS, oldRelPath, newRelPath string) (MovedEvent, error) {
	if s == nil || s.eventBus == nil {
		return MovedEvent{}, ErrNilEventBus
	}
	if mindFS == nil {
		return MovedEvent{}, ErrNilMindFS
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	plan, err := planMove(ctx, mindFS, oldRelPath, newRelPath)
	if err != nil {
		return MovedEvent{}, err
	}
	if plan.noop {
		ev := MovedEvent{OldPath: plan.oldClean, NewPath: plan.newClean, RewrittenFiles: []string{}}
		s.eventBus.Emit(TopicRefactorMoved, ev)
		return ev, nil
	}

	mutations, err := computeMutations(ctx, mindFS, plan)
	if err != nil {
		return MovedEvent{}, err
	}
	rewrittenFiles, err := applyMutations(ctx, mindFS, mutations, plan.binaryMoves)
	if err != nil {
		return MovedEvent{}, err
	}

	ev := MovedEvent{OldPath: plan.oldClean, NewPath: plan.newClean, RewrittenFiles: rewrittenFiles}
	s.eventBus.Emit(TopicRefactorMoved, ev)
	return ev, nil
}

// MergeNotes appends sourceRelPath's body into targetRelPath, rewrites all incoming links
// across the Mind to point to targetRelPath, removes sourceRelPath, and emits TopicRefactorMoved.
func (s *Service) MergeNotes(ctx context.Context, mindFS ports.MindFS, sourceRelPath, targetRelPath string) (MovedEvent, error) {
	if s == nil || s.eventBus == nil {
		return MovedEvent{}, ErrNilEventBus
	}
	if mindFS == nil {
		return MovedEvent{}, ErrNilMindFS
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	srcClean, err := ports.NormalizeMindPath(sourceRelPath, ports.WriteScopeUser, false)
	if err != nil {
		return MovedEvent{}, err
	}
	dstClean, err := ports.NormalizeMindPath(targetRelPath, ports.WriteScopeUser, false)
	if err != nil {
		return MovedEvent{}, err
	}
	if isHiddenMetadataPath(srcClean) || isHiddenMetadataPath(dstClean) ||
		strings.HasPrefix(srcClean, "events/") || strings.HasPrefix(dstClean, "events/") ||
		!strings.HasSuffix(strings.ToLower(srcClean), ".md") ||
		!strings.HasSuffix(strings.ToLower(dstClean), ".md") ||
		srcClean == dstClean {
		return MovedEvent{}, ErrInvalidMoveTarget
	}

	srcRaw, err := mindFS.ReadFile(ctx, srcClean)
	if err != nil {
		return MovedEvent{}, fmt.Errorf("read %s: %w", srcClean, err)
	}
	dstRaw, err := mindFS.ReadFile(ctx, dstClean)
	if err != nil {
		return MovedEvent{}, fmt.Errorf("read %s: %w", dstClean, err)
	}

	merged := mergeNoteContents(string(srcRaw), srcClean, string(dstRaw))
	if err := mindFS.WriteFileAtomic(ctx, dstClean, []byte(merged), ports.WriteScopeUser); err != nil {
		return MovedEvent{}, fmt.Errorf("write %s: %w", dstClean, err)
	}

	entries, err := mindFS.ListFiles(ctx)
	if err != nil {
		return MovedEvent{}, fmt.Errorf("list Mind files: %w", err)
	}
	allPaths := make([]string, 0, len(entries))
	mdTargets := make([]string, 0, len(entries))
	for _, e := range entries {
		allPaths = append(allPaths, e.RelPath)
		if e.RelPath != srcClean && strings.HasSuffix(strings.ToLower(e.RelPath), ".md") {
			mdTargets = append(mdTargets, e.RelPath)
		}
	}

	rewrittenFiles, err := rewriteIncomingLinks(ctx, mindFS, allPaths, mdTargets, srcClean, dstClean)
	if err != nil {
		return MovedEvent{}, err
	}
	if err := mindFS.Remove(ctx, srcClean, ports.WriteScopeUser); err != nil && !errors.Is(err, ports.ErrFileNotFound) {
		return MovedEvent{}, fmt.Errorf("remove %s: %w", srcClean, err)
	}

	ev := MovedEvent{OldPath: srcClean, NewPath: dstClean, RewrittenFiles: rewrittenFiles}
	s.eventBus.Emit(TopicRefactorMoved, ev)
	return ev, nil
}

// RewriteLinkTarget rewrites all incoming links targeting oldTargetPath across the Mind to point to newTargetPath
// without reading or deleting oldTargetPath (used to clean up unresolved/short links like [[Keith]] -> [[people/Keith]]).
func (s *Service) RewriteLinkTarget(ctx context.Context, mindFS ports.MindFS, oldTargetPath, newTargetPath string) (MovedEvent, error) {
	if s == nil || s.eventBus == nil {
		return MovedEvent{}, ErrNilEventBus
	}
	if mindFS == nil {
		return MovedEvent{}, ErrNilMindFS
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	srcClean, err := ports.NormalizeMindPath(oldTargetPath, ports.WriteScopeUser, false)
	if err != nil {
		return MovedEvent{}, err
	}
	dstClean, err := ports.NormalizeMindPath(newTargetPath, ports.WriteScopeUser, false)
	if err != nil {
		return MovedEvent{}, err
	}
	if isHiddenMetadataPath(srcClean) || isHiddenMetadataPath(dstClean) ||
		strings.HasPrefix(srcClean, "events/") || strings.HasPrefix(dstClean, "events/") ||
		!strings.HasSuffix(strings.ToLower(srcClean), ".md") ||
		!strings.HasSuffix(strings.ToLower(dstClean), ".md") ||
		srcClean == dstClean {
		return MovedEvent{}, ErrInvalidMoveTarget
	}
	if _, err := mindFS.ReadFile(ctx, dstClean); err != nil {
		return MovedEvent{}, fmt.Errorf("read %s: %w", dstClean, err)
	}

	entries, err := mindFS.ListFiles(ctx)
	if err != nil {
		return MovedEvent{}, fmt.Errorf("list Mind files: %w", err)
	}
	allPaths := make([]string, 0, len(entries)+1)
	mdTargets := make([]string, 0, len(entries))
	hasSrc := false
	for _, e := range entries {
		if e.RelPath == srcClean {
			hasSrc = true
		}
		allPaths = append(allPaths, e.RelPath)
		if strings.HasSuffix(strings.ToLower(e.RelPath), ".md") {
			mdTargets = append(mdTargets, e.RelPath)
		}
	}
	if !hasSrc {
		allPaths = append(allPaths, srcClean)
	}

	rewrittenFiles, err := rewriteIncomingLinks(ctx, mindFS, allPaths, mdTargets, srcClean, dstClean)
	if err != nil {
		return MovedEvent{}, err
	}

	ev := MovedEvent{OldPath: srcClean, NewPath: dstClean, RewrittenFiles: rewrittenFiles}
	s.eventBus.Emit(TopicRefactorMoved, ev)
	return ev, nil
}

func rewriteIncomingLinks(ctx context.Context, mindFS ports.MindFS, allPaths, mdTargets []string, srcClean, dstClean string) ([]string, error) {
	moveMap := map[string]string{srcClean: dstClean}
	plan := movePlan{
		oldClean:  srcClean,
		newClean:  dstClean,
		moveMap:   moveMap,
		mdTargets: mdTargets,
		idx:       buildMindLinkIndex(allPaths),
		needles:   buildFastFilterNeedles(moveMap),
	}

	mutations, err := computeMutations(ctx, mindFS, plan)
	if err != nil {
		return nil, err
	}
	return applyMutations(ctx, mindFS, mutations, nil)
}

func mergeNoteContents(srcContent, srcRelPath, dstContent string) string {
	srcNorm := strings.ReplaceAll(srcContent, "\r\n", "\n")
	dstNorm := strings.ReplaceAll(dstContent, "\r\n", "\n")

	// Strip managed events footer from source before merging.
	if markerIdx := strings.Index(srcNorm, "\n<!-- braindump:events:start -->"); markerIdx >= 0 {
		srcNorm = srcNorm[:markerIdx]
	} else if footerIdx := strings.Index(srcNorm, "\n---\n\n## Events\n"); footerIdx >= 0 {
		srcNorm = srcNorm[:footerIdx]
	}

	srcStem := strings.TrimSuffix(path.Base(srcRelPath), ".md")
	srcLines := strings.Split(strings.TrimSpace(srcNorm), "\n")
	if len(srcLines) > 0 && strings.EqualFold(strings.TrimSpace(srcLines[0]), "# "+srcStem) {
		srcLines = srcLines[1:]
	}
	srcBody := strings.TrimSpace(strings.Join(srcLines, "\n"))
	if srcBody == "" {
		return dstNorm
	}

	// Insert source body before destination's events footer if present.
	splitIdx := strings.Index(dstNorm, "\n<!-- braindump:events:start -->")
	if splitIdx < 0 {
		splitIdx = strings.Index(dstNorm, "\n---\n\n## Events\n")
	}
	if splitIdx >= 0 {
		head := strings.TrimRight(dstNorm[:splitIdx], "\n")
		tail := dstNorm[splitIdx:]
		if head == "" {
			return srcBody + "\n" + tail
		}
		return head + "\n\n" + srcBody + "\n" + tail
	}

	trimmedDst := strings.TrimRight(dstNorm, "\n")
	if trimmedDst == "" {
		return srcBody + "\n"
	}
	return trimmedDst + "\n\n" + srcBody + "\n"
}

// movePlan is the validated, side-effect-free description of a move.
type movePlan struct {
	oldClean, newClean string
	noop               bool
	moveMap            map[string]string
	mdTargets          []string
	binaryMoves        [][2]string
	idx                *mindLinkIndex
	needles            [][]byte
}

type fileMutation struct {
	oldPath        string
	newPath        string
	wasMoved       bool
	contentChanged bool
	updatedBytes   []byte
}

// RemoveIncomingLinks strips wiki-links and Markdown links pointing to targetRelPath across the Mind.
func (s *Service) RemoveIncomingLinks(ctx context.Context, mindFS ports.MindFS, targetRelPath string) ([]string, error) {
	return s.RemoveIncomingLinksBatch(ctx, mindFS, []string{targetRelPath})
}

// RemoveIncomingLinksBatch strips incoming links to all targetRelPaths in a single Mind pass.
func (s *Service) RemoveIncomingLinksBatch(ctx context.Context, mindFS ports.MindFS, targetRelPaths []string) ([]string, error) {
	if s == nil || s.eventBus == nil {
		return nil, ErrNilEventBus
	}
	if mindFS == nil {
		return nil, ErrNilMindFS
	}
	if len(targetRelPaths) == 0 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	targetMap := make(map[string]string, len(targetRelPaths))
	targets := make([]string, 0, len(targetRelPaths))
	for _, rawTarget := range targetRelPaths {
		targetClean := path.Clean(strings.ReplaceAll(strings.TrimSpace(rawTarget), "\\", "/"))
		if targetClean == "." || targetClean == "" || strings.HasPrefix(targetClean, "..") || isHiddenMetadataPath(targetClean) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidMoveTarget, rawTarget)
		}
		if _, exists := targetMap[targetClean]; !exists {
			targetMap[targetClean] = targetClean
			targets = append(targets, targetClean)
		}
	}

	entries, err := mindFS.ListFiles(ctx)
	if err != nil {
		return nil, err
	}

	allPaths := make([]string, 0, len(entries)+len(targets))
	seenPaths := make(map[string]struct{}, len(entries)+len(targets))
	var mdFiles []string
	for _, e := range entries {
		clean := path.Clean(strings.ReplaceAll(e.RelPath, "\\", "/"))
		if isHiddenMetadataPath(clean) || strings.HasPrefix(clean, "templates/") {
			continue
		}
		allPaths = append(allPaths, clean)
		seenPaths[clean] = struct{}{}
		if _, isTarget := targetMap[clean]; !isTarget && strings.HasSuffix(strings.ToLower(clean), ".md") {
			mdFiles = append(mdFiles, clean)
		}
	}
	for _, t := range targets {
		if _, ok := seenPaths[t]; !ok {
			allPaths = append(allPaths, t)
		}
	}
	idx := buildMindLinkIndex(allPaths)
	needles := buildFastFilterNeedles(targetMap)

	type writeResult struct {
		path    string
		content string
	}
	writes, err := runBoundedGather(ctx, mdFiles, func(p string) (writeResult, bool, error) {
		raw, readErr := mindFS.ReadFile(ctx, p)
		if readErr != nil {
			return writeResult{}, false, readErr
		}
		if bytes.IndexByte(raw, '[') < 0 {
			return writeResult{}, false, nil
		}
		if len(needles) > 0 && !containsAnyNeedle(raw, needles) {
			return writeResult{}, false, nil
		}
		cur := string(raw)
		anyChanged := false
		for _, targetClean := range targets {
			updated, changed := removeTargetLinksInDocument(p, cur, targetClean, idx)
			if changed && updated != cur {
				cur = updated
				anyChanged = true
			}
		}
		if !anyChanged {
			return writeResult{}, false, nil
		}
		return writeResult{path: p, content: cur}, true, nil
	})
	if err != nil {
		return nil, err
	}

	rewritten := make([]string, 0, len(writes))
	for _, w := range writes {
		if writeErr := mindFS.WriteFileAtomic(ctx, w.path, []byte(w.content), writeScopeForExistingFile(w.path)); writeErr != nil {
			return nil, writeErr
		}
		rewritten = append(rewritten, w.path)
	}
	sort.Strings(rewritten)
	return rewritten, nil
}

// planMove normalizes and validates both paths against the Mind's current file list and builds the move map.
func planMove(ctx context.Context, mindFS ports.MindFS, oldRelPath, newRelPath string) (movePlan, error) {
	oldHasTrailingSlash := hasTrailingPathSlash(oldRelPath)
	newHasTrailingSlash := hasTrailingPathSlash(newRelPath)

	oldClean, err := ports.NormalizeMindPath(oldRelPath, ports.WriteScopeUser, true)
	if err != nil {
		return movePlan{}, err
	}
	newClean, err := ports.NormalizeMindPath(newRelPath, ports.WriteScopeUser, true)
	if err != nil {
		return movePlan{}, err
	}
	if isHiddenMetadataPath(oldClean) || isHiddenMetadataPath(newClean) {
		return movePlan{}, ErrInvalidMoveTarget
	}

	entries, err := mindFS.ListFiles(ctx)
	if err != nil {
		return movePlan{}, fmt.Errorf("list Mind files: %w", err)
	}

	allPaths := make([]string, 0, len(entries))
	exactOldExists := false
	var subtreeOldFiles []string
	oldPrefix := oldClean + "/"
	for _, e := range entries {
		allPaths = append(allPaths, e.RelPath)
		if e.RelPath == oldClean {
			exactOldExists = true
		} else if strings.HasPrefix(e.RelPath, oldPrefix) {
			subtreeOldFiles = append(subtreeOldFiles, e.RelPath)
		}
	}
	if !exactOldExists && len(subtreeOldFiles) == 0 {
		return movePlan{}, ports.ErrFileNotFound
	}
	if oldHasTrailingSlash && len(subtreeOldFiles) == 0 {
		return movePlan{}, ports.ErrFileNotFound
	}

	idx := buildMindLinkIndex(allPaths)
	plan := movePlan{oldClean: oldClean, newClean: newClean, idx: idx}

	isDirMove := oldHasTrailingSlash || (!exactOldExists && len(subtreeOldFiles) > 0)
	if isDirMove {
		err = planDirMove(&plan, subtreeOldFiles)
	} else {
		err = planFileMove(&plan, allPaths, newHasTrailingSlash)
	}
	if err != nil || plan.noop {
		return plan, err
	}

	plan.needles = buildFastFilterNeedles(plan.moveMap)
	for _, p := range allPaths {
		if strings.HasSuffix(p, ".md") {
			plan.mdTargets = append(plan.mdTargets, p)
		} else if dest, moved := plan.moveMap[p]; moved {
			plan.binaryMoves = append(plan.binaryMoves, [2]string{p, dest})
		}
	}
	return plan, nil
}

func planDirMove(plan *movePlan, subtreeOldFiles []string) error {
	if plan.newClean == plan.oldClean {
		plan.noop = true
		return nil
	}
	if strings.HasPrefix(plan.newClean, plan.oldClean+"/") {
		return ErrInvalidMoveTarget
	}
	if _, existsAsFile := plan.idx.allFiles[plan.newClean]; existsAsFile {
		return ErrTargetAlreadyExists
	}
	oldPrefix := plan.oldClean + "/"
	plan.moveMap = make(map[string]string, len(subtreeOldFiles))
	for _, oldFile := range subtreeOldFiles {
		destFile := plan.newClean + "/" + strings.TrimPrefix(oldFile, oldPrefix)
		if _, err := ports.NormalizeMindPath(destFile, ports.WriteScopeUser, true); err != nil {
			return err
		}
		if _, collision := plan.idx.allFiles[destFile]; collision {
			return ErrTargetAlreadyExists
		}
		plan.moveMap[oldFile] = destFile
	}
	return nil
}

func planFileMove(plan *movePlan, allPaths []string, newHasTrailingSlash bool) error {
	if newHasTrailingSlash {
		plan.newClean = plan.newClean + "/" + path.Base(plan.oldClean)
		if _, err := ports.NormalizeMindPath(plan.newClean, ports.WriteScopeUser, true); err != nil {
			return err
		}
	}
	if plan.newClean == plan.oldClean {
		plan.noop = true
		return nil
	}
	if _, collision := plan.idx.allFiles[plan.newClean]; collision {
		return ErrTargetAlreadyExists
	}
	// Prevent overwriting a directory with a file of the same name.
	newDirPrefix := plan.newClean + "/"
	for _, p := range allPaths {
		if strings.HasPrefix(p, newDirPrefix) {
			return ErrTargetAlreadyExists
		}
	}
	plan.moveMap = map[string]string{plan.oldClean: plan.newClean}
	return nil
}

// computeMutations reads every Markdown file (bounded concurrency) and decides which must be rewritten or relocated.
func computeMutations(ctx context.Context, mindFS ports.MindFS, plan movePlan) ([]fileMutation, error) {
	process := func(oldPath string) (fileMutation, bool, error) {
		newPath, wasMoved := plan.moveMap[oldPath]
		if !wasMoved {
			newPath = oldPath
		}

		data, err := mindFS.ReadFile(ctx, oldPath)
		if err != nil {
			return fileMutation{}, false, fmt.Errorf("read %s: %w", oldPath, err)
		}

		// Fast rejection for unmoved files: must contain '[' and at least one moved file token.
		if !wasMoved {
			if bytes.IndexByte(data, '[') == -1 {
				return fileMutation{}, false, nil
			}
			if len(plan.needles) > 0 && !containsAnyNeedle(data, plan.needles) {
				return fileMutation{}, false, nil
			}
		} else if bytes.IndexByte(data, '[') == -1 {
			return fileMutation{oldPath: oldPath, newPath: newPath, wasMoved: true}, true, nil
		}

		updated, changed := rewriteMarkdownDocument(data, oldPath, newPath, plan.moveMap, plan.idx)
		if !wasMoved && !changed {
			return fileMutation{}, false, nil
		}
		return fileMutation{
			oldPath:        oldPath,
			newPath:        newPath,
			wasMoved:       wasMoved,
			contentChanged: changed,
			updatedBytes:   updated,
		}, true, nil
	}
	return runBoundedGather(ctx, plan.mdTargets, process)
}

// applyMutations writes rewritten Markdown, renames moved files, then relocates non-Markdown files.
// It returns the sorted, non-nil list of Markdown files whose content was rewritten.
func applyMutations(ctx context.Context, mindFS ports.MindFS, mutations []fileMutation, binaryMoves [][2]string) ([]string, error) {
	rewrittenFiles, err := runBoundedGather(ctx, mutations, func(m fileMutation) (string, bool, error) {
		return applyMutation(ctx, mindFS, m)
	})
	if err != nil {
		return nil, err
	}
	for _, bm := range binaryMoves {
		if err := mindFS.Rename(ctx, bm[0], bm[1], ports.WriteScopeUser); err != nil {
			return nil, fmt.Errorf("rename %s -> %s: %w", bm[0], bm[1], err)
		}
	}
	sort.Strings(rewrittenFiles)
	if rewrittenFiles == nil {
		rewrittenFiles = []string{}
	}
	return rewrittenFiles, nil
}

func applyMutation(ctx context.Context, mindFS ports.MindFS, m fileMutation) (string, bool, error) {
	if !m.wasMoved {
		if err := mindFS.WriteFileAtomic(ctx, m.newPath, m.updatedBytes, writeScopeForExistingFile(m.newPath)); err != nil {
			return "", false, fmt.Errorf("write rewritten %s: %w", m.newPath, err)
		}
		return m.newPath, true, nil
	}
	if m.contentChanged {
		if err := mindFS.WriteFileAtomic(ctx, m.newPath, m.updatedBytes, ports.WriteScopeUser); err != nil {
			return "", false, fmt.Errorf("write moved %s: %w", m.newPath, err)
		}
		if err := mindFS.Remove(ctx, m.oldPath, ports.WriteScopeUser); err != nil {
			return "", false, fmt.Errorf("remove old %s: %w", m.oldPath, err)
		}
		return m.newPath, true, nil
	}
	if err := mindFS.Rename(ctx, m.oldPath, m.newPath, ports.WriteScopeUser); err != nil {
		return "", false, fmt.Errorf("rename %s -> %s: %w", m.oldPath, m.newPath, err)
	}
	return "", false, nil
}

// NoteBacklinks returns dynamic Note-to-Note backlinks excluding events/.
// It delegates to the package-level NoteBacklinks, which holds the single implementation.
func (s *Service) NoteBacklinks(ctx context.Context, mindFS ports.MindFS, targetNoteRelPath string) ([]Backlink, error) {
	return NoteBacklinks(ctx, mindFS, targetNoteRelPath)
}

// NoteBacklinks queries dynamic Note-to-Note backlinks across a Mind, excluding events/.
func NoteBacklinks(ctx context.Context, mindFS ports.MindFS, targetNoteRelPath string) ([]Backlink, error) {
	if mindFS == nil {
		return nil, ErrNilMindFS
	}
	targetClean, err := ports.NormalizeMindPath(targetNoteRelPath, ports.WriteScopeUser, false)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(targetClean, ".md") && path.Ext(targetClean) == "" {
		targetClean += ".md"
	}

	entries, err := mindFS.ListFiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Mind files: %w", err)
	}

	allPaths := make([]string, 0, len(entries))
	var candidateNotes []string
	for _, e := range entries {
		allPaths = append(allPaths, e.RelPath)
		if !strings.HasSuffix(e.RelPath, ".md") {
			continue
		}
		if e.RelPath == targetClean {
			continue
		}
		if isEventsPath(e.RelPath) {
			continue
		}
		candidateNotes = append(candidateNotes, e.RelPath)
	}

	idx := buildMindLinkIndex(allPaths)
	stemNeedle := longestTokenNeedle(strings.TrimSuffix(path.Base(targetClean), ".md"))

	scanNote := func(sourcePath string) ([]Backlink, bool, error) {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		data, err := mindFS.ReadFile(ctx, sourcePath)
		if err != nil {
			if errors.Is(err, ports.ErrFileNotFound) {
				return nil, false, nil
			}
			return nil, false, fmt.Errorf("read %s: %w", sourcePath, err)
		}
		if bytes.IndexByte(data, '[') == -1 {
			return nil, false, nil
		}
		if len(stemNeedle) > 0 && !bytes.Contains(data, stemNeedle) {
			return nil, false, nil
		}
		found := collectBacklinksInDocument(data, sourcePath, targetClean, idx)
		if len(found) == 0 {
			return nil, false, nil
		}
		return found, true, nil
	}

	nested, err := runBoundedGather(ctx, candidateNotes, scanNote)
	if err != nil {
		return nil, err
	}

	var backlinks []Backlink
	for _, group := range nested {
		backlinks = append(backlinks, group...)
	}

	sort.Slice(backlinks, func(i, j int) bool {
		if backlinks[i].SourcePath != backlinks[j].SourcePath {
			return backlinks[i].SourcePath < backlinks[j].SourcePath
		}
		return backlinks[i].LineNumber < backlinks[j].LineNumber
	})
	if backlinks == nil {
		backlinks = []Backlink{}
	}
	return backlinks, nil
}

func hasTrailingPathSlash(p string) bool {
	trimmed := strings.TrimSpace(p)
	return strings.HasSuffix(trimmed, "/") || strings.HasSuffix(trimmed, "\\")
}

func isEventsPath(rel string) bool {
	return rel == "events" || strings.HasPrefix(rel, "events/")
}

func isHiddenMetadataPath(rel string) bool {
	return rel == ".braindump" || strings.HasPrefix(rel, ".braindump/")
}

func writeScopeForExistingFile(relPath string) ports.WriteScope {
	if isEventsPath(relPath) {
		return ports.WriteScopeSystem
	}
	return ports.WriteScopeUser
}

func buildFastFilterNeedles(moveMap map[string]string) [][]byte {
	if len(moveMap) > 16 {
		return nil
	}
	var needles [][]byte
	seen := make(map[string]struct{}, len(moveMap))
	for oldFile := range moveMap {
		base := path.Base(oldFile)
		stem := strings.TrimSuffix(base, ".md")
		tok := longestTokenNeedle(stem)
		if len(tok) == 0 {
			return nil
		}
		s := string(tok)
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			needles = append(needles, tok)
		}
	}
	return needles
}

// longestTokenNeedle picks an RFC-3986 unreserved ASCII substring guaranteed to appear identically
// whether raw or URL-percent-encoded. Returns nil for short or non-ASCII stems so no file is skipped.
func longestTokenNeedle(stem string) []byte {
	parts := strings.FieldsFunc(stem, func(r rune) bool {
		isUpper := r >= 'A' && r <= 'Z'
		isLower := r >= 'a' && r <= 'z'
		isDigit := r >= '0' && r <= '9'
		return !isUpper && !isLower && !isDigit && r != '-' && r != '_'
	})
	best := ""
	for _, p := range parts {
		if len(p) > len(best) {
			best = p
		}
	}
	if len(best) < 2 {
		return nil
	}
	return []byte(best)
}

func containsAnyNeedle(data []byte, needles [][]byte) bool {
	for _, n := range needles {
		if bytes.Contains(data, n) {
			return true
		}
	}
	return false
}

// runBoundedGather executes fn over items synchronously for small slices and with a bounded worker pool for batch I/O.
func runBoundedGather[In any, Out any](
	ctx context.Context,
	items []In,
	fn func(In) (Out, bool, error),
) ([]Out, error) {
	if len(items) == 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if len(items) < 24 {
		out := make([]Out, 0, len(items))
		for _, item := range items {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			val, keep, err := fn(item)
			if err != nil {
				return nil, err
			}
			if keep {
				out = append(out, val)
			}
		}
		return out, nil
	}

	workers := runtime.GOMAXPROCS(0) * 2
	if workers < 4 {
		workers = 4
	}
	if workers > 16 {
		workers = 16
	}
	if workers > len(items) {
		workers = len(items)
	}

	var (
		mu       sync.Mutex
		out      = make([]Out, 0, len(items))
		firstErr error
		nextIdx  int
		wg       sync.WaitGroup
	)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var local []Out
			for {
				mu.Lock()
				if firstErr != nil || nextIdx >= len(items) {
					mu.Unlock()
					break
				}
				idx := nextIdx
				nextIdx++
				mu.Unlock()

				if err := ctx.Err(); err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					break
				}

				val, keep, err := fn(items[idx])
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					break
				}
				if keep {
					local = append(local, val)
				}
			}
			if len(local) > 0 {
				mu.Lock()
				out = append(out, local...)
				mu.Unlock()
			}
		}()
	}

	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}
