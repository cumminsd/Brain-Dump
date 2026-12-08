package migrate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/ports"
)

// Service orchestrates the 4-stage non-destructive Obsidian vault migration pipeline.
type Service struct {
	eventSvc *events.Service
	clock    ports.Clock
}

// NewService constructs a migration service with required dependencies.
func NewService(eventSvc *events.Service, clock ports.Clock) (*Service, error) {
	if eventSvc == nil {
		return nil, fmt.Errorf("migrate: events.Service dependency is required")
	}
	if clock == nil {
		return nil, fmt.Errorf("migrate: ports.Clock dependency is required")
	}
	return &Service{eventSvc: eventSvc, clock: clock}, nil
}

// Scan inspects an Obsidian vault read-only and produces a DryRunReport.
func (s *Service) Scan(ctx context.Context, sourceDir, targetMindName string) (DryRunReport, error) {
	scanned, err := scanVault(ctx, sourceDir, targetMindName, s.clock.Now().Location(), s.clock.Now())
	if err != nil {
		return DryRunReport{}, err
	}
	return scanned.report, nil
}

// Execute migrates the scanned Obsidian vault into a target MindFS and verifies integrity.
func (s *Service) Execute(ctx context.Context, sourceDir string, dstFS ports.MindFS, targetMindName string, opts ExecuteOptions) (ExecuteResult, error) {
	if dstFS == nil {
		return ExecuteResult{}, fmt.Errorf("%w: target MindFS is nil", ErrInvalidTarget)
	}
	if opts.DefaultScratchAction != "" && opts.DefaultScratchAction != ScratchKeepAsNote && opts.DefaultScratchAction != ScratchConvertToEvent {
		return ExecuteResult{}, fmt.Errorf("%w: %q", ErrInvalidScratchAction, opts.DefaultScratchAction)
	}
	for id, action := range opts.ScratchDecisions {
		if action != ScratchKeepAsNote && action != ScratchConvertToEvent {
			return ExecuteResult{}, fmt.Errorf("%w: %q for %s", ErrInvalidScratchAction, action, id)
		}
	}

	loc := opts.Location
	if loc == nil {
		loc = s.clock.Now().Location()
	}

	lastPct := -1
	emitProgress := func(phase, message string, completed, total, startPct, endPct int) {
		if opts.OnProgress == nil {
			return
		}
		pct := startPct
		if total > 0 && endPct > startPct {
			pct = startPct + (completed*(endPct-startPct))/total
		}
		if pct > 100 {
			pct = 100
		}
		if pct == lastPct && completed != total && phase != "scanning" && phase != "verifying" && phase != "complete" {
			return
		}
		lastPct = pct
		opts.OnProgress(ProgressEvent{
			Phase:     phase,
			Message:   message,
			Completed: completed,
			Total:     total,
			Percent:   pct,
		})
	}

	emitProgress("scanning", "Scanning Obsidian vault...", 0, 1, 0, 5)
	scanned, err := scanVault(ctx, sourceDir, targetMindName, loc, s.clock.Now())
	if err != nil {
		return ExecuteResult{}, err
	}
	report := scanned.report

	// 1. Copy referenced non-empty assets via assets.Router one at a time.
	router, err := assets.NewRouter(dstFS, s.clock)
	if err != nil {
		return ExecuteResult{}, err
	}
	assetTargetBySource := make(map[string]string, len(report.PlannedAssets))
	assetSHAByTarget := make(map[string]string, len(report.PlannedAssets))
	totalAssets := len(report.PlannedAssets)
	emitProgress("assets", fmt.Sprintf("Copying assets (0/%d)...", totalAssets), 0, totalAssets, 5, 25)
	for i, asset := range report.PlannedAssets {
		if ctx.Err() != nil {
			return ExecuteResult{}, ctx.Err()
		}
		srcPath := filepath.Join(report.SourceRoot, filepath.FromSlash(asset.SourcePath))
		fi, statErr := os.Lstat(srcPath)
		if statErr != nil {
			return ExecuteResult{}, fmt.Errorf("stat asset %s: %w", asset.SourcePath, statErr)
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return ExecuteResult{}, fmt.Errorf("refusing non-regular asset %s", asset.SourcePath)
		}
		raw, readErr := os.ReadFile(srcPath)
		if readErr != nil {
			return ExecuteResult{}, fmt.Errorf("read asset %s: %w", asset.SourcePath, readErr)
		}
		routed, routeErr := router.Route(ctx, path.Base(asset.SourcePath), raw)
		if routeErr != nil {
			return ExecuteResult{}, fmt.Errorf("route asset %s: %w", asset.SourcePath, routeErr)
		}
		sum := sha256.Sum256(raw)
		assetTargetBySource[asset.SourcePath] = routed.RelPath
		assetSHAByTarget[routed.RelPath] = hex.EncodeToString(sum[:])
		emitProgress("assets", fmt.Sprintf("Copying assets (%d/%d)...", i+1, totalAssets), i+1, totalAssets, 5, 25)
	}

	// 2. Apply user scratch decisions with exact event path tracking and per-date minute offsets.
	eventsToWrite := append([]PlannedEvent(nil), report.PlannedEvents...)
	usedEventPaths := scanned.usedEventPaths
	if usedEventPaths == nil {
		usedEventPaths = make(map[string]bool)
	}
	scratchNotesByDate := make(map[string][]ScratchItem)

	for _, item := range report.ScratchItems {
		action := item.DefaultAction
		if opts.DefaultScratchAction != "" {
			action = opts.DefaultScratchAction
		}
		if chosen, ok := opts.ScratchDecisions[item.ID]; ok {
			action = chosen
		}
		if action == ScratchConvertToEvent {
			occurredAt, _, _ := parseDateAndOptionalTime(item.Date, "", loc, s.clock.Now())
			occurredAt = time.Date(occurredAt.Year(), occurredAt.Month(), occurredAt.Day(), 0, 0, 0, 0, loc)
			evPath, resolvedTime := allocateEventPath(occurredAt, usedEventPaths)
			title := item.Heading
			if title == "" {
				title = "Daily Scratch " + item.Date
			}
			eventsToWrite = append(eventsToWrite, PlannedEvent{
				EventPath:  evPath,
				Title:      title,
				OccurredAt: resolvedTime,
				SourcePath: item.SourcePath,
				Body:       item.Body,
			})
			continue
		}
		scratchNotesByDate[item.Date] = append(scratchNotesByDate[item.Date], item)
	}

	// Build shortest-path WikiLink lookup from existing notes so [[Alice]] resolves to People/Alice.md.
	noteByExact, notesByBase := indexPlannedNotes(report.PlannedNotes)

	// 3. Write all Events and collect reverse links per resolved target note.
	noteLinksMap := make(map[string][]events.LinkedEventRef)
	writtenEvents := make([]string, 0, len(eventsToWrite))
	totalEvents := len(eventsToWrite)
	emitProgress("events", fmt.Sprintf("Writing events (0/%d)...", totalEvents), 0, totalEvents, 25, 65)
	for i, ev := range eventsToWrite {
		if ctx.Err() != nil {
			return ExecuteResult{}, ctx.Err()
		}
		rewrittenBody := rewriteAssetLinks(ev.SourcePath, ev.Body, scanned.assetMetaByRel, scanned.assetsByBase, assetTargetBySource)
		rewrittenBody = stripAttendeeWikiLinks(rewrittenBody)
		rewrittenBody = convertObsidianTodoProperties(rewrittenBody)
		resolvedLinks := make([]string, 0, len(ev.LinkedNotes))
		seenResolved := make(map[string]struct{}, len(ev.LinkedNotes))
		for _, target := range ev.LinkedNotes {
			notePath, pathErr := resolveAndValidateTargetNotePath(target, noteByExact, notesByBase)
			if pathErr != nil {
				return ExecuteResult{}, fmt.Errorf("event %s invalid link %q: %w", ev.EventPath, target, pathErr)
			}
			key := strings.ToLower(notePath)
			if _, dup := seenResolved[key]; dup {
				continue
			}
			seenResolved[key] = struct{}{}
			resolvedLinks = append(resolvedLinks, strings.TrimSuffix(notePath, ".md"))
			noteLinksMap[notePath] = append(noteLinksMap[notePath], events.LinkedEventRef{
				RelPath:    ev.EventPath,
				OccurredAt: ev.OccurredAt,
				Title:      ev.Title,
			})
		}
		content := renderMigratedEvent(ev.Title, resolvedLinks, rewrittenBody)
		if err := dstFS.WriteFileAtomic(ctx, ev.EventPath, []byte(content), ports.WriteScopeEventEngine); err != nil {
			return ExecuteResult{}, fmt.Errorf("write event %s: %w", ev.EventPath, err)
		}
		writtenEvents = append(writtenEvents, ev.EventPath)
		emitProgress("events", fmt.Sprintf("Writing events (%d/%d)...", i+1, totalEvents), i+1, totalEvents, 25, 65)
	}

	// 4. Write all Notes with rewritten asset links and canonical ## Events footers.
	writtenNotesMap := make(map[string]struct{}, len(report.PlannedNotes))
	writtenNotes := make([]string, 0, len(report.PlannedNotes))
	totalNotes := len(report.PlannedNotes)
	emitProgress("notes", fmt.Sprintf("Writing notes (0/%d)...", totalNotes), 0, totalNotes, 65, 90)
	for i, note := range report.PlannedNotes {
		if ctx.Err() != nil {
			return ExecuteResult{}, ctx.Err()
		}
		rewritten := rewriteAssetLinks(note.SourcePath, note.CleanedBody, scanned.assetMetaByRel, scanned.assetsByBase, assetTargetBySource)
		rewritten = convertObsidianTodoProperties(rewritten)
		if refs := noteLinksMap[note.TargetPath]; len(refs) > 0 {
			rewritten = s.eventSvc.ReconcileNoteFooter(rewritten, refs)
		}
		if err := dstFS.WriteFileAtomic(ctx, note.TargetPath, []byte(rewritten), ports.WriteScopeUser); err != nil {
			return ExecuteResult{}, fmt.Errorf("write note %s: %w", note.TargetPath, err)
		}
		writtenNotesMap[note.TargetPath] = struct{}{}
		writtenNotes = append(writtenNotes, note.TargetPath)
		emitProgress("notes", fmt.Sprintf("Writing notes (%d/%d)...", i+1, totalNotes), i+1, totalNotes, 65, 90)
	}

	// Materialize any linked notes that didn't exist as separate files in the source vault.
	var missingLinked []string
	for notePath := range noteLinksMap {
		if _, ok := writtenNotesMap[notePath]; !ok {
			missingLinked = append(missingLinked, notePath)
		}
	}
	sort.Strings(missingLinked)
	for _, notePath := range missingLinked {
		if ctx.Err() != nil {
			return ExecuteResult{}, ctx.Err()
		}
		title := strings.TrimSuffix(path.Base(notePath), ".md")
		baseContent := fmt.Sprintf("# %s\n", title)
		reconciled := s.eventSvc.ReconcileNoteFooter(baseContent, noteLinksMap[notePath])
		if err := dstFS.WriteFileAtomic(ctx, notePath, []byte(reconciled), ports.WriteScopeUser); err != nil {
			return ExecuteResult{}, fmt.Errorf("write linked note %s: %w", notePath, err)
		}
		writtenNotesMap[notePath] = struct{}{}
		writtenNotes = append(writtenNotes, notePath)
	}

	// Write kept scratch items without silently overwriting existing Imported/Daily/<date>.md notes.
	var scratchDates []string
	for d := range scratchNotesByDate {
		scratchDates = append(scratchDates, d)
	}
	sort.Strings(scratchDates)
	for _, d := range scratchDates {
		if ctx.Err() != nil {
			return ExecuteResult{}, ctx.Err()
		}
		items := scratchNotesByDate[d]
		var sb strings.Builder
		sb.WriteString("# Daily Notes " + d + "\n")
		for _, item := range items {
			sb.WriteString("\n## " + item.Heading + "\n\n")
			rewritten := rewriteAssetLinks(item.SourcePath, item.Body, scanned.assetMetaByRel, scanned.assetsByBase, assetTargetBySource)
			rewritten = convertObsidianTodoProperties(rewritten)
			sb.WriteString(strings.TrimSpace(rewritten) + "\n")
		}
		noteRel := allocateUniqueNotePath(fmt.Sprintf("Imported/Daily/%s.md", d), writtenNotesMap)
		if err := dstFS.WriteFileAtomic(ctx, noteRel, []byte(sb.String()), ports.WriteScopeUser); err != nil {
			return ExecuteResult{}, fmt.Errorf("write scratch note %s: %w", noteRel, err)
		}
		writtenNotesMap[noteRel] = struct{}{}
		writtenNotes = append(writtenNotes, noteRel)
	}

	// 5. Stage 4 Verification.
	emitProgress("verifying", "Verifying links, checksums, and todos...", 0, 1, 90, 99)
	verification, err := verifyMigration(ctx, dstFS, writtenEvents, writtenNotes, assetSHAByTarget, report.SourceTodoCount)
	if err != nil {
		return ExecuteResult{}, err
	}
	emitProgress("complete", "Import complete.", 1, 1, 100, 100)

	return ExecuteResult{
		MindName:      targetMindName,
		EventsWritten: len(writtenEvents),
		NotesWritten:  len(writtenNotes),
		AssetsCopied:  len(assetSHAByTarget),
		Verification:  verification,
	}, nil
}

