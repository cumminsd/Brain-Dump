package bootstrap

import (
	"context"
	"errors"
	"strings"

	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/mdmeta"
)

// ApplyFrontmatter replaces leading YAML frontmatter with the provided entries and returns updated Markdown.
func (s *WorkspaceService) ApplyFrontmatter(_ context.Context, markdown string, entries []mdmeta.FrontmatterEntry) string {
	return mdmeta.ApplyFrontmatterEntries(markdown, entries)
}

// RenameTranscriptSpeaker renames a speaker label across transcript lines in Event Markdown.
func (s *WorkspaceService) RenameTranscriptSpeaker(_ context.Context, markdown, oldName, newName string) string {
	return events.RenameTranscriptSpeaker(markdown, oldName, newName)
}

// UpsertEventSummary inserts or updates the `## Summary` section in Event Markdown.
func (s *WorkspaceService) UpsertEventSummary(_ context.Context, markdown, summaryText string) string {
	return events.UpsertEventSummary(markdown, summaryText)
}

// EventCardDTO represents a compiled Event card for footer previews and Daily Notes.
type EventCardDTO struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Title     string `json:"title"`
	Category  string `json:"category,omitempty"`
	CreatedAt string `json:"createdAt"`
	Body      string `json:"body"`
}

// GetEventCard compiles an Event card from either liveMarkdown (when non-empty) or disk.
func (s *WorkspaceService) GetEventCard(ctx context.Context, eventPath, liveMarkdown string) (EventCardDTO, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return EventCardDTO{}, err
	}
	cleanPath, err := normalizeMarkdownRelPath(eventPath)
	if err != nil {
		return EventCardDTO{}, err
	}
	if !strings.HasPrefix(cleanPath, "events/") {
		return EventCardDTO{}, errors.New("eventPath must be inside events/")
	}
	content := liveMarkdown
	if content == "" {
		raw, readErr := active.FS.ReadFile(ctx, cleanPath)
		if readErr != nil {
			s.logger.Warn("get event card read failed", "mindId", active.Manifest.MindID, "path", cleanPath, "error", readErr)
			return EventCardDTO{}, readErr
		}
		content = string(raw)
	}

	fm := mdmeta.ParseFrontmatter(content)
	category := ""
	if strings.TrimSpace(fm.Frontmatter.Category) != "" {
		category = mdmeta.NormalizeEventCategory(fm.Frontmatter.Category)
	}

	_, bodyRaw, _ := mdmeta.SplitFrontmatter(content)
	bodyLines := strings.Split(bodyRaw, "\n")
	title := events.ExtractEventTitle(cleanPath, content)
	bodyStart := 0
	for i, line := range bodyLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "# ") {
			bodyStart = i + 1
		}
		break
	}
	body := strings.TrimSpace(strings.Join(bodyLines[bodyStart:], "\n"))

	createdAt := ""
	if ts, ok := mdmeta.ParseEventTimestampFromPath(cleanPath); ok {
		createdAt = ts.Format("2006-01-02T15:04:05")
	}

	return EventCardDTO{
		ID:        cleanPath,
		Path:      cleanPath,
		Title:     title,
		Category:  category,
		CreatedAt: createdAt,
		Body:      body,
	}, nil
}
