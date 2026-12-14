package events

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/darin/braindump/internal/mdmeta"
	"github.com/darin/braindump/internal/ports"
)

func (s *Service) nextShortID() string {
	seq := s.seq.Add(1)
	var b [3]byte
	if _, err := rand.Read(b[:]); err == nil {
		return fmt.Sprintf("%s%x", hex.EncodeToString(b[:]), seq&0xff)
	}
	return fmt.Sprintf("%08x", seq)
}

func (s *Service) allocateEventPath(ctx context.Context, mindFS ports.MindFS, occurredAt time.Time, shortID string) (string, time.Time, error) {
	for offset := 0; offset < 24*60; offset++ {
		candidateTime := occurredAt.Add(time.Duration(offset) * time.Minute)
		cand := "events/" + candidateTime.Format("2006-01-02T15-04") + ".md"
		if _, err := mindFS.ReadFile(ctx, cand); errors.Is(err, ports.ErrFileNotFound) {
			return cand, candidateTime, nil
		} else if err != nil {
			return "", time.Time{}, err
		}
	}
	// Fallback only if all 1,440 minutes in a 24-hour window are occupied.
	for attempt := 0; attempt < 16; attempt++ {
		suffix := shortID
		if attempt > 0 {
			suffix = fmt.Sprintf("%s%d", shortID, attempt)
		}
		cand := fmt.Sprintf("events/%s-%s.md", occurredAt.Format("2006-01-02T15-04"), suffix)
		if _, err := mindFS.ReadFile(ctx, cand); errors.Is(err, ports.ErrFileNotFound) {
			return cand, occurredAt, nil
		} else if err != nil {
			return "", time.Time{}, err
		}
	}
	return "", time.Time{}, fmt.Errorf("events: failed to allocate unique event path for %s", occurredAt.Format(time.RFC3339))
}

// CreateEvent creates a new guarded Event file under events/YYYY-MM-DDTHH-mm.md
// (advancing by 1 minute on same-minute collision), reconciles existing linked Note footers,
// and emits TopicEventCreated.
func (s *Service) CreateEvent(ctx context.Context, mindFS ports.MindFS, req CreateEventRequest) (EventRecord, error) {
	if mindFS == nil {
		return EventRecord{}, ErrNilMindFS
	}

	occurredAt := req.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = s.clock.Now()
	}

	body := req.Body
	if req.TemplateName != "" {
		tpl, err := s.tplSvc.Load(ctx, mindFS, req.TemplateName)
		if err != nil {
			return EventRecord{}, err
		}
		rendered := s.tplSvc.Render(tpl, req.Title)
		if strings.TrimSpace(body) != "" {
			body = strings.TrimRight(rendered, "\n") + "\n\n" + body
		} else {
			body = rendered
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	shortID := s.nextShortID()
	relPath, resolvedAt, err := s.allocateEventPath(ctx, mindFS, occurredAt, shortID)
	if err != nil {
		return EventRecord{}, err
	}
	occurredAt = resolvedAt

	normLinks := make([]string, 0, len(req.Links))
	seenLinks := make(map[string]struct{}, len(req.Links))
	for _, l := range req.Links {
		if norm, ok := normalizeNoteTarget(l); ok {
			if _, exists := seenLinks[norm]; !exists {
				seenLinks[norm] = struct{}{}
				normLinks = append(normLinks, strings.TrimSuffix(norm, ".md"))
			}
		}
	}

	rec := EventRecord{
		ID:             "evt_" + shortID,
		RelPath:        relPath,
		Title:          strings.TrimSpace(req.Title),
		Category:       strings.TrimSpace(req.Category),
		OccurredAt:     occurredAt,
		Links:          normLinks,
		Tags:           append([]string(nil), req.Tags...),
		AudioAssetPath: strings.TrimSpace(req.AudioAssetPath),
		Body:           body,
	}
	rec.RawMarkdown = renderEventMarkdown(rec)

	if err := mindFS.WriteFileAtomic(ctx, rec.RelPath, []byte(rec.RawMarkdown), ports.WriteScopeEventEngine); err != nil {
		return EventRecord{}, err
	}

	// Reconcile existing linked Note footers on disk.
	targetNotes := extractNoteWikiLinks(rec.RelPath, rec.RawMarkdown)
	ref := LinkedEventRef{
		RelPath:    rec.RelPath,
		OccurredAt: rec.OccurredAt,
		Title:      rec.Title,
	}
	for _, notePath := range targetNotes {
		if err := s.reconcileSingleNoteFooter(ctx, mindFS, notePath, rec.RelPath, &ref); err != nil {
			return EventRecord{}, err
		}
	}

	s.bus.Emit(TopicEventCreated, rec)
	return rec, nil
}

func (s *Service) reconcileSingleNoteFooter(
	ctx context.Context,
	mindFS ports.MindFS,
	notePath string,
	eventPath string,
	upsertRef *LinkedEventRef,
) error {
	noteBytes, err := mindFS.ReadFile(ctx, notePath)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			return nil // Unresolved [[WikiLinks]] are never auto-created!
		}
		return fmt.Errorf("events: read linked note %s: %w", notePath, err)
	}
	existingRefs := extractFooterRefs(string(noteBytes))
	filtered := make([]LinkedEventRef, 0, len(existingRefs)+1)
	for _, r := range existingRefs {
		if r.RelPath != eventPath {
			filtered = append(filtered, r)
		}
	}
	if upsertRef != nil {
		filtered = append(filtered, *upsertRef)
	}
	updated := s.ReconcileNoteFooter(string(noteBytes), filtered)
	if updated != string(noteBytes) {
		return mindFS.WriteFileAtomic(ctx, notePath, []byte(updated), ports.WriteScopeSystem)
	}
	return nil
}