func indexPlannedNotes(notes []PlannedNote) (map[string]string, map[string][]string) {
	byExact := make(map[string]string, len(notes))
	byBase := make(map[string][]string, len(notes))
	for _, n := range notes {
		byExact[n.TargetPath] = n.TargetPath
		base := path.Base(n.TargetPath)
		byBase[base] = append(byBase[base], n.TargetPath)
	}
	for base := range byBase {
		sort.Strings(byBase[base])
	}
	return byExact, byBase
}

func resolveAndValidateTargetNotePath(rawTarget string, byExact map[string]string, byBase map[string][]string) (string, error) {
	withExt := ensureMDExt(strings.TrimSpace(rawTarget))
	cleaned, err := ports.NormalizeMindPath(withExt, ports.WriteScopeUser, true)
	if err != nil {
		return "", err
	}
	if exact, ok := byExact[cleaned]; ok {
		return exact, nil
	}
	if !strings.Contains(cleaned, "/") {
		if matches := byBase[cleaned]; len(matches) == 1 {
			return matches[0], nil
		}
	}
	return cleaned, nil
}

func allocateUniqueNotePath(preferred string, used map[string]struct{}) string {
	if _, exists := used[preferred]; !exists {
		return preferred
	}
	stem := strings.TrimSuffix(preferred, ".md")
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d.md", stem, n)
		if _, exists := used[candidate]; !exists {
			return candidate
		}
	}
}

