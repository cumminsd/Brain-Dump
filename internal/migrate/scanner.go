package migrate

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/index"
)

var (
	dailyFilenameRe     = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})\.md$`)
	headingPrefixRe     = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*$`)
	wikiLinkRe          = regexp.MustCompile(`\[\[([^\]]+)\]\]`)
	markdownLinkRe      = regexp.MustCompile(`!?\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	timeTokenRe         = regexp.MustCompile(`\b(\d{1,2}):(\d{2})(?::(\d{2}))?\b`)
	historicalHeadingRe = regexp.MustCompile(`^(?:\[\[)?(\d{4}-\d{2}-\d{2})(?:\]\])?(?:\s+(\d{1,2}:\d{2}(?::\d{2})?))?\s*[-—–:]\s*(.+?)\s*$`)
	eventHeadingRe      = regexp.MustCompile(`(?i)(?:\b(?:meeting|sync|standup|stand-up|1on1|1-1|call|interview|retro|retrospective|planning|demo|review|catchup|catch-up|checkin|check-in|huddle|workshop|session|appointment|coffee|lunch|chat|discussion)\b|\b1:1\b)`)
	eventBodyMarkerRe   = regexp.MustCompile(`(?im)^(?:\*\*|[-*]\s+)?(?:attendees|participants|agenda|meeting notes)\s*:`)
)

type assetMeta struct {
	sizeBytes int64
}

type scannedVault struct {
	report         DryRunReport
	assetMetaByRel map[string]assetMeta
	assetsByBase   map[string][]string
	usedEventPaths map[string]bool
}

type fenceState struct {
	inFence bool
	ch      byte
	length  int
}

func (f *fenceState) step(line string) bool {
	if !f.inFence {
		if ch, fl, ok := parseFenceOpener(line); ok {
			f.inFence = true
			f.ch, f.length = ch, fl
			return true
		}
		return false
	}
	if isFenceCloser(line, f.ch, f.length) {
		f.inFence = false
	}
	return true
}

func scanVault(ctx context.Context, sourceDir, targetMindName string, loc *time.Location, fallbackNow time.Time) (scannedVault, error) {
	if loc == nil {
		loc = time.Local
	}
	cleanSource := strings.TrimSpace(sourceDir)
	if cleanSource == "" {
		return scannedVault{}, ErrInvalidSource
	}
	resolvedSource, err := filepath.EvalSymlinks(cleanSource)
	if err != nil {
		if os.IsNotExist(err) {
			return scannedVault{}, ErrSourceNotFound
		}
		return scannedVault{}, err
	}
	info, err := os.Stat(resolvedSource)
	if err != nil {
		if os.IsNotExist(err) {
			return scannedVault{}, ErrSourceNotFound
		}
		return scannedVault{}, err
	}
	if !info.IsDir() {
		return scannedVault{}, fmt.Errorf("%w: not a directory", ErrInvalidSource)
	}
	if strings.TrimSpace(targetMindName) == "" {
		return scannedVault{}, ErrInvalidTarget
	}

	var mdFiles []string
	assetMetaMap := make(map[string]assetMeta)
	var walkWarnings []string

	err = filepath.WalkDir(resolvedSource, func(fullPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		relOS, err := filepath.Rel(resolvedSource, fullPath)
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(relOS)
		if rel == "." {
			return nil
		}
		// Never follow symlinks or read special files (FIFOs, devices, sockets).
		if d.Type()&fs.ModeSymlink != 0 {
			walkWarnings = append(walkWarnings, fmt.Sprintf("skipped symlink: %s", rel))
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			base := d.Name()
			if base == ".obsidian" || base == ".git" || base == ".trash" || base == ".braindump" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			walkWarnings = append(walkWarnings, fmt.Sprintf("skipped non-regular file: %s", rel))
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".md") {
			mdFiles = append(mdFiles, rel)
			return nil
		}
		fi, statErr := d.Info()
		if statErr != nil {
			return statErr
		}
		assetMetaMap[rel] = assetMeta{sizeBytes: fi.Size()}
		return nil
	})
	if err != nil {
		return scannedVault{}, err
	}

	sort.Strings(mdFiles)

	assetsByBase := make(map[string][]string, len(assetMetaMap))
	allAssetRels := make([]string, 0, len(assetMetaMap))
	for rel := range assetMetaMap {
		allAssetRels = append(allAssetRels, rel)
		base := path.Base(rel)
		assetsByBase[base] = append(assetsByBase[base], rel)
	}
	sort.Strings(allAssetRels)
	for base := range assetsByBase {
		sort.Strings(assetsByBase[base])
	}

	report := DryRunReport{
		SourceRoot:         resolvedSource,
		TargetMindName:     targetMindName,
		UnreferencedAssets: []string{},
		Warnings:           walkWarnings,
	}

	usedEventPaths := make(map[string]bool)
	referencedAssets := make(map[string]struct{})

	for _, rel := range mdFiles {
		if ctx.Err() != nil {
			return scannedVault{}, ctx.Err()
		}
		rawBytes, err := os.ReadFile(filepath.Join(resolvedSource, filepath.FromSlash(rel)))
		if err != nil {
			return scannedVault{}, err
		}
		content := strings.ReplaceAll(string(rawBytes), "\r\n", "\n")

		parsed, err := index.ParseMarkdown(rel, rawBytes)
		if err != nil {
			return scannedVault{}, err
		}
		report.SourceTodoCount += len(parsed.Todos)

		refs, refWarnings := extractAssetReferences(rel, content, assetMetaMap, assetsByBase)
		report.Warnings = append(report.Warnings, refWarnings...)
		for _, ref := range refs {
			referencedAssets[ref] = struct{}{}
		}

		base := path.Base(rel)
		if m := dailyFilenameRe.FindStringSubmatch(base); m != nil {
			report.DailyNotesScanned++
			dateStr := m[1]
			eventsOut, scratchOut, dailyWarnings := parseDailyNote(rel, dateStr, content, loc, fallbackNow, usedEventPaths)
			report.PlannedEvents = append(report.PlannedEvents, eventsOut...)
			report.ScratchItems = append(report.ScratchItems, scratchOut...)
			report.Warnings = append(report.Warnings, dailyWarnings...)
			continue
		}

		report.NotesScanned++
		cleaned, extracted, histWarnings := extractHistoricalMeetings(rel, content, loc, fallbackNow, usedEventPaths)
		report.PlannedEvents = append(report.PlannedEvents, extracted...)
		report.Warnings = append(report.Warnings, histWarnings...)
		report.PlannedNotes = append(report.PlannedNotes, PlannedNote{
			SourcePath:            rel,
			TargetPath:            rel,
			ExtractedMeetingCount: len(extracted),
			CleanedBody:           cleaned,
		})
	}

	for _, rel := range allAssetRels {
		if _, ok := referencedAssets[rel]; !ok {
			report.UnreferencedAssets = append(report.UnreferencedAssets, rel)
			continue
		}
		meta := assetMetaMap[rel]
		if meta.sizeBytes == 0 {
			report.Warnings = append(report.Warnings, fmt.Sprintf("skipped 0-byte referenced asset: %s", rel))
			continue
		}
		cat := assets.CategoryForFilename(path.Base(rel))
		cleanName := assets.SanitizeFilename(path.Base(rel))
		report.PlannedAssets = append(report.PlannedAssets, PlannedAsset{
			SourcePath: rel,
			TargetPath: path.Join("assets", string(cat), cleanName),
			Category:   string(cat),
			SizeBytes:  meta.sizeBytes,
		})
	}

	return scannedVault{
		report:         report,
		assetMetaByRel: assetMetaMap,
		assetsByBase:   assetsByBase,
		usedEventPaths: usedEventPaths,
	}, nil
}

func parseDailyNote(relPath, dateStr, content string, loc *time.Location, fallbackNow time.Time, usedEventPaths map[string]bool) ([]PlannedEvent, []ScratchItem, []string) {
	lines := strings.Split(content, "\n")
	var eventsOut []PlannedEvent
	var scratchOut []ScratchItem
	var warnings []string

	nextSeqMinute := 0
	var fsState fenceState

	type section struct {
		headingText string
		lineNum     int
		lines       []string
	}
	var sections []section
	var preHeadingLines []string
	var current *section

	flushSection := func() {
		if current == nil {
			return
		}
		sections = append(sections, *current)
		current = nil
	}

	for i, line := range lines {
		if fsState.step(line) {
			if current != nil {
				current.lines = append(current.lines, line)
			} else {
				preHeadingLines = append(preHeadingLines, line)
			}
			continue
		}

		if hm := headingPrefixRe.FindStringSubmatch(line); hm != nil {
			level := len(hm[1])
			text := strings.TrimSpace(hm[2])
			if level == 1 && (text == dateStr || strings.Contains(text, dateStr)) {
				continue
			}
			if level >= 2 {
				flushSection()
				current = &section{
					headingText: text,
					lineNum:     i + 1,
				}
				continue
			}
		}

		if current != nil {
			current.lines = append(current.lines, line)
		} else {
			preHeadingLines = append(preHeadingLines, line)
		}
	}
	flushSection()

	if preBody := strings.TrimSpace(strings.Join(preHeadingLines, "\n")); preBody != "" {
		scratchOut = append(scratchOut, ScratchItem{
			ID:            fmt.Sprintf("%s#0", relPath),
			SourcePath:    relPath,
			Date:          dateStr,
			Heading:       "Daily Notes",
			Preview:       truncateRunes(preBody, 120),
			DefaultAction: suggestScratchAction("Daily Notes", preBody),
			Body:          preBody,
		})
	}

	for _, sec := range sections {
		body := strings.TrimSpace(strings.Join(sec.lines, "\n"))
		linked := extractWikiTargetsFromText(sec.headingText)
		if len(linked) > 0 {
			occurredAt, hasExplicitTime, warn := parseDateAndOptionalTime(dateStr, sec.headingText, loc, fallbackNow)
			if warn != "" {
				warnings = append(warnings, fmt.Sprintf("%s:%d: %s", relPath, sec.lineNum, warn))
			}
			if !hasExplicitTime {
				occurredAt = time.Date(occurredAt.Year(), occurredAt.Month(), occurredAt.Day(), 0, nextSeqMinute, 0, 0, loc)
				nextSeqMinute++
			}
			title := extractMeetingTitle(sec.headingText)
			eventPath := allocateEventPath(occurredAt, usedEventPaths)
			eventsOut = append(eventsOut, PlannedEvent{
				EventPath:   eventPath,
				Title:       title,
				OccurredAt:  occurredAt,
				SourcePath:  relPath,
				LinkedNotes: linked,
				Body:        body,
				Historical:  false,
			})
			continue
		}

		if body == "" && sec.headingText == "" {
			continue
		}
		scratchOut = append(scratchOut, ScratchItem{
			ID:            fmt.Sprintf("%s#%d", relPath, sec.lineNum),
			SourcePath:    relPath,
			Date:          dateStr,
			Heading:       sec.headingText,
			Preview:       truncateRunes(body, 120),
			DefaultAction: suggestScratchAction(sec.headingText, body),
			Body:          body,
		})
	}

	return eventsOut, scratchOut, warnings
}

// suggestScratchAction returns a best-guess ScratchAction for an unlinked daily-note section
// based on time tokens, meeting/event keywords in the heading, or structured meeting markers in the body.
func suggestScratchAction(heading, body string) ScratchAction {
	if timeTokenRe.MatchString(heading) || eventHeadingRe.MatchString(heading) || eventBodyMarkerRe.MatchString(body) {
		return ScratchConvertToEvent
	}
	return ScratchKeepAsNote
}

func extractHistoricalMeetings(relPath, content string, loc *time.Location, fallbackNow time.Time, usedEventPaths map[string]bool) (string, []PlannedEvent, []string) {
	lines := strings.Split(content, "\n")
	var kept []string
	var extracted []PlannedEvent
	var warnings []string

	var fsState fenceState
	noteTarget := strings.TrimSuffix(relPath, ".md")

	i := 0
	for i < len(lines) {
		line := lines[i]
		if fsState.step(line) {
			kept = append(kept, line)
			i++
			continue
		}

		if hm := headingPrefixRe.FindStringSubmatch(line); hm != nil && len(hm[1]) >= 2 {
			headingLevel := len(hm[1])
			headingText := strings.TrimSpace(hm[2])
			if match := historicalHeadingRe.FindStringSubmatch(headingText); match != nil {
				dateStr := match[1]
				timeStr := match[2]
				title := strings.TrimSpace(match[3])
				occurredAt, _, warn := parseDateAndOptionalTime(dateStr, timeStr, loc, fallbackNow)
				if warn != "" {
					warnings = append(warnings, fmt.Sprintf("%s:%d: %s", relPath, i+1, warn))
				}

				var bodyLines []string
				j := i + 1
				var subFence fenceState
				for j < len(lines) {
					nextLine := lines[j]
					if !subFence.step(nextLine) {
						if nextHM := headingPrefixRe.FindStringSubmatch(nextLine); nextHM != nil && len(nextHM[1]) <= headingLevel {
							break
						}
					}
					bodyLines = append(bodyLines, nextLine)
					j++
				}

				eventPath := allocateEventPath(occurredAt, usedEventPaths)
				extracted = append(extracted, PlannedEvent{
					EventPath:   eventPath,
					Title:       title,
					OccurredAt:  occurredAt,
					SourcePath:  relPath,
					LinkedNotes: []string{noteTarget},
					Body:        strings.TrimSpace(strings.Join(bodyLines, "\n")),
					Historical:  true,
				})
				i = j
				continue
			}
		}

		kept = append(kept, line)
		i++
	}

	cleaned := strings.TrimSpace(strings.Join(kept, "\n"))
	if cleaned != "" {
		cleaned += "\n"
	}
	return cleaned, extracted, warnings
}

func allocateEventPath(occurredAt time.Time, used map[string]bool) string {
	base := fmt.Sprintf("events/%s", occurredAt.Format("2006-01-02T15-04"))
	candidate := base + ".md"
	if !used[candidate] {
		used[candidate] = true
		return candidate
	}
	for n := 2; ; n++ {
		candidate = fmt.Sprintf("%s-%d.md", base, n)
		if !used[candidate] {
			used[candidate] = true
			return candidate
		}
	}
}

func parseDateAndOptionalTime(dateStr, heading string, loc *time.Location, fallbackNow time.Time) (time.Time, bool, string) {
	var warn string
	d, err := time.ParseInLocation("2006-01-02", dateStr, loc)
	if err != nil {
		d = fallbackNow.In(loc)
		warn = fmt.Sprintf("invalid calendar date %q; using fallback date %s", dateStr, d.Format("2006-01-02"))
	}
	if tm := timeTokenRe.FindStringSubmatch(heading); tm != nil {
		h, _ := strconv.Atoi(tm[1])
		m, _ := strconv.Atoi(tm[2])
		s := 0
		if tm[3] != "" {
			s, _ = strconv.Atoi(tm[3])
		}
		if h >= 0 && h <= 23 && m >= 0 && m <= 59 && s >= 0 && s <= 59 {
			return time.Date(d.Year(), d.Month(), d.Day(), h, m, s, 0, loc), true, warn
		}
		warn = fmt.Sprintf("out-of-range time %q; defaulting to 00:00", tm[0])
	}
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc), false, warn
}

func extractWikiTargetsFromText(s string) []string {
	matches := wikiLinkRe.FindAllStringSubmatch(s, -1)
	seen := make(map[string]struct{})
	var out []string
	for _, m := range matches {
		inner := strings.TrimSpace(m[1])
		if idx := strings.Index(inner, "|"); idx >= 0 {
			inner = strings.TrimSpace(inner[:idx])
		}
		if idx := strings.Index(inner, "#"); idx >= 0 {
			inner = strings.TrimSpace(inner[:idx])
		}
		inner = strings.TrimSuffix(inner, ".md")
		if inner == "" {
			continue
		}
		if _, ok := seen[inner]; ok {
			continue
		}
		seen[inner] = struct{}{}
		out = append(out, inner)
	}
	return out
}

func extractMeetingTitle(heading string) string {
	for _, sep := range []string{" — ", " – ", " - "} {
		if idx := strings.Index(heading, sep); idx >= 0 {
			rest := strings.TrimSpace(heading[idx+len(sep):])
			if rest != "" {
				return rest
			}
		}
	}
	cleaned := wikiLinkRe.ReplaceAllString(heading, "")
	cleaned = timeTokenRe.ReplaceAllString(cleaned, "")
	cleaned = strings.Trim(cleaned, " -&—–:")
	if cleaned == "" {
		return "Meeting"
	}
	return cleaned
}

func extractAssetReferences(noteRel, content string, assetMetaMap map[string]assetMeta, assetsByBase map[string][]string) ([]string, []string) {
	var refs []string
	var warnings []string
	seen := make(map[string]struct{})
	addRef := func(rawTarget string) {
		if idx := strings.Index(rawTarget, "#"); idx >= 0 {
			rawTarget = strings.TrimSpace(rawTarget[:idx])
		}
		resolved, ambiguous, ok := resolveAssetPath(noteRel, rawTarget, assetMetaMap, assetsByBase)
		if !ok {
			return
		}
		if ambiguous {
			warnings = append(warnings, fmt.Sprintf("%s: ambiguous asset basename %q resolved to %s", noteRel, rawTarget, resolved))
		}
		if _, dup := seen[resolved]; dup {
			return
		}
		seen[resolved] = struct{}{}
		refs = append(refs, resolved)
	}

	var fsState fenceState
	for _, line := range strings.Split(content, "\n") {
		if fsState.step(line) {
			continue
		}
		for _, m := range wikiLinkRe.FindAllStringSubmatch(line, -1) {
			inner := strings.TrimSpace(m[1])
			if idx := strings.Index(inner, "|"); idx >= 0 {
				inner = strings.TrimSpace(inner[:idx])
			}
			addRef(inner)
		}
		for _, m := range markdownLinkRe.FindAllStringSubmatch(line, -1) {
			target := strings.TrimSpace(m[1])
			if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
				continue
			}
			addRef(target)
		}
	}
	return refs, warnings
}

func resolveAssetPath(noteRel, rawTarget string, assetMetaMap map[string]assetMeta, assetsByBase map[string][]string) (string, bool, bool) {
	cleaned := strings.TrimSpace(rawTarget)
	cleaned = strings.TrimPrefix(cleaned, "./")
	if cleaned == "" || strings.EqualFold(path.Ext(cleaned), ".md") {
		return "", false, false
	}
	if _, ok := assetMetaMap[cleaned]; ok {
		return cleaned, false, true
	}
	noteDir := path.Dir(noteRel)
	if noteDir != "." {
		joined := path.Clean(path.Join(noteDir, cleaned))
		if _, ok := assetMetaMap[joined]; ok {
			return joined, false, true
		}
	}
	matches := assetsByBase[path.Base(cleaned)]
	if len(matches) == 0 {
		return "", false, false
	}
	return matches[0], len(matches) > 1, true
}

func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "..."
}

func parseFenceOpener(line string) (byte, int, bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if len(trimmed) < 3 {
		return 0, 0, false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	if ch == '`' && strings.ContainsRune(trimmed[n:], '`') {
		return 0, 0, false
	}
	return ch, n, true
}

func isFenceCloser(line string, ch byte, minLen int) bool {
	trimmed := strings.TrimSpace(line)
	if len(trimmed) < minLen {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != ch {
			return false
		}
	}
	return true
}