func resolveUniqueNoteTargets(eventPath, raw string, resolveTarget func(string) string) map[string]struct{} {
	targets := extractNoteWikiLinks(eventPath, raw)
	out := make(map[string]struct{}, len(targets))
	for _, t := range targets {
		resolved := t
		if resolveTarget != nil {
			if candidate := resolveTarget(t); candidate != "" {
				resolved = candidate
			}
		}
		if norm, ok := normalizeNoteTarget(resolved); ok {
			out[norm] = struct{}{}
		}
	}
	return out
}

// ReconcileEventEdits updates Note ## Events footers on disk after an existing Event's
// title or WikiLinks are edited, adding/updating the event in currently linked Notes and
// removing it from Notes whose links were removed.
func (s *Service) ReconcileEventEdits(
	ctx context.Context,
	mindFS ports.MindFS,
	eventPath string,
	oldMarkdown string,
	newMarkdown string,
	resolveTarget func(raw string) string,
) ([]string, error) {
	if mindFS == nil {
		return nil, ErrNilMindFS
	}
	cleanPath, err := ports.NormalizeMindPath(eventPath, ports.WriteScopeEventEngine, false)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(cleanPath, "events/") || !strings.HasSuffix(strings.ToLower(cleanPath), ".md") {
		return nil, ErrInvalidEventPath
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	parsed := parseEventMarkdown(cleanPath, newMarkdown)
	occurredAt := parsed.CreatedAt
	if !parsed.HasCreatedAt {
		occurredAt = s.clock.Now()
	}
	ref := LinkedEventRef{
		RelPath:    cleanPath,
		OccurredAt: occurredAt,
		Title:      parsed.Title,
	}

	oldTargets := resolveUniqueNoteTargets(cleanPath, oldMarkdown, resolveTarget)
	newTargets := resolveUniqueNoteTargets(cleanPath, newMarkdown, resolveTarget)

	var modified []string
	for notePath := range newTargets {
		if err := s.reconcileSingleNoteFooter(ctx, mindFS, notePath, cleanPath, &ref); err != nil {
			return nil, err
		}
		modified = append(modified, notePath)
	}
	for notePath := range oldTargets {
		if _, stillLinked := newTargets[notePath]; !stillLinked {
			if err := s.reconcileSingleNoteFooter(ctx, mindFS, notePath, cleanPath, nil); err != nil {
				return nil, err
			}
			modified = append(modified, notePath)
		}
	}
	sort.Strings(modified)
	return modified, nil
}

// QuickCaptureEvent creates an Event from a Global Quick-Capture input string and optional linked Notes.
func (s *Service) QuickCaptureEvent(ctx context.Context, mindFS ports.MindFS, text string, linkedNotes []string) (EventRecord, error) {
	if mindFS == nil {
		return EventRecord{}, ErrNilMindFS
	}
	trimmed := strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if trimmed == "" {
		return EventRecord{}, ErrEmptyQuickCapture
	}
	title := deriveQuickCaptureTitle(trimmed)
	body := ""
	if idx := strings.IndexByte(trimmed, '\n'); idx >= 0 {
		body = strings.TrimSpace(trimmed[idx+1:])
	}
	return s.CreateEvent(ctx, mindFS, CreateEventRequest{
		Title: title,
		Body:  body,
		Links: linkedNotes,
	})
}

func deriveQuickCaptureTitle(text string) string {
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		t = strings.TrimLeft(t, "#")
		t = strings.TrimSpace(t)
		t = strings.TrimPrefix(t, "- [ ] ")
		t = strings.TrimPrefix(t, "- [x] ")
		t = strings.TrimPrefix(t, "- ")
		t = strings.TrimSpace(t)
		if t != "" {
			runes := []rune(t)
			if len(runes) > 80 {
				return strings.TrimSpace(string(runes[:80]))
			}
			return t
		}
	}
	return "Quick Capture"
}