func renderMigratedEvent(title string, linkedNotes []string, body string) string {
	var sb strings.Builder
	sb.WriteString("# " + strings.TrimSpace(title) + "\n")
	if len(linkedNotes) > 0 {
		sb.WriteString("\n")
		for i, target := range linkedNotes {
			if i > 0 {
				sb.WriteString(" ")
			}
			sb.WriteString("[[" + strings.TrimSuffix(target, ".md") + "]]")
		}
		sb.WriteString("\n")
	}
	trimmedBody := strings.TrimSpace(body)
	if trimmedBody != "" {
		sb.WriteString("\n" + trimmedBody + "\n")
	}
	return sb.String()
}

var (
	todoLinePrefixRe     = regexp.MustCompile(`^(\s*(?:>\s*)*[-*]\s+\[[ xX]\]\s+)(.*)$`)
	obsidianDateEmojiRe  = regexp.MustCompile(`(📅|⏳|🛫|➕|✅|❌)\s*(\d{4}-\d{2}-\d{2})`)
	obsidianRecurrenceRe = regexp.MustCompile(`🔁\s*([^\[\]#📅⏳🛫➕✅❌🔺⏫🔼🔽⏬🔁]+)`)
	obsidianPriorityPats = []struct {
		marker string
		label  string
	}{
		{"⏫⏫", "Highest"},
		{"🔺", "Highest"},
		{"⏫", "High"},
		{"🔼", "Medium"},
		{"🔽", "Low"},
		{"⏬", "Lowest"},
	}
	obsidianParenPropRe = regexp.MustCompile(`\(([a-zA-Z][a-zA-Z0-9_-]*)::\s*([^)]+)\)`)
	obsidianTodoTagRe   = regexp.MustCompile(`(?:^|\s)#([a-zA-Z][a-zA-Z0-9_/-]*)`)
	multiSpaceRe        = regexp.MustCompile(`  +`)
)

