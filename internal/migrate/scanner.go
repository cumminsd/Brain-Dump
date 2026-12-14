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
	"unicode"

	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/index"
)

var (
	dailyFilenameRe     = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})\.md$`)
	headingPrefixRe     = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*$`)
	wikiLinkRe          = regexp.MustCompile(`\[\[([^\]]+)\]\]`)
	headingEmbedRe      = regexp.MustCompile(`^(?:[-*]\s+)?!?\[\[([^\]#|]+)#([^\]]+)\]\]\s*$`)
	markdownLinkRe      = regexp.MustCompile(`!?\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	timeTokenRe         = regexp.MustCompile(`\b(\d{1,2}):(\d{2})(?::(\d{2}))?\b`)
	historicalHeadingRe = regexp.MustCompile(`^(?:\[\[)?(\d{4}-\d{2}-\d{2})(?:\]\])?(?:\s+(\d{1,2}:\d{2}(?::\d{2})?))?\s*[-—–:]\s*(.+?)\s*$`)
	eventHeadingRe      = regexp.MustCompile(`(?i)(?:\b(?:meeting|sync|standup|stand-up|1on1|1-1|call|interview|retro|retrospective|planning|demo|review|catchup|catch-up|checkin|check-in|huddle|workshop|session|appointment|coffee|lunch|chat|discussion)\b|\b1:1\b)`)
	eventBodyMarkerRe   = regexp.MustCompile(`(?im)^(?:\*\*|[-*]\s+)?(?:attendees|participants|agenda|meeting notes)\s*:`)
	duplicateSuffixRe   = regexp.MustCompile(`^(.+?)\s+\d+$`)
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

	var dailyMDs []loadedMD
	var noteMDs []loadedMD
	noteContents := make(map[string]string)
	noteByTarget := make(map[string]string)
	noteByBase := make(map[string][]string)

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
			dailyMDs = append(dailyMDs, loadedMD{
				rel:     rel,
				content: content,
				dateStr: m[1],
				isDaily: true,
			})
			continue
		}
		noteMDs = append(noteMDs, loadedMD{rel: rel, content: content})
		noteContents[rel] = content
		targetKey := strings.ToLower(strings.TrimSuffix(rel, ".md"))
		noteByTarget[targetKey] = rel
		baseKey := strings.ToLower(strings.TrimSuffix(base, ".md"))
		noteByBase[baseKey] = append(noteByBase[baseKey], rel)
	}

	extractedNoteLines := make(map[string]map[int]bool)
	extractedNoteCount := make(map[string]int)

	resolver := &noteSectionResolver{
		noteContents:       noteContents,
		noteByTarget:       noteByTarget,
		noteByBase:         noteByBase,
		extractedNoteLines: extractedNoteLines,
		extractedNoteCount: extractedNoteCount,
	}

	for _, dm := range dailyMDs {
		if ctx.Err() != nil {
			return scannedVault{}, ctx.Err()
		}
		report.DailyNotesScanned++
		eventsOut, scratchOut, lookAtNote, dailyWarnings := parseDailyNote(dm.rel, dm.dateStr, dm.content, loc, fallbackNow, usedEventPaths, resolver)
		report.PlannedEvents = append(report.PlannedEvents, eventsOut...)
		report.ScratchItems = append(report.ScratchItems, scratchOut...)
		if lookAtNote != nil {
			report.PlannedNotes = append(report.PlannedNotes, *lookAtNote)
		}
		report.Warnings = append(report.Warnings, dailyWarnings...)
	}

	for _, nm := range noteMDs {
		if ctx.Err() != nil {
			return scannedVault{}, ctx.Err()
		}
		report.NotesScanned++
		remaining := stripExtractedLines(nm.content, extractedNoteLines[nm.rel])
		cleaned, extracted, histWarnings := extractHistoricalMeetings(nm.rel, remaining, loc, fallbackNow, usedEventPaths)
		report.PlannedEvents = append(report.PlannedEvents, extracted...)
		report.Warnings = append(report.Warnings, histWarnings...)
		report.PlannedNotes = append(report.PlannedNotes, PlannedNote{
			SourcePath:            nm.rel,
			TargetPath:            nm.rel,
			ExtractedMeetingCount: extractedNoteCount[nm.rel] + len(extracted),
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

	report.Warnings = append(report.Warnings, findDuplicateSuffixLinkWarnings(dailyMDs, resolver)...)
	report.Warnings = append(report.Warnings, findDuplicateSuffixLinkWarnings(noteMDs, resolver)...)

	return scannedVault{
		report:         report,
		assetMetaByRel: assetMetaMap,
		assetsByBase:   assetsByBase,
		usedEventPaths: usedEventPaths,
	}, nil
}

type loadedMD struct {
	rel     string
	content string
	dateStr string
	isDaily bool
}

func findDuplicateSuffixLinkWarnings(files []loadedMD, resolver *noteSectionResolver) []string {
	if resolver == nil {
		return nil
	}
	var warnings []string
	for _, f := range files {
		lines := strings.Split(strings.ReplaceAll(f.content, "\r\n", "\n"), "\n")
		var fs fenceState
		for i, line := range lines {
			if fs.step(line) || fs.inFence {
				continue
			}
			locs := wikiLinkRe.FindAllStringSubmatchIndex(line, -1)
			if len(locs) == 0 {
				continue
			}
			seenOnLine := make(map[string]struct{}, len(locs))
			for _, m := range locs {
				if m[0] > 0 && line[m[0]-1] == '!' {
					continue
				}
				inner := line[m[2]:m[3]]
				if pipe := strings.IndexByte(inner, '|'); pipe >= 0 {
					inner = inner[:pipe]
				}
				if hash := strings.IndexByte(inner, '#'); hash >= 0 {
					inner = inner[:hash]
				}
				target := strings.TrimSpace(inner)
				if target == "" {
					continue
				}
				if ext := path.Ext(target); ext != "" && !strings.EqualFold(ext, ".md") {
					continue
				}
				if len(resolver.candidateNoteRels(target)) > 0 {
					continue
				}
				sub := duplicateSuffixRe.FindStringSubmatch(strings.TrimSuffix(target, ".md"))
				if sub == nil {
					continue
				}
				matches := resolver.candidateNoteRels(strings.TrimSpace(sub[1]))
				if len(matches) == 0 {
					continue
				}
				key := strings.ToLower(target)
				if _, dup := seenOnLine[key]; dup {
					continue
				}
				seenOnLine[key] = struct{}{}
				suggested := strings.TrimSuffix(matches[0], ".md")
				warnings = append(warnings, fmt.Sprintf("%s:%d: unresolved link [[%s]] — possible duplicate of [[%s]]", f.rel, i+1, target, suggested))
			}
		}
	}
	return warnings
}

type noteSectionResolver struct {
	noteContents       map[string]string
	noteByTarget       map[string]string
	noteByBase         map[string][]string
	extractedNoteLines map[string]map[int]bool
	extractedNoteCount map[string]int
}

func (r *noteSectionResolver) candidateNoteRels(rawTarget string) []string {
	if r == nil {
		return nil
	}
	clean := strings.TrimSpace(rawTarget)
	clean = strings.TrimPrefix(clean, "./")
	clean = strings.TrimSuffix(clean, ".md")
	var out []string
	seen := make(map[string]struct{})
	add := func(rel string) {
		if _, ok := seen[rel]; ok {
			return
		}
		seen[rel] = struct{}{}
		out = append(out, rel)
	}
	key := strings.ToLower(clean)
	if rel, ok := r.noteByTarget[key]; ok {
		add(rel)
	}
	baseKey := strings.ToLower(path.Base(clean))
	for _, rel := range r.noteByBase[baseKey] {
		add(rel)
	}
	return out
}

func (r *noteSectionResolver) extractHeadingSection(rawNoteTarget, rawHeading string) (noteRel string, body string, alreadyExtracted bool, ok bool) {
	candidates := r.candidateNoteRels(rawNoteTarget)
	if len(candidates) == 0 {
		return "", "", false, false
	}
	wantHeading := normalizeHeadingMatch(rawHeading)
	wantLoose := stripAnchorPunct(wantHeading)
	if wantHeading == "" {
		return "", "", false, false
	}

	for _, rel := range candidates {
		content := r.noteContents[rel]
		lines := strings.Split(content, "\n")
		used := r.extractedNoteLines[rel]
		var fsState fenceState
		for i := 0; i < len(lines); i++ {
			line := lines[i]
			if fsState.step(line) {
				continue
			}
			hm := headingPrefixRe.FindStringSubmatch(line)
			if hm == nil || len(hm[1]) < 1 {
				continue
			}
			level := len(hm[1])
			headingText := strings.TrimSpace(hm[2])
			norm := normalizeHeadingMatch(headingText)
			if norm != wantHeading && (wantLoose == "" || stripAnchorPunct(norm) != wantLoose) {
				continue
			}
			if used != nil && used[i] {
				return rel, "", true, true
			}

			var bodyLines []string
			j := i + 1
			var subFence fenceState
			for j < len(lines) {
				nextLine := lines[j]
				if !subFence.step(nextLine) {
					if nextHM := headingPrefixRe.FindStringSubmatch(nextLine); nextHM != nil && len(nextHM[1]) <= level {
						break
					}
				}
				bodyLines = append(bodyLines, nextLine)
				j++
			}

			if r.extractedNoteLines[rel] == nil {
				r.extractedNoteLines[rel] = make(map[int]bool)
			}
			for k := i; k < j; k++ {
				r.extractedNoteLines[rel][k] = true
			}
			r.extractedNoteCount[rel]++
			return rel, strings.TrimSpace(strings.Join(bodyLines, "\n")), false, true
		}
	}
	return "", "", false, false
}

func stripAnchorPunct(norm string) string {
	var b strings.Builder
	b.Grow(len(norm))
	for _, r := range norm {
		switch {
		case r == '\'' || r == '’':
			// Drop apostrophes without splitting contractions/possessives (e.g. Bob's -> bobs).
			continue
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func normalizeHeadingMatch(s string) string {
	s = wikiLinkRe.ReplaceAllStringFunc(s, func(match string) string {
		inner := strings.TrimSpace(match[2 : len(match)-2])
		if idx := strings.Index(inner, "|"); idx >= 0 {
			alias := strings.TrimSpace(inner[idx+1:])
			if alias != "" {
				return alias
			}
			inner = strings.TrimSpace(inner[:idx])
		}
		return inner
	})
	s = strings.NewReplacer("**", "", "__", "", "`", "").Replace(s)
	s = strings.TrimSpace(s)
	s = strings.ToLower(s)
	return strings.Join(strings.Fields(s), " ")
}