// StreamEventBufferDelta parses [[WikiLinks]] and frontmatter links in memory and emits
// TopicEventLivePreview on WindowEventBus for every targeted Note.
func (s *Service) StreamEventBufferDelta(_ context.Context, eventPath, rawMarkdown string) ([]LivePreviewPayload, error) {
	cleanPath, err := ports.NormalizeMindPath(eventPath, ports.WriteScopeEventEngine, false)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(cleanPath, "events/") || !strings.HasSuffix(strings.ToLower(cleanPath), ".md") {
		return nil, ErrInvalidEventPath
	}

	parsed := parseEventMarkdown(cleanPath, rawMarkdown)
	occurredAt := parsed.CreatedAt
	if !parsed.HasCreatedAt {
		occurredAt = s.clock.Now()
	}
	targets := extractNoteWikiLinks(cleanPath, rawMarkdown)
	if len(targets) == 0 {
		return nil, nil
	}

	formatted := formatFooterLine(LinkedEventRef{
		RelPath:    cleanPath,
		OccurredAt: occurredAt,
		Title:      parsed.Title,
	})

	payloads := make([]LivePreviewPayload, 0, len(targets))
	for _, notePath := range targets {
		payload := LivePreviewPayload{
			EventPath:     cleanPath,
			TargetNote:    notePath,
			Title:         parsed.Title,
			OccurredAt:    occurredAt,
			FormattedLine: formatted,
			RawMarkdown:   rawMarkdown,
		}
		payloads = append(payloads, payload)
		s.bus.Emit(TopicEventLivePreview, payload)
	}
	return payloads, nil
}