func convertObsidianTodoProperties(markdown string) string {
	lines := strings.Split(markdown, "\n")
	var fence fenceState
	for i, line := range lines {
		if fence.step(line) {
			continue
		}
		m := todoLinePrefixRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		lines[i] = m[1] + convertTodoLineRemainder(m[2])
	}
	return strings.Join(lines, "\n")
}

func convertTodoLineRemainder(rest string) string {
	var added []string

	rest = obsidianParenPropRe.ReplaceAllStringFunc(rest, func(full string) string {
		sub := obsidianParenPropRe.FindStringSubmatch(full)
		if len(sub) != 3 {
			return full
		}
		return fmt.Sprintf("[%s:: %s]", strings.TrimSpace(sub[1]), strings.TrimSpace(sub[2]))
	})

	dateKeyByEmoji := map[string]string{
		"📅": "due",
		"⏳": "scheduled",
		"🛫": "start",
		"➕": "created",
		"✅": "completed",
		"❌": "cancelled",
	}
	rest = obsidianDateEmojiRe.ReplaceAllStringFunc(rest, func(full string) string {
		sub := obsidianDateEmojiRe.FindStringSubmatch(full)
		if len(sub) != 3 {
			return full
		}
		if key, ok := dateKeyByEmoji[sub[1]]; ok {
			added = append(added, fmt.Sprintf("[%s:: %s]", key, sub[2]))
		}
		return ""
	})

	rest = obsidianRecurrenceRe.ReplaceAllStringFunc(rest, func(full string) string {
		sub := obsidianRecurrenceRe.FindStringSubmatch(full)
		if len(sub) != 2 {
			return full
		}
		rule := strings.TrimSpace(sub[1])
		if rule != "" {
			added = append(added, fmt.Sprintf("[recurrence:: %s]", rule))
		}
		return ""
	})

	for _, p := range obsidianPriorityPats {
		if strings.Contains(rest, p.marker) {
			rest = strings.ReplaceAll(rest, p.marker, "")
			added = append(added, fmt.Sprintf("[priority:: %s]", p.label))
			break
		}
	}

	if !strings.Contains(strings.ToLower(rest), "[category::") {
		if tagMatch := obsidianTodoTagRe.FindStringSubmatchIndex(rest); tagMatch != nil {
			tag := rest[tagMatch[2]:tagMatch[3]]
			added = append(added, fmt.Sprintf("[category:: %s]", tag))
			rest = rest[:tagMatch[0]] + rest[tagMatch[1]:]
		}
	}

	rest = strings.TrimSpace(multiSpaceRe.ReplaceAllString(rest, " "))
	if len(added) > 0 {
		if rest == "" {
			return strings.Join(added, " ")
		}
		return rest + " " + strings.Join(added, " ")
	}
	return rest
}

