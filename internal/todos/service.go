package todos

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/darin/braindump/internal/ports"
)

// Service provides atomic bi-directional todo mutations and Mind-wide queries.
type Service struct {
	mindFS    ports.MindFS
	clock     ports.Clock
	bus       ports.WindowEventBus
	fileMu    sync.Mutex
	fileLocks map[string]*sync.Mutex
}

// NewService constructs a Todo Service with required dependencies.
// It fails fast if any dependency is nil.
func NewService(mindFS ports.MindFS, clock ports.Clock, bus ports.WindowEventBus) (*Service, error) {
	if mindFS == nil {
		return nil, fmt.Errorf("%w: mindFS is required", ErrInvalidTodoInput)
	}
	if clock == nil {
		return nil, fmt.Errorf("%w: clock is required", ErrInvalidTodoInput)
	}
	if bus == nil {
		return nil, fmt.Errorf("%w: event bus is required", ErrInvalidTodoInput)
	}
	return &Service{
		mindFS:    mindFS,
		clock:     clock,
		bus:       bus,
		fileLocks: make(map[string]*sync.Mutex),
	}, nil
}

func (s *Service) lockForPath(cleanPath string) *sync.Mutex {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	mu, ok := s.fileLocks[cleanPath]
	if !ok {
		mu = &sync.Mutex{}
		s.fileLocks[cleanPath] = mu
	}
	return mu
}

// ToggleTodo atomically flips a todo's checkbox and updates/removes [completed:: YYYY-MM-DD].
func (s *Service) ToggleTodo(ctx context.Context, req ToggleRequest) (Todo, error) {
	if strings.TrimSpace(req.LineFingerprint) == "" {
		return Todo{}, fmt.Errorf("%w: lineFingerprint is required", ErrInvalidTodoInput)
	}

	today := s.clock.Now().Format("2006-01-02")
	var setProps map[string]string
	var removeKeys []string
	if req.Completed {
		setProps = map[string]string{"completed": today}
	} else {
		removeKeys = []string{"completed"}
	}
	completed := req.Completed
	return s.mutateLine(ctx, req.SourcePath, req.LineNumber, req.LineFingerprint, &completed, setProps, removeKeys)
}

// UpdateTodoProperties atomically sets and/or removes inline [key:: value] properties on a todo line.
func (s *Service) UpdateTodoProperties(ctx context.Context, req UpdatePropertiesRequest) (Todo, error) {
	if strings.TrimSpace(req.LineFingerprint) == "" {
		return Todo{}, fmt.Errorf("%w: lineFingerprint is required", ErrInvalidTodoInput)
	}
	for k, v := range req.Set {
		cleanKey := strings.TrimSpace(k)
		if cleanKey == "" || strings.ContainsAny(cleanKey, " \t[]\r\n") || strings.Contains(cleanKey, "::") {
			return Todo{}, fmt.Errorf("%w: invalid property key %q", ErrInvalidTodoInput, k)
		}
		if strings.ContainsAny(v, "[]\r\n") {
			return Todo{}, fmt.Errorf("%w: invalid property value for %q", ErrInvalidTodoInput, k)
		}
	}
	return s.mutateLine(ctx, req.SourcePath, req.LineNumber, req.LineFingerprint, nil, req.Set, req.Remove)
}

func (s *Service) mutateLine(
	ctx context.Context,
	sourcePath string,
	lineNumber int,
	lineFingerprint string,
	setCheck *bool,
	setProps map[string]string,
	removeKeys []string,
) (Todo, error) {
	cleanPath, err := ports.NormalizeMindPath(sourcePath, ports.WriteScopeUser, false)
	if err != nil {
		return Todo{}, err
	}
	if !isQueryEligibleMarkdown(cleanPath) {
		return Todo{}, fmt.Errorf("%w: %s is not an editable note or event markdown file", ErrInvalidTodoInput, cleanPath)
	}
	scope := ports.WriteScopeUser
	if ClassifySourceKind(cleanPath) == SourceKindEvent {
		scope = ports.WriteScopeEventEngine
	}

	mu := s.lockForPath(cleanPath)
	mu.Lock()
	defer mu.Unlock()

	raw, err := s.mindFS.ReadFile(ctx, cleanPath)
	if err != nil {
		return Todo{}, err
	}

	parsedTodos, err := ParseDocument(cleanPath, raw)
	if err != nil {
		return Todo{}, err
	}

	targetIdx := -1
	var fpMatches []int
	for i, td := range parsedTodos {
		if td.LineFingerprint == lineFingerprint {
			fpMatches = append(fpMatches, i)
			if td.LineNumber == lineNumber {
				targetIdx = i
				break
			}
		}
	}

	if targetIdx < 0 {
		switch len(fpMatches) {
		case 0:
			return Todo{}, fmt.Errorf("%w: fingerprint %s not found in %s", ErrTodoConflict, lineFingerprint, cleanPath)
		case 1:
			targetIdx = fpMatches[0]
		default:
			return Todo{}, fmt.Errorf("%w: fingerprint %s is ambiguous (%d matches) in %s", ErrTodoConflict, lineFingerprint, len(fpMatches), cleanPath)
		}
	}

	targetTodo := parsedTodos[targetIdx]

	hasBOM := bytes.HasPrefix(raw, []byte("\uFEFF"))
	content := strings.TrimPrefix(string(raw), "\uFEFF")
	hasCRLF := strings.Contains(content, "\r\n")
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	if targetTodo.LineNumber < 1 || targetTodo.LineNumber > len(lines) {
		return Todo{}, fmt.Errorf("%w: line %d out of bounds in %s", ErrTodoConflict, targetTodo.LineNumber, cleanPath)
	}

	rewritten, err := rewriteTodoLine(lines[targetTodo.LineNumber-1], setCheck, setProps, removeKeys)
	if err != nil {
		return Todo{}, err
	}
	lines[targetTodo.LineNumber-1] = rewritten

	joined := strings.Join(lines, "\n")
	if hasCRLF {
		joined = strings.ReplaceAll(joined, "\n", "\r\n")
	}
	if hasBOM {
		joined = "\uFEFF" + joined
	}

	updatedBytes := []byte(joined)
	if err := s.mindFS.WriteFileAtomic(ctx, cleanPath, updatedBytes, scope); err != nil {
		return Todo{}, err
	}

	reparsed, err := ParseDocument(cleanPath, updatedBytes)
	if err != nil {
		return Todo{}, err
	}
	var updatedTodo Todo
	found := false
	for _, td := range reparsed {
		if td.LineNumber == targetTodo.LineNumber {
			updatedTodo = td
			found = true
			break
		}
	}
	if !found {
		return Todo{}, fmt.Errorf("%w: mutated line %d disappeared on reparse", ErrTodoNotFound, targetTodo.LineNumber)
	}

	s.bus.Emit(TopicTodoUpdated, TodoUpdatedEvent{
		TodoID:          updatedTodo.TodoID,
		SourcePath:      updatedTodo.SourcePath,
		SourceKind:      updatedTodo.SourceKind,
		LineNumber:      updatedTodo.LineNumber,
		LineFingerprint: updatedTodo.LineFingerprint,
		Completed:       updatedTodo.Completed,
		Body:            updatedTodo.Body,
		Category:        updatedTodo.Category,
		DueDate:         updatedTodo.DueDate,
		Priority:        updatedTodo.Priority,
		CompletedDate:   updatedTodo.CompletedDate,
		Properties:      updatedTodo.Properties,
		UpdatedAt:       s.clock.Now(),
	})

	return updatedTodo, nil
}

