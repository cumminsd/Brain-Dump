package bootstrap

import (
	"context"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/todos"
)

const (
	defaultQueryBlockLimit  = 25
	maxQueryBlockLimit      = 200
	maxLinkedEventExpansion = 25
)

var queryWikiTargetRe = regexp.MustCompile(`\[\[([^\]|#]+)(?:#[^\]|]+)?(?:\|[^\]]+)?\]\]`)

// QueryBlockSpec represents the parsed DSL options from a `query` or `tasks` fenced code block.
type QueryBlockSpec struct {
	From     string `json:"from"`
	Status   string `json:"status"`
	Category string `json:"category,omitempty"`
	Priority string `json:"priority,omitempty"`
	Folder   string `json:"folder,omitempty"`
	Search   string `json:"search,omitempty"`
	Limit    int    `json:"limit"`
	Title    string `json:"title,omitempty"`
}

// QueryNoteResult represents a note or event item returned by ExecuteQueryBlock.
type QueryNoteResult struct {
	Path      string `json:"path"`
	Title     string `json:"title"`
	Snippet   string `json:"snippet,omitempty"`
	MatchType string `json:"matchType,omitempty"`
}

// QueryBlockResult contains the parsed spec and matching todos or notes for a query block.
type QueryBlockResult struct {
	Spec  QueryBlockSpec    `json:"spec"`
	Todos []todos.Todo      `json:"todos"`
	Notes []QueryNoteResult `json:"notes"`
}

// ParseQueryBlockSpec parses a `query` or `tasks` fenced code block body into structured filter options.
func ParseQueryBlockSpec(code, language string) QueryBlockSpec {
	defaultFrom := "all"
	if strings.EqualFold(strings.TrimSpace(language), "tasks") {
		defaultFrom = "todos"
	}
	defaultStatus := "all"
	if defaultFrom == "todos" {
		defaultStatus = "open"
	}

	spec := QueryBlockSpec{
		From:   defaultFrom,
		Status: defaultStatus,
		Limit:  defaultQueryBlockLimit,
	}

	hasExplicitStatus := false
	normalized := strings.ReplaceAll(code, "\r\n", "\n")
	for _, rawLine := range strings.Split(normalized, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		colonIdx := strings.IndexByte(line, ':')
		if colonIdx <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colonIdx]))
		val := strings.TrimSpace(line[colonIdx+1:])
		if val == "" {
			continue
		}
		switch key {
		case "from":
			lower := strings.ToLower(val)
			switch lower {
			case "notes", "todos", "events", "all":
				spec.From = lower
				if lower == "todos" && !hasExplicitStatus {
					spec.Status = "open"
				}
			}
		case "status":
			lower := strings.ToLower(val)
			switch lower {
			case "open", "completed", "all":
				spec.Status = lower
				hasExplicitStatus = true
			}
		case "category":
			spec.Category = val
		case "priority":
			spec.Priority = val
		case "folder":
			spec.Folder = val
		case "search":
			spec.Search = val
		case "title":
			spec.Title = val
		case "limit":
			if parsed, err := strconv.Atoi(val); err == nil && parsed > 0 {
				if parsed > maxQueryBlockLimit {
					parsed = maxQueryBlockLimit
				}
				spec.Limit = parsed
			}
		}
	}
	return spec
}

// ExecuteQueryBlock parses and executes a `query` or `tasks` block against the active Mind.
func (s *WorkspaceService) ExecuteQueryBlock(ctx context.Context, code, language string) (QueryBlockResult, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return QueryBlockResult{}, err
	}

	spec := ParseQueryBlockSpec(code, language)
	if spec.From == "todos" {
		items, todoErr := s.executeTodoQuery(ctx, active, spec)
		if todoErr != nil {
			return QueryBlockResult{}, todoErr
		}
		return QueryBlockResult{
			Spec:  spec,
			Todos: items,
			Notes: []QueryNoteResult{},
		}, nil
	}

	notes, noteErr := s.executeNoteQuery(ctx, active, spec)
	if noteErr != nil {
		return QueryBlockResult{}, noteErr
	}
	return QueryBlockResult{
		Spec:  spec,
		Todos: []todos.Todo{},
		Notes: notes,
	}, nil
}