func stripAttendeeWikiLinks(body string) string {
	if body == "" || !strings.Contains(body, "[[") {
		return body
	}
	lines := strings.Split(body, "\n")
	var fsState fenceState
	for i, line := range lines {
		if fsState.step(line) {
			continue
		}
		if !isAttendeeLinkLine(line) {
			continue
		}
		lines[i] = wikiLinkRe.ReplaceAllStringFunc(line, func(full string) string {
			inner := strings.TrimSpace(full[2 : len(full)-2])
			if idx := strings.Index(inner, "|"); idx >= 0 {
				alias := strings.TrimSpace(inner[idx+1:])
				if alias != "" {
					return alias
				}
				inner = strings.TrimSpace(inner[:idx])
			}
			if idx := strings.Index(inner, "#"); idx >= 0 {
				inner = strings.TrimSpace(inner[:idx])
			}
			base := strings.TrimSuffix(path.Base(inner), ".md")
			if base == "" || base == "." {
				return inner
			}
			return base
		})
	}
	return strings.Join(lines, "\n")
}

func isAttendeeLinkLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.Contains(trimmed, "![[") || !wikiLinkRe.MatchString(trimmed) {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "attendees:") || strings.HasPrefix(lower, "participants:") ||
		strings.HasPrefix(lower, "**attendees:**") || strings.HasPrefix(lower, "**participants:**") {
		return true
	}
	rest := wikiLinkRe.ReplaceAllString(trimmed, "")
	rest = strings.Trim(rest, " \t,;|&-•")
	return rest == ""
}