// RescheduleEvent atomically updates created_at in Event YAML frontmatter, renames the Event file
// (and any owned assets/audio/<old-ts>.* file), rewrites all incoming links Mind-wide, re-sorts
// affected Note ## Events footers, and emits TopicEventRescheduled.
func (s *Service) RescheduleEvent(ctx context.Context, mindFS ports.MindFS, oldEventPath string, newOccurredAt time.Time) (RescheduleResult, error) {
	if mindFS == nil {
		return RescheduleResult{}, ErrNilMindFS
	}
	if newOccurredAt.IsZero() {
		return RescheduleResult{}, ErrInvalidTimestamp
	}

	oldClean, err := ports.NormalizeMindPath(oldEventPath, ports.WriteScopeEventEngine, true)
	if err != nil {
		return RescheduleResult{}, err
	}
	if !strings.HasPrefix(oldClean, "events/") || !strings.HasSuffix(strings.ToLower(oldClean), ".md") {
		return RescheduleResult{}, ErrInvalidEventPath
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	rawBytes, err := mindFS.ReadFile(ctx, oldClean)
	if err != nil {
		return RescheduleResult{}, err
	}

	parsed := parseEventMarkdown(oldClean, string(rawBytes))
	oldStem := eventStem(oldClean)
	oldDate := ""
	if parsed.HasCreatedAt {
		oldDate = parsed.CreatedAt.Format("2006-01-02")
	} else if len(oldStem) >= 10 {
		oldDate = oldStem[:10]
	}

	newBase := "events/" + newOccurredAt.Format("2006-01-02T15-04") + ".md"
	newClean := newBase
	if newBase != oldClean {
		if _, err := mindFS.ReadFile(ctx, newBase); err == nil {
			return RescheduleResult{}, fmt.Errorf("%w (%s)", ErrEventTimestampConflict, newBase)
		} else if !errors.Is(err, ports.ErrFileNotFound) {
			return RescheduleResult{}, err
		}
	}
	newStem := eventStem(newClean)

	var entries []ports.FileEntry
	if s.indexQuerier == nil {
		entries, err = mindFS.ListFiles(ctx)
		if err != nil {
			return RescheduleResult{}, err
		}
	}

	// Check for owned audio file assets/audio/<oldStem>.*
	oldAudioPath, newAudioPath, err := s.renameOwnedAudio(ctx, mindFS, entries, parsed.AudioAssetPath, oldStem, newStem)
	if err != nil {
		return RescheduleResult{}, err
	}

	// Update Event frontmatter (created_at + optional audio).
	updatedEventRaw := updateEventFrontmatter(string(rawBytes), newOccurredAt, oldAudioPath, newAudioPath)
	if err := mindFS.WriteFileAtomic(ctx, newClean, []byte(updatedEventRaw), ports.WriteScopeEventEngine); err != nil {
		return RescheduleResult{}, err
	}
	if newClean != oldClean {
		if err := mindFS.Remove(ctx, oldClean, ports.WriteScopeEventEngine); err != nil {
			return RescheduleResult{}, err
		}
	}

	candidatePaths, err := s.incomingMarkdownPathsLocked(ctx, mindFS, entries, oldClean, newClean)
	if err != nil {
		return RescheduleResult{}, err
	}

	var rewritten []string
	// Rewrite all incoming references across candidate .md files, and re-sort Note footers.
	for _, p := range candidatePaths {
		data, err := mindFS.ReadFile(ctx, p)
		if err != nil {
			if errors.Is(err, ports.ErrFileNotFound) {
				continue
			}
			return RescheduleResult{}, err
		}
		orig := string(data)
		updated, changed := rewriteEventReferencesInMarkdown(orig, oldStem, newStem, newOccurredAt, parsed.Title)

		if !strings.HasPrefix(p, "events/") {
			refs := extractFooterRefs(updated)
			if len(refs) > 0 {
				reconciled := s.ReconcileNoteFooter(updated, refs)
				if reconciled != updated {
					updated = reconciled
					changed = true
				}
			}
		}

		if changed && updated != orig {
			scope := ports.WriteScopeSystem
			if strings.HasPrefix(p, "events/") {
				scope = ports.WriteScopeEventEngine
			}
			if err := mindFS.WriteFileAtomic(ctx, p, []byte(updated), scope); err != nil {
				return RescheduleResult{}, err
			}
			rewritten = append(rewritten, p)
		}
	}
	sort.Strings(rewritten)

	newDate := newOccurredAt.Format("2006-01-02")
	affectedDates := []string{newDate}
	if oldDate != "" && oldDate != newDate {
		affectedDates = []string{oldDate, newDate}
		sort.Strings(affectedDates)
	}

	res := RescheduleResult{
		OldPath:        oldClean,
		NewPath:        newClean,
		OldAudioPath:   oldAudioPath,
		NewAudioPath:   newAudioPath,
		NewOccurredAt:  newOccurredAt,
		RewrittenFiles: rewritten,
		AffectedDates:  affectedDates,
	}
	s.bus.Emit(TopicEventRescheduled, res)
	return res, nil
}

// DeleteEvent removes an Event file from events/ and strips incoming references and Note footer entries Mind-wide.
func (s *Service) DeleteEvent(ctx context.Context, mindFS ports.MindFS, eventRelPath string) ([]string, error) {
	if s == nil {
		return nil, ErrNilMindFS
	}
	if mindFS == nil {
		return nil, ErrNilMindFS
	}
	clean := path.Clean(strings.ReplaceAll(strings.TrimSpace(eventRelPath), "\\", "/"))
	if !strings.HasPrefix(clean, "events/") || !strings.HasSuffix(strings.ToLower(clean), ".md") || strings.Contains(clean, "..") {
		return nil, fmt.Errorf("%w: %q", ErrInvalidEventPath, eventRelPath)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := mindFS.ReadFile(ctx, clean); err != nil {
		return nil, err
	}
	if err := mindFS.Remove(ctx, clean, ports.WriteScopeEventEngine); err != nil {
		return nil, err
	}

	stem := eventStem(clean)
	var entries []ports.FileEntry
	if s.indexQuerier == nil {
		var err error
		entries, err = mindFS.ListFiles(ctx)
		if err != nil {
			return nil, err
		}
	}

	candidatePaths, err := s.incomingMarkdownPathsLocked(ctx, mindFS, entries, clean)
	if err != nil {
		return nil, err
	}

	var modified []string
	for _, p := range candidatePaths {
		data, readErr := mindFS.ReadFile(ctx, p)
		if readErr != nil {
			if errors.Is(readErr, ports.ErrFileNotFound) {
				continue
			}
			return nil, readErr
		}
		orig := string(data)
		updated := orig

		if !strings.HasPrefix(p, "events/") {
			refs := extractFooterRefs(updated)
			if len(refs) > 0 {
				filtered := make([]LinkedEventRef, 0, len(refs))
				for _, r := range refs {
					if r.RelPath != clean {
						filtered = append(filtered, r)
					}
				}
				if len(filtered) != len(refs) {
					updated = s.ReconcileNoteFooter(updated, filtered)
				}
			}
		}

		if stripped, changed := removeEventLinksInMarkdown(updated, stem); changed {
			updated = stripped
		}

		if updated != orig {
			scope := ports.WriteScopeSystem
			if strings.HasPrefix(p, "events/") {
				scope = ports.WriteScopeEventEngine
			}
			if writeErr := mindFS.WriteFileAtomic(ctx, p, []byte(updated), scope); writeErr != nil {
				return nil, writeErr
			}
			modified = append(modified, p)
		}
	}
	sort.Strings(modified)
	return modified, nil
}

func (s *Service) renameOwnedAudio(ctx context.Context, mindFS ports.MindFS, entries []ports.FileEntry, fmAudio, oldStem, newStem string) (string, string, error) {
	if oldStem == newStem {
		return "", "", nil
	}
	expectedPrefix := "assets/audio/" + oldStem + "."
	var oldAudio string
	for _, e := range entries {
		if strings.HasPrefix(e.RelPath, expectedPrefix) {
			oldAudio = e.RelPath
			break
		}
	}
	if oldAudio == "" && fmAudio != "" {
		norm := strings.TrimPrefix(strings.ReplaceAll(fmAudio, "\\", "/"), "/")
		if strings.HasPrefix(norm, expectedPrefix) {
			if _, err := mindFS.ReadFile(ctx, norm); err == nil {
				oldAudio = norm
			}
		}
	}
	if oldAudio == "" {
		return "", "", nil
	}
	ext := path.Ext(oldAudio)
	newAudio := "assets/audio/" + newStem + ext
	if err := mindFS.Rename(ctx, oldAudio, newAudio, ports.WriteScopeEventEngine); err != nil {
		return "", "", err
	}
	return oldAudio, newAudio, nil
}

func updateEventFrontmatter(raw string, _ time.Time, oldAudio, newAudio string) string {
	fmLines, body, hasFM := mdmeta.SplitFrontmatter(raw)
	if !hasFM {
		return raw
	}
	for i, line := range fmLines {
		trimmed := strings.TrimSpace(line)
		if newAudio != "" && strings.HasPrefix(trimmed, "audio:") {
			fmLines[i] = "audio: \"[[" + newAudio + "]]\""
		} else if oldAudio != "" && newAudio != "" && strings.Contains(line, oldAudio) {
			fmLines[i] = strings.ReplaceAll(line, oldAudio, newAudio)
		}
	}
	return "---\n" + strings.Join(fmLines, "\n") + "\n---\n" + body
}

func (s *Service) incomingMarkdownPathsLocked(
	ctx context.Context,
	mindFS ports.MindFS,
	entries []ports.FileEntry,
	targetPath string,
	extraExclude ...string,
) ([]string, error) {
	excluded := map[string]struct{}{targetPath: {}}
	for _, ex := range extraExclude {
		if ex != "" {
			excluded[ex] = struct{}{}
		}
	}

	if s.indexQuerier != nil {
		links, err := s.indexQuerier.GetIncomingLinks(ctx, targetPath)
		if err != nil {
			return nil, err
		}
		seen := make(map[string]struct{}, len(links))
		paths := make([]string, 0, len(links))
		for _, l := range links {
			p := l.SourcePath
			if _, skip := excluded[p]; skip {
				continue
			}
			if !strings.HasSuffix(strings.ToLower(p), ".md") || strings.HasPrefix(p, ".braindump/") || strings.HasPrefix(p, "templates/") {
				continue
			}
			if _, dup := seen[p]; dup {
				continue
			}
			seen[p] = struct{}{}
			paths = append(paths, p)
		}
		return paths, nil
	}

	if entries == nil {
		var err error
		entries, err = mindFS.ListFiles(ctx)
		if err != nil {
			return nil, err
		}
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		p := entry.RelPath
		if _, skip := excluded[p]; skip {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(p), ".md") || strings.HasPrefix(p, ".braindump/") || strings.HasPrefix(p, "templates/") {
			continue
		}
		paths = append(paths, p)
	}
	return paths, nil
}

// CompileDailyNote returns a read-only chronological compilation of all Events on dateYYYYMMDD,
// sorted oldest at the top -> newest at the bottom.
func (s *Service) CompileDailyNote(ctx context.Context, mindFS ports.MindFS, dateYYYYMMDD string) (DailyNote, error) {
	if mindFS == nil {
		return DailyNote{}, ErrNilMindFS
	}
	if _, err := time.Parse("2006-01-02", dateYYYYMMDD); err != nil {
		return DailyNote{}, ErrInvalidDate
	}

	s.mu.Lock()
	querier := s.indexQuerier
	s.mu.Unlock()

	var eventPaths []string
	if querier != nil {
		recs, err := querier.ListEventsByDate(ctx, dateYYYYMMDD)
		if err != nil {
			return DailyNote{}, err
		}
		eventPaths = make([]string, 0, len(recs))
		for _, r := range recs {
			eventPaths = append(eventPaths, r.Path)
		}
	} else {
		entries, err := mindFS.ListFiles(ctx)
		if err != nil {
			return DailyNote{}, err
		}
		for _, entry := range entries {
			p := entry.RelPath
			if strings.HasPrefix(p, "events/") && strings.HasSuffix(strings.ToLower(p), ".md") {
				eventPaths = append(eventPaths, p)
			}
		}
	}

	var cards []DailyNoteCard
	for _, p := range eventPaths {
		rawBytes, err := mindFS.ReadFile(ctx, p)
		if err != nil {
			return DailyNote{}, err
		}
		raw := string(rawBytes)
		parsed := parseEventMarkdown(p, raw)
		if !parsed.HasCreatedAt {
			continue
		}
		if parsed.CreatedAt.Format("2006-01-02") != dateYYYYMMDD {
			continue
		}
		cards = append(cards, DailyNoteCard{
			EventPath:      p,
			EventID:        parsed.ID,
			Title:          parsed.Title,
			Category:       parsed.Category,
			OccurredAt:     parsed.CreatedAt,
			TimeLabel:      parsed.CreatedAt.Format("15:04"),
			AudioAssetPath: parsed.AudioAssetPath,
			Body:           strings.TrimSpace(parsed.Body),
			RawMarkdown:    raw,
		})
	}

	sort.Slice(cards, func(i, j int) bool {
		if !cards[i].OccurredAt.Equal(cards[j].OccurredAt) {
			return cards[i].OccurredAt.Before(cards[j].OccurredAt)
		}
		return cards[i].EventPath < cards[j].EventPath
	})

	return DailyNote{
		URI:      DailyNotePrefix + dateYYYYMMDD,
		Date:     dateYYYYMMDD,
		ReadOnly: true,
		Cards:    cards,
	}, nil
}