func (s *WorkspaceService) executeTodoQuery(ctx context.Context, active *mind.Mind, spec QueryBlockSpec) ([]todos.Todo, error) {
	rawTodos, err := s.ListTodos(ctx, spec.Status)
	if err != nil {
		return nil, err
	}
	titleByPath := make(map[string]string)
	if spec.Search != "" {
		if idx := s.search.getCachedIndexer(active.Manifest.MindID); idx != nil {
			if recs, listErr := idx.ListIndexedFiles(ctx); listErr == nil {
				for _, r := range recs {
					if r.Title != "" {
						titleByPath[r.Path] = r.Title
					}
				}
			} else {
				s.logger.Warn("query block indexed title lookup failed", "mindId", active.Manifest.MindID, "error", listErr)
			}
		} else if files, listErr := s.ListFiles(ctx); listErr == nil {
			for _, f := range files {
				if !f.IsDir && f.Title != "" {
					titleByPath[f.Path] = f.Title
				}
			}
		} else {
			s.logger.Warn("query block file title lookup failed", "mindId", active.Manifest.MindID, "error", listErr)
		}
	}

	out := make([]todos.Todo, 0)
	folderPrefix := strings.ToLower(spec.Folder)
	needle := strings.ToLower(spec.Search)
	for _, item := range rawTodos {
		if spec.Status == "open" && item.Completed {
			continue
		}
		if spec.Status == "completed" && !item.Completed {
			continue
		}
		if spec.Category != "" && !strings.EqualFold(item.Category, spec.Category) {
			continue
		}
		if spec.Priority != "" && !strings.EqualFold(item.Priority, spec.Priority) {
			continue
		}
		if folderPrefix != "" && !strings.HasPrefix(strings.ToLower(item.SourcePath), folderPrefix) {
			continue
		}
		if needle != "" {
			sourceLabel := queryNoteTitleFromPath(item.SourcePath, titleByPath[item.SourcePath])
			hay := strings.ToLower(item.Body + " " + sourceLabel + " " + item.SourcePath)
			if !strings.Contains(hay, needle) {
				continue
			}
		}
		out = append(out, item)
		if len(out) >= spec.Limit {
			break
		}
	}
	return out, nil
}

func (s *WorkspaceService) executeNoteQuery(ctx context.Context, active *mind.Mind, spec QueryBlockSpec) ([]QueryNoteResult, error) {
	var results []QueryNoteResult
	if spec.Search != "" {
		hits, searchErr := s.search.searchNotes(ctx, active, spec.Search)
		if searchErr != nil {
			return nil, searchErr
		}
		seenPaths := make(map[string]bool, len(hits))
		for _, h := range hits {
			if h.MatchType == "semantic" || seenPaths[h.Path] {
				continue
			}
			seenPaths[h.Path] = true
			results = append(results, QueryNoteResult{
				Path:      h.Path,
				Title:     queryNoteTitleFromPath(h.Path, h.Title),
				Snippet:   h.Snippet,
				MatchType: h.MatchType,
			})
		}

		if spec.From == "all" {
			var eventPaths []string
			for _, r := range results {
				if strings.HasPrefix(strings.ToLower(r.Path), "events/") {
					eventPaths = append(eventPaths, r.Path)
					if len(eventPaths) >= maxLinkedEventExpansion {
						break
					}
				}
			}
			if len(eventPaths) > 0 {
				linkedNotes := s.resolveLinkedNotesForEvents(ctx, active, eventPaths)
				for _, ln := range linkedNotes {
					if strings.HasPrefix(strings.ToLower(ln.Path), "events/") || seenPaths[ln.Path] {
						continue
					}
					seenPaths[ln.Path] = true
					results = append(results, ln)
				}
			}
		}
	} else {
		files, listErr := s.ListFiles(ctx)
		if listErr != nil {
			return nil, listErr
		}
		for _, f := range files {
			if f.IsDir || !strings.HasSuffix(strings.ToLower(f.Path), ".md") {
				continue
			}
			results = append(results, QueryNoteResult{
				Path:  f.Path,
				Title: queryNoteTitleFromPath(f.Path, f.Title),
			})
		}
	}

	out := make([]QueryNoteResult, 0)
	folderPrefix := strings.ToLower(spec.Folder)
	for _, item := range results {
		isEvent := strings.HasPrefix(strings.ToLower(item.Path), "events/")
		if spec.From == "events" && !isEvent {
			continue
		}
		if (spec.From == "notes" || spec.From == "all") && isEvent {
			continue
		}
		if folderPrefix != "" && !strings.HasPrefix(strings.ToLower(item.Path), folderPrefix) {
			continue
		}
		out = append(out, item)
		if len(out) >= spec.Limit {
			break
		}
	}
	return out, nil
}