func ensureMDExt(p string) string {
	if strings.HasSuffix(strings.ToLower(p), ".md") {
		return p
	}
	return p + ".md"
}

func rewriteAssetLinks(noteRel, content string, assetMetaMap map[string]assetMeta, assetsByBase map[string][]string, assetTargetBySource map[string]string) string {
	if content == "" || len(assetTargetBySource) == 0 {
		return content
	}
	lines := strings.Split(content, "\n")
	var fsState fenceState

	for i, line := range lines {
		if fsState.step(line) {
			continue
		}

		updated := wikiLinkRe.ReplaceAllStringFunc(line, func(full string) string {
			inner := strings.TrimSpace(full[2 : len(full)-2])
			targetPart := inner
			aliasPart := ""
			if idx := strings.Index(inner, "|"); idx >= 0 {
				targetPart = strings.TrimSpace(inner[:idx])
				aliasPart = inner[idx:]
			}
			fragPart := ""
			if idx := strings.Index(targetPart, "#"); idx >= 0 {
				fragPart = targetPart[idx:]
				targetPart = strings.TrimSpace(targetPart[:idx])
			}
			if srcAsset, _, ok := resolveAssetPath(noteRel, targetPart, assetMetaMap, assetsByBase); ok {
				if newTarget, mapped := assetTargetBySource[srcAsset]; mapped {
					return "[[" + newTarget + fragPart + aliasPart + "]]"
				}
			}
			return full
		})

		updated = markdownLinkRe.ReplaceAllStringFunc(updated, func(full string) string {
			m := markdownLinkRe.FindStringSubmatchIndex(full)
			if len(m) < 4 {
				return full
			}
			rawTarget := full[m[2]:m[3]]
			if strings.HasPrefix(rawTarget, "http://") || strings.HasPrefix(rawTarget, "https://") {
				return full
			}
			if srcAsset, _, ok := resolveAssetPath(noteRel, rawTarget, assetMetaMap, assetsByBase); ok {
				if newTarget, mapped := assetTargetBySource[srcAsset]; mapped {
					return full[:m[2]] + newTarget + full[m[3]:]
				}
			}
			return full
		})

		lines[i] = updated
	}

	return strings.Join(lines, "\n")
}