func stripExtractedLines(content string, removed map[int]bool) string {
	if len(removed) == 0 {
		return content
	}
	lines := strings.Split(content, "\n")
	var kept []string
	blankRun := 0
	for i, line := range lines {
		if removed[i] {
			continue
		}
		if strings.TrimSpace(line) == "" {
			blankRun++
			if blankRun > 1 {
				continue
			}
		} else {
			blankRun = 0
		}
		kept = append(kept, line)
	}
	out := strings.TrimSpace(strings.Join(kept, "\n"))
	if out != "" {
		out += "\n"
	}
	return out
}

func hasWikiLinkOutsideFence(s string) bool {
	var fs fenceState
	for _, line := range strings.Split(s, "\n") {
		if fs.step(line) {
			continue
		}
		if wikiLinkRe.MatchString(line) {
			return true
		}
	}
	return false
}

func isBareWikiLinkHeading(headingText string) bool {
	if !wikiLinkRe.MatchString(headingText) {
		return false
	}
	rest := wikiLinkRe.ReplaceAllString(headingText, "")
	rest = strings.Trim(rest, " \t-&—–:|")
	return rest == ""
}

func isMeetingMarkerHeading(headingText string) bool {
	t := strings.TrimRight(strings.TrimSpace(headingText), ": ")
	return strings.EqualFold(t, "meeting") || strings.EqualFold(t, "meetings")
}