// QueryTodos scans all eligible Markdown files in the Mind and returns matching todos.
func (s *Service) QueryTodos(ctx context.Context, filter QueryFilter) ([]Todo, error) {
	return QueryTodos(ctx, s.mindFS, filter)
}

// QueryTodos scans all eligible Markdown files in mindFS and returns todos matching filter.
func QueryTodos(ctx context.Context, mindFS ports.MindFS, filter QueryFilter) ([]Todo, error) {
	if mindFS == nil {
		return nil, fmt.Errorf("%w: mindFS is required", ErrInvalidTodoInput)
	}
	entries, err := mindFS.ListFiles(ctx)
	if err != nil {
		return nil, err
	}

	var results []Todo
	searchLower := strings.ToLower(strings.TrimSpace(filter.SearchText))
	catFilter := strings.TrimSpace(filter.Category)
	kindFilter := strings.TrimSpace(filter.SourceKind)
	dueBefore := strings.TrimSpace(filter.DueBefore)

	for _, entry := range entries {
		if !isQueryEligibleMarkdown(entry.RelPath) {
			continue
		}
		if kindFilter != "" && ClassifySourceKind(entry.RelPath) != kindFilter {
			continue
		}
		raw, err := mindFS.ReadFile(ctx, entry.RelPath)
		if err != nil {
			return nil, err
		}
		docTodos, err := ParseDocument(entry.RelPath, raw)
		if err != nil {
			return nil, err
		}
		for _, td := range docTodos {
			if !matchesFilter(td, filter.Completed, catFilter, dueBefore, searchLower) {
				continue
			}
			results = append(results, td)
		}
	}

	sort.Slice(results, func(i, j int) bool {
		if results[i].SourcePath != results[j].SourcePath {
			return results[i].SourcePath < results[j].SourcePath
		}
		return results[i].LineNumber < results[j].LineNumber
	})
	return results, nil
}

func matchesFilter(td Todo, completed CompletionFilter, catFilter, dueBefore, searchLower string) bool {
	switch completed {
	case FilterOpen:
		if td.Completed {
			return false
		}
	case FilterDone:
		if !td.Completed {
			return false
		}
	}
	if catFilter != "" && !strings.EqualFold(td.Category, catFilter) {
		return false
	}
	if dueBefore != "" {
		if td.DueDate == "" || td.DueDate >= dueBefore {
			return false
		}
	}
	if searchLower != "" {
		if !todoMatchesSearch(td, searchLower) {
			return false
		}
	}
	return true
}

func todoMatchesSearch(td Todo, searchLower string) bool {
	if strings.Contains(strings.ToLower(td.Body), searchLower) ||
		strings.Contains(strings.ToLower(td.Category), searchLower) ||
		strings.Contains(strings.ToLower(td.SourcePath), searchLower) {
		return true
	}
	for _, v := range td.Properties {
		if strings.Contains(strings.ToLower(v), searchLower) {
			return true
		}
	}
	return false
}

// GroupTodos organizes todos into deterministically sorted groups by category, due date, or source path.
func GroupTodos(items []Todo, by GroupBy) []TodoGroup {
	buckets := make(map[string][]Todo)
	for _, td := range items {
		var key string
		switch by {
		case GroupByCategory:
			key = td.Category
		case GroupByPriority:
			key = td.Priority
		case GroupByDue:
			key = td.DueDate
		case GroupBySource:
			key = td.SourcePath
		default:
			key = td.Category
		}
		buckets[key] = append(buckets[key], td)
	}

	keys := make([]string, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	groups := make([]TodoGroup, 0, len(keys))
	for _, k := range keys {
		groups = append(groups, TodoGroup{
			Key:   k,
			Todos: buckets[k],
		})
	}
	return groups
}
