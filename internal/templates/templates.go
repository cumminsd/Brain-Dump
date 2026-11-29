// Package templates loads Markdown templates from a Mind and materializes unresolved
// [[WikiLinks]] into Notes. Materialization happens only on explicit user action;
// nothing in this package watches or reacts to typing.
package templates

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/darin/braindump/internal/ports"
)

var (
	ErrNilClock            = errors.New("templates: Clock dependency is required")
	ErrNilMindFS           = errors.New("templates: MindFS is required")
	ErrInvalidTemplateName = errors.New("templates: invalid template name")
	ErrTemplateNotFound    = errors.New("templates: template not found")
	ErrEmptyTarget         = errors.New("templates: link target is empty")
)

const (
	templatesDir = "templates"
	noteExt      = ".md"
)

// Note is the result of materializing a link target.
type Note struct {
	RelPath string
	Content string
	Created bool // false when the Note already existed and was returned untouched
}

// Service renders templates and creates Notes on demand.
type Service struct {
	clock ports.Clock
	// mu serializes check-then-create so two simultaneous clicks cannot clobber each other.
	mu sync.Mutex
}

func NewService(clock ports.Clock) (*Service, error) {
	if clock == nil {
		return nil, ErrNilClock
	}
	return &Service{clock: clock}, nil
}

// List returns template names (without .md) found directly in templates/, sorted.
func (s *Service) List(ctx context.Context, fs ports.MindFS) ([]string, error) {
	if fs == nil {
		return nil, ErrNilMindFS
	}
	entries, err := fs.ListFiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("templates: list files: %w", err)
	}
	var names []string
	for _, e := range entries {
		dir, base := path.Split(e.RelPath)
		if dir == templatesDir+"/" && strings.HasSuffix(base, noteExt) {
			names = append(names, strings.TrimSuffix(base, noteExt))
		}
	}
	sort.Strings(names)
	return names, nil
}

// Load reads templates/<name>.md.
func (s *Service) Load(ctx context.Context, fs ports.MindFS, name string) (string, error) {
	if fs == nil {
		return "", ErrNilMindFS
	}
	if name == "" || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("%w: %q", ErrInvalidTemplateName, name)
	}
	data, err := fs.ReadFile(ctx, path.Join(templatesDir, name+noteExt))
	if errors.Is(err, ports.ErrFileNotFound) {
		return "", fmt.Errorf("%w: %s", ErrTemplateNotFound, name)
	}
	if err != nil {
		return "", fmt.Errorf("templates: read %s: %w", name, err)
	}
	return string(data), nil
}

// Render substitutes {{date}}, {{time}}, {{datetime}} (from the injected Clock) and {{title}}.
// Unknown placeholders are left untouched.
func (s *Service) Render(tpl, title string) string {
	now := s.clock.Now()
	vals := map[string]string{
		"date":     now.Format("2006-01-02"),
		"time":     now.Format("15:04"),
		"datetime": now.Format("2006-01-02T15:04"),
		"title":    title,
	}
	var b strings.Builder
	for {
		start := strings.Index(tpl, "{{")
		if start < 0 {
			b.WriteString(tpl)
			break
		}
		end := strings.Index(tpl[start:], "}}")
		if end < 0 {
			b.WriteString(tpl)
			break
		}
		end += start
		b.WriteString(tpl[:start])
		key := strings.TrimSpace(tpl[start+2 : end])
		if v, ok := vals[key]; ok {
			b.WriteString(v)
		} else {
			b.WriteString(tpl[start : end+2])
		}
		tpl = tpl[end+2:]
	}
	return b.String()
}

// NormalizeTarget strips [[ ]], |alias, #heading and a trailing .md, and cleans the path.
func NormalizeTarget(link string) (string, error) {
	t := strings.TrimSpace(link)
	t = strings.TrimPrefix(t, "[[")
	t = strings.TrimSuffix(t, "]]")
	if i := strings.Index(t, "|"); i >= 0 {
		t = t[:i]
	}
	if i := strings.Index(t, "#"); i >= 0 {
		t = t[:i]
	}
	t = strings.TrimSpace(strings.ReplaceAll(t, `\`, "/"))
	t = strings.TrimSuffix(t, noteExt)
	if t == "" {
		return "", ErrEmptyTarget
	}
	return path.Clean(t), nil
}

// MaterializeUnresolvedLink creates the Note a WikiLink points to. It must only be called
// in response to an explicit user click. An existing Note is returned unmodified. A new Note
// is rendered from templates/<templateName>.md, or "# <Title>\n" when templateName is empty.
func (s *Service) MaterializeUnresolvedLink(ctx context.Context, fs ports.MindFS, targetLink, templateName string) (Note, error) {
	if fs == nil {
		return Note{}, ErrNilMindFS
	}
	target, err := NormalizeTarget(targetLink)
	if err != nil {
		return Note{}, err
	}
	rel, err := ports.NormalizeMindPath(target+noteExt, ports.WriteScopeUser, true)
	if err != nil {
		return Note{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	existing, err := fs.ReadFile(ctx, rel)
	if err == nil {
		return Note{RelPath: rel, Content: string(existing)}, nil
	}
	if !errors.Is(err, ports.ErrFileNotFound) {
		return Note{}, fmt.Errorf("templates: inspect %s: %w", rel, err)
	}

	title := strings.TrimSuffix(path.Base(rel), noteExt)
	content := "# " + title + "\n"
	if templateName != "" {
		tpl, err := s.Load(ctx, fs, templateName)
		if err != nil {
			return Note{}, err
		}
		content = s.Render(tpl, title)
	}
	if err := fs.WriteFileAtomic(ctx, rel, []byte(content), ports.WriteScopeUser); err != nil {
		return Note{}, fmt.Errorf("templates: create %s: %w", rel, err)
	}
	return Note{RelPath: rel, Content: content, Created: true}, nil
}