func (s *WorkspaceService) resolveLinkedNotesForEvents(ctx context.Context, active *mind.Mind, eventPaths []string) []QueryNoteResult {
	var idx *index.Indexer
	if ensured, err := s.search.ensureIndexer(ctx, active); err == nil {
		idx = ensured
	} else {
		s.logger.Warn("query block indexer unavailable, falling back to event file scan", "mindId", active.Manifest.MindID, "error", err)
	}

	fileByPath := make(map[string]ExplorerFile)
	fileByStem := make(map[string]ExplorerFile)
	aliasToPath := make(map[string]string)
	if files, err := s.ListFiles(ctx); err == nil {
		for _, f := range files {
			if f.IsDir || !strings.HasSuffix(strings.ToLower(f.Path), ".md") {
				continue
			}
			fileByPath[strings.ToLower(f.Path)] = f
			stem := strings.ToLower(strings.TrimSuffix(path.Base(f.Path), ".md"))
			if _, exists := fileByStem[stem]; !exists {
				fileByStem[stem] = f
			}
			for _, alias := range f.Aliases {
				key := strings.ToLower(strings.TrimSpace(alias))
				if key != "" {
					if _, exists := aliasToPath[key]; !exists {
						aliasToPath[key] = f.Path
					}
				}
			}
		}
	} else {
		s.logger.Warn("query block ListFiles failed during link resolution", "mindId", active.Manifest.MindID, "error", err)
	}

	var targets []string
	dbQueryOK := false
	if idx != nil {
		dbTargets, qErr := idx.GetOutgoingLinkTargets(ctx, eventPaths)
		if qErr != nil {
			s.logger.Warn("query block outgoing link lookup failed, falling back to event file scan", "mindId", active.Manifest.MindID, "error", qErr)
		} else {
			targets = dbTargets
			dbQueryOK = true
		}
	}
	if !dbQueryOK {
		seenTargets := make(map[string]bool)
		for _, ep := range eventPaths {
			raw, readErr := active.FS.ReadFile(ctx, ep)
			if readErr != nil {
				s.logger.Warn("query block event read failed during link scan", "mindId", active.Manifest.MindID, "path", ep, "error", readErr)
				continue
			}
			for _, m := range queryWikiTargetRe.FindAllStringSubmatch(string(raw), -1) {
				rawTarget := strings.TrimSpace(m[1])
				if rawTarget == "" || strings.HasPrefix(rawTarget, "events/") || strings.HasPrefix(rawTarget, "assets/") {
					continue
				}
				if !seenTargets[rawTarget] {
					seenTargets[rawTarget] = true
					targets = append(targets, rawTarget)
				}
			}
		}
	}

	var out []QueryNoteResult
	for _, target := range targets {
		lower := strings.ToLower(strings.TrimSpace(target))
		if lower == "" || strings.HasPrefix(lower, "events/") || strings.HasPrefix(lower, "assets/") {
			continue
		}
		norm := lower
		if !strings.HasSuffix(norm, ".md") {
			norm += ".md"
		}
		var resolvedPath string
		if direct, ok := fileByPath[norm]; ok {
			resolvedPath = direct.Path
		} else {
			stem := strings.ToLower(strings.TrimSuffix(path.Base(target), ".md"))
			if byStem, ok := fileByStem[stem]; ok {
				resolvedPath = byStem.Path
			} else if byAlias, ok := aliasToPath[lower]; ok {
				resolvedPath = byAlias
			}
		}
		if resolvedPath == "" {
			continue
		}
		matched := fileByPath[strings.ToLower(resolvedPath)]
		out = append(out, QueryNoteResult{
			Path:  resolvedPath,
			Title: queryNoteTitleFromPath(resolvedPath, matched.Title),
		})
	}
	return out
}

func queryNoteTitleFromPath(relPath, title string) string {
	if trimmed := strings.TrimSpace(title); trimmed != "" {
		return trimmed
	}
	return strings.TrimSuffix(path.Base(relPath), ".md")
}