func isMeetingPlaceholderHeading(headingText string) bool {
	t := strings.TrimRight(strings.TrimSpace(headingText), ": ")
	return strings.EqualFold(t, "meeting description")
}

func isJournalHeading(headingText string) bool {
	t := strings.TrimRight(strings.TrimSpace(headingText), ": ")
	return strings.EqualFold(t, "journal")
}

func isEffectivelyEmptyBody(body string) bool {
	if strings.TrimSpace(body) == "" {
		return true
	}
	inHTMLComment := false
	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if inHTMLComment {
			if strings.Contains(line, "-->") {
				inHTMLComment = false
			}
			continue
		}
		if strings.HasPrefix(line, "<!--") {
			if !strings.Contains(line, "-->") {
				inHTMLComment = true
			}
			continue
		}
		// Bare list bullets or horizontal rules (---, ***, ___) carry no real note content.
		if line == "-" || line == "*" || line == "+" {
			continue
		}
		if isHorizontalRule(line) {
			continue
		}
		return false
	}
	return true
}

func isHorizontalRule(line string) bool {
	if len(line) < 3 {
		return false
	}
	ch := line[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	count := 0
	for i := 0; i < len(line); i++ {
		if line[i] == ' ' || line[i] == '\t' {
			continue
		}
		if line[i] != ch {
			return false
		}
		count++
	}
	return count >= 3
}

func parseDailyNote(
	relPath, dateStr, content string,
	loc *time.Location,
	fallbackNow time.Time,
	usedEventPaths map[string]bool,
	resolver *noteSectionResolver,
) ([]PlannedEvent, []ScratchItem, *PlannedNote, []string) {
	lines := strings.Split(content, "\n")
	var eventsOut []PlannedEvent
	var scratchOut []ScratchItem
	var warnings []string

	nextSeqMinute := 0
	var fsState fenceState

	type section struct {
		level       int
		headingLine string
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
				isSubheading := current != nil &&
					!isMeetingMarkerHeading(current.headingText) &&
					(level > current.level || (level == current.level && wikiLinkRe.MatchString(current.headingText))) &&
					!wikiLinkRe.MatchString(text) &&
					!isMeetingMarkerHeading(text) &&
					!isMeetingPlaceholderHeading(text) &&
					!isJournalHeading(text)
				if isSubheading {
					current.lines = append(current.lines, line)
					continue
				}
				flushSection()
				current = &section{
					level:       level,
					headingLine: line,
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

	convertedEmbeds := 0
	hasIrregular := false
	var leftoverLines []string

	meetingSectionIdx := -1
	for idx, sec := range sections {
		if isMeetingMarkerHeading(sec.headingText) {
			meetingSectionIdx = idx
			break
		}
	}

	appendJournalEvent := func(body string) {
		occurredAt, _, warn := parseDateAndOptionalTime(dateStr, "", loc, fallbackNow)
		if warn != "" {
			warnings = append(warnings, fmt.Sprintf("%s: %s", relPath, warn))
		}
		occurredAt = time.Date(occurredAt.Year(), occurredAt.Month(), occurredAt.Day(), 0, nextSeqMinute, 0, 0, loc)
		nextSeqMinute++
		eventPath, resolvedTime := allocateEventPath(occurredAt, usedEventPaths)
		eventsOut = append(eventsOut, PlannedEvent{
			EventPath:  eventPath,
			Title:      "Journal",
			OccurredAt: resolvedTime,
			SourcePath: relPath,
			Body:       body,
			Historical: false,
		})
	}

	processLinesForEmbeds := func(secLines []string, parentLinked []string, baseLineNum int) (remaining []string, hadEmbed bool, hadUnresolved bool) {
		var subFence fenceState
		for idx, l := range secLines {
			if subFence.step(l) {
				remaining = append(remaining, l)
				continue
			}
			trimmed := strings.TrimSpace(l)
			if em := headingEmbedRe.FindStringSubmatch(trimmed); em != nil {
				targetNote := strings.TrimSpace(em[1])
				targetHeading := strings.TrimSpace(em[2])
				noteRel, extractedBody, alreadyExtracted, ok := resolver.extractHeadingSection(targetNote, targetHeading)
				if !ok {
					if pipeIdx := strings.LastIndex(targetHeading, "|"); pipeIdx > 0 {
						withoutAlias := strings.TrimSpace(targetHeading[:pipeIdx])
						if r2, b2, dup2, ok2 := resolver.extractHeadingSection(targetNote, withoutAlias); ok2 {
							noteRel, extractedBody, alreadyExtracted, ok = r2, b2, dup2, true
							targetHeading = withoutAlias
						}
					}
				}
				if ok {
					hadEmbed = true
					convertedEmbeds++
					if !alreadyExtracted {
						occurredAt, hasExplicitTime, warn := parseDateAndOptionalTime(dateStr, targetHeading, loc, fallbackNow)
						if warn != "" {
							warnings = append(warnings, fmt.Sprintf("%s:%d: %s", relPath, baseLineNum+idx, warn))
						}
						if !hasExplicitTime {
							occurredAt = time.Date(occurredAt.Year(), occurredAt.Month(), occurredAt.Day(), 0, nextSeqMinute, 0, 0, loc)
							nextSeqMinute++
						}
						noteLink := strings.TrimSuffix(noteRel, ".md")
						linkedNotes := []string{noteLink}
						for _, pl := range parentLinked {
							if !strings.EqualFold(pl, noteLink) && !strings.EqualFold(path.Base(pl), path.Base(noteLink)) {
								linkedNotes = append(linkedNotes, pl)
							}
						}
						title := formatEventTitle(extractMeetingTitle(targetHeading), linkedNotes)
						eventPath, resolvedTime := allocateEventPath(occurredAt, usedEventPaths)
						eventsOut = append(eventsOut, PlannedEvent{
							EventPath:   eventPath,
							Title:       title,
							OccurredAt:  resolvedTime,
							SourcePath:  relPath,
							LinkedNotes: linkedNotes,
							Body:        extractedBody,
							Historical:  false,
						})
					}
					continue
				}
				hasIrregular = true
				hadUnresolved = true
				warnings = append(warnings, fmt.Sprintf("%s:%d: unresolved heading link %q", relPath, baseLineNum+idx, trimmed))
			}
			remaining = append(remaining, l)
		}
		return remaining, hadEmbed, hadUnresolved
	}

	preRemaining, _, preUnresolved := processLinesForEmbeds(preHeadingLines, nil, 1)
	preBody := strings.TrimSpace(strings.Join(preRemaining, "\n"))
	if !isEffectivelyEmptyBody(preBody) {
		if meetingSectionIdx >= 0 && !preUnresolved && !hasWikiLinkOutsideFence(preBody) {
			appendJournalEvent(preBody)
		} else {
			if hasWikiLinkOutsideFence(preBody) {
				hasIrregular = true
			}
			leftoverLines = append(leftoverLines, preRemaining...)
			if !hasIrregular && convertedEmbeds == 0 {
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
		}
	}

	for idx, sec := range sections {
		linked := extractWikiTargetsFromText(sec.headingText)
		remLines, hadEmbed, hadUnresolved := processLinesForEmbeds(sec.lines, linked, sec.lineNum+1)
		remBody := strings.TrimSpace(strings.Join(remLines, "\n"))

		if isMeetingMarkerHeading(sec.headingText) || isMeetingPlaceholderHeading(sec.headingText) {
			if isEffectivelyEmptyBody(remBody) {
				continue
			}
			// Fall through only if there is unexpected text directly under ## Meeting / ### Meeting Description.
		}

		if (isJournalHeading(sec.headingText) || (meetingSectionIdx >= 0 && idx < meetingSectionIdx)) && len(linked) == 0 && !hadUnresolved {
			if !isEffectivelyEmptyBody(remBody) {
				body := remBody
				if !isJournalHeading(sec.headingText) && sec.headingText != "" {
					body = sec.headingLine + "\n" + remBody
				}
				appendJournalEvent(body)
			}
			continue
		}

		if hadEmbed && isEffectivelyEmptyBody(remBody) {
			// Heading was purely a wrapper for converted event embed(s).
			continue
		}

		if len(linked) > 0 && !hadUnresolved {
			occurredAt, hasExplicitTime, warn := parseDateAndOptionalTime(dateStr, sec.headingText, loc, fallbackNow)
			if warn != "" {
				warnings = append(warnings, fmt.Sprintf("%s:%d: %s", relPath, sec.lineNum, warn))
			}
			if !hasExplicitTime {
				occurredAt = time.Date(occurredAt.Year(), occurredAt.Month(), occurredAt.Day(), 0, nextSeqMinute, 0, 0, loc)
				nextSeqMinute++
			}
			title := formatEventTitle(extractMeetingTitle(sec.headingText), linked)
			if isBareWikiLinkHeading(sec.headingText) {
				if baseTitle := path.Base(linked[0]); baseTitle != "" && baseTitle != "." {
					title = baseTitle
				}
			}
			eventPath, resolvedTime := allocateEventPath(occurredAt, usedEventPaths)
			eventsOut = append(eventsOut, PlannedEvent{
				EventPath:   eventPath,
				Title:       title,
				OccurredAt:  resolvedTime,
				SourcePath:  relPath,
				LinkedNotes: linked,
				Body:        remBody,
				Historical:  false,
			})
			continue
		}

		if isEffectivelyEmptyBody(remBody) && sec.headingText == "" {
			continue
		}
		if len(linked) > 0 || hasWikiLinkOutsideFence(remBody) {
			hasIrregular = true
		}
		leftoverLines = append(leftoverLines, sec.headingLine)
		leftoverLines = append(leftoverLines, remLines...)

		if !hasIrregular && convertedEmbeds == 0 {
			scratchOut = append(scratchOut, ScratchItem{
				ID:            fmt.Sprintf("%s#%d", relPath, sec.lineNum),
				SourcePath:    relPath,
				Date:          dateStr,
				Heading:       sec.headingText,
				Preview:       truncateRunes(remBody, 120),
				DefaultAction: suggestScratchAction(sec.headingText, remBody),
				Body:          remBody,
			})
		}
	}

	var lookAtNote *PlannedNote
	leftoverBody := strings.TrimSpace(strings.Join(leftoverLines, "\n"))
	if leftoverBody != "" && (convertedEmbeds > 0 || hasIrregular) {
		lookAtNote = &PlannedNote{
			SourcePath:  relPath,
			TargetPath:  path.Join("look at", dateStr+".md"),
			CleanedBody: leftoverBody + "\n",
		}
		// Routed to look at/ for manual review instead of duplicating in ScratchItems.
		scratchOut = nil
	}

	return eventsOut, scratchOut, lookAtNote, warnings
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
				title := formatEventTitle(strings.TrimSpace(match[3]), []string{noteTarget})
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

				eventPath, resolvedTime := allocateEventPath(occurredAt, usedEventPaths)
				extracted = append(extracted, PlannedEvent{
					EventPath:   eventPath,
					Title:       title,
					OccurredAt:  resolvedTime,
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

func allocateEventPath(occurredAt time.Time, used map[string]bool) (string, time.Time) {
	baseTime := occurredAt.Truncate(time.Minute)
	for offset := 0; offset < 24*60; offset++ {
		candidateTime := baseTime.Add(time.Duration(offset) * time.Minute)
		candidate := fmt.Sprintf("events/%s.md", candidateTime.Format("2006-01-02T15-04"))
		if !used[candidate] {
			used[candidate] = true
			return candidate, candidateTime
		}
	}
	base := fmt.Sprintf("events/%s", occurredAt.Format("2006-01-02T15-04"))
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d.md", base, n)
		if !used[candidate] {
			used[candidate] = true
			return candidate, occurredAt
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

func formatEventTitle(desc string, linkedNotes []string) string {
	desc = strings.TrimSpace(desc)
	if len(linkedNotes) == 0 {
		return desc
	}
	noteName := strings.TrimSpace(path.Base(linkedNotes[0]))
	if noteName == "" || noteName == "." {
		return desc
	}
	if desc == "" || strings.EqualFold(desc, noteName) {
		return noteName
	}
	lowerDesc := strings.ToLower(desc)
	lowerNote := strings.ToLower(noteName)
	if strings.HasPrefix(lowerDesc, lowerNote+" - ") || strings.HasPrefix(lowerDesc, lowerNote+" — ") {
		return desc
	}
	return noteName + " - " + desc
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
