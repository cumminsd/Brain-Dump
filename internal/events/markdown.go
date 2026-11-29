package events

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/darin/braindump/internal/ports"
)

type parsedEvent struct {
	ID             string
	CreatedAt      time.Time
	HasCreatedAt   bool
	Title          string
	Links          []string
	Tags           []string
	AudioAssetPath string
	Body           string
}

// splitFrontmatter splits leading YAML frontmatter (`---\n...\n---\n`) from the Markdown body.
func splitFrontmatter(raw string) (fmLines []string, body string, hasFM bool) {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(norm, "---\n") {
		return nil, norm, false
	}
	rest := norm[4:]
	lines := strings.Split(rest, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" || trimmed == "..." {
			return lines[:i], strings.Join(lines[i+1:], "\n"), true
		}
	}
	return nil, norm, false
}

func unquoteYAML(val string) string {
	s := strings.TrimSpace(val)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func parseEventMarkdown(eventPath, raw string) parsedEvent {
	var out parsedEvent
	fmLines, body, hasFM := splitFrontmatter(raw)
	out.Body = strings.TrimPrefix(body, "\n")

	if hasFM {
		var currentList string
		for _, line := range fmLines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			if (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && strings.HasPrefix(trimmed, "- ") {
				item := unquoteYAML(strings.TrimPrefix(trimmed, "- "))
				switch currentList {
				case "links":
					if item != "" {
						out.Links = append(out.Links, item)
					}
				case "tags":
					if item != "" {
						out.Tags = append(out.Tags, item)
					}
				}
				continue
			}
			currentList = ""
			colonIdx := strings.IndexByte(trimmed, ':')
			if colonIdx <= 0 {
				continue
			}
			key := strings.TrimSpace(trimmed[:colonIdx])
			val := strings.TrimSpace(trimmed[colonIdx+1:])
			switch key {
			case "id":
				out.ID = unquoteYAML(val)
			case "title":
				out.Title = unquoteYAML(val)
			case "created_at":
				if ts, err := parseTimestamp(unquoteYAML(val)); err == nil {
					out.CreatedAt = ts
					out.HasCreatedAt = true
				}
			case "audio":
				out.AudioAssetPath = stripWikiBrackets(unquoteYAML(val))
			case "links":
				if val == "" {
					currentList = "links"
				} else if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
					for _, part := range strings.Split(val[1:len(val)-1], ",") {
						if item := unquoteYAML(part); item != "" {
							out.Links = append(out.Links, item)
						}
					}
				}
			case "tags":
				if val == "" {
					currentList = "tags"
				} else if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
					for _, part := range strings.Split(val[1:len(val)-1], ",") {
						if item := unquoteYAML(part); item != "" {
							out.Tags = append(out.Tags, item)
						}
					}
				}
			}
		}
	}

	if !out.HasCreatedAt {
		if ts, ok := parseTimestampFromEventPath(eventPath); ok {
			out.CreatedAt = ts
			out.HasCreatedAt = true
		}
	}
	if out.Title == "" {
		out.Title = extractFirstHeading(out.Body)
	}
	if out.Title == "" {
		out.Title = eventStem(eventPath)
	}
	return out
}

func parseTimestamp(s string) (time.Time, error) {
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid timestamp: %q", s)
}

func parseTimestampFromEventPath(eventPath string) (time.Time, bool) {
	stem := eventStem(eventPath)
	if len(stem) < 19 {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02T15-04-05", stem[:19])
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func eventStem(relPath string) string {
	base := path.Base(strings.ReplaceAll(relPath, "\\", "/"))
	return strings.TrimSuffix(base, ".md")
}

func extractFirstHeading(body string) string {
	inFence := false
	var fenceChar byte
	var fenceLen int
	for _, line := range strings.Split(body, "\n") {
		if fc, fl, ok := parseFenceOpener(line); ok {
			if !inFence {
				inFence = true
				fenceChar = fc
				fenceLen = fl
			} else if isFenceCloser(line, fenceChar, fenceLen) {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") {
			return strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
		}
	}
	return ""
}

func sanitizeYAMLSingleLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func escapeYAMLQuoted(s string) string {
	s = sanitizeYAMLSingleLine(s)
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

func renderEventMarkdown(rec EventRecord) string {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("type: event\n")
	b.WriteString("id: " + sanitizeYAMLSingleLine(rec.ID) + "\n")
	b.WriteString("created_at: " + rec.OccurredAt.Format(time.RFC3339) + "\n")
	if rec.Title != "" {
		b.WriteString("title: " + quoteYAMLIfNeeded(rec.Title) + "\n")
	}
	if len(rec.Links) > 0 {
		b.WriteString("links:\n")
		for _, l := range rec.Links {
			b.WriteString(`  - "` + escapeYAMLQuoted(formatWikiLink(l)) + "\"\n")
		}
	}
	if len(rec.Tags) > 0 {
		b.WriteString("tags:\n")
		for _, t := range rec.Tags {
			b.WriteString("  - " + quoteYAMLIfNeeded(t) + "\n")
		}
	}
	if rec.AudioAssetPath != "" {
		rawAudio := strings.TrimPrefix(strings.ReplaceAll(stripWikiBrackets(rec.AudioAssetPath), "\\", "/"), "/")
		if cleanAudio, err := ports.NormalizeMindPath(rawAudio, ports.WriteScopeUser, false); err == nil {
			b.WriteString(`audio: "[[` + escapeYAMLQuoted(cleanAudio) + `]]"` + "\n")
		}
	}
	b.WriteString("---\n\n")
	body := strings.TrimLeft(strings.ReplaceAll(rec.Body, "\r\n", "\n"), "\n")
	b.WriteString(body)
	if body != "" && !strings.HasSuffix(body, "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}

func quoteYAMLIfNeeded(s string) string {
	clean := sanitizeYAMLSingleLine(s)
	if clean == "" || strings.ContainsAny(clean, ":#[]{}&*!|>'\"%@`") || clean != s {
		return `"` + escapeYAMLQuoted(clean) + `"`
	}
	return clean
}

func stripWikiBrackets(s string) string {
	t := strings.TrimSpace(s)
	if strings.HasPrefix(t, "![[") && strings.HasSuffix(t, "]]") {
		t = t[3 : len(t)-2]
	} else if strings.HasPrefix(t, "[[") && strings.HasSuffix(t, "]]") {
		t = t[2 : len(t)-2]
	}
	return strings.TrimSpace(t)
}

func formatWikiLink(target string) string {
	t := stripWikiBrackets(target)
	if i := strings.IndexByte(t, '|'); i >= 0 {
		t = t[:i]
	}
	if i := strings.IndexByte(t, '#'); i >= 0 {
		t = t[:i]
	}
	t = strings.TrimSuffix(strings.TrimSpace(t), ".md")
	return "[[" + t + "]]"
}

// normalizeNoteTarget normalizes a WikiLink target to a Mind-relative .md path for a Note.
// Returns ("", false) for empty targets, assets/, or events/ paths.
func normalizeNoteTarget(raw string) (string, bool) {
	t := stripWikiBrackets(raw)
	if i := strings.IndexByte(t, '|'); i >= 0 {
		t = t[:i]
	}
	if i := strings.IndexByte(t, '#'); i >= 0 {
		t = t[:i]
	}
	t = strings.TrimSpace(strings.ReplaceAll(t, "\\", "/"))
	t = strings.TrimPrefix(t, "/")
	if t == "" {
		return "", false
	}
	if !strings.HasSuffix(strings.ToLower(t), ".md") {
		t += ".md"
	}
	clean, err := ports.NormalizeMindPath(t, ports.WriteScopeUser, false)
	if err != nil {
		return "", false
	}
	if strings.HasPrefix(clean, "events/") || strings.HasPrefix(clean, "assets/") || strings.HasPrefix(clean, "templates/") || strings.HasPrefix(clean, ".braindump/") {
		return "", false
	}
	return clean, true
}

// extractNoteWikiLinks extracts deduplicated, sorted Note paths referenced in frontmatter links or body [[WikiLinks]],
// strictly skipping fenced code blocks and inline code spans.
func extractNoteWikiLinks(eventPath, raw string) []string {
	parsed := parseEventMarkdown(eventPath, raw)
	seen := make(map[string]struct{})
	for _, l := range parsed.Links {
		if norm, ok := normalizeNoteTarget(l); ok {
			seen[norm] = struct{}{}
		}
	}

	inFence := false
	var fenceChar byte
	var fenceLen int
	for _, line := range strings.Split(parsed.Body, "\n") {
		if fc, fl, ok := parseFenceOpener(line); ok {
			if !inFence {
				inFence = true
				fenceChar = fc
				fenceLen = fl
			} else if isFenceCloser(line, fenceChar, fenceLen) {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		for _, target := range scanLineWikiLinks(line) {
			if norm, ok := normalizeNoteTarget(target); ok {
				seen[norm] = struct{}{}
			}
		}
	}

	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// scanLineWikiLinks finds [[...]] tokens on a single line outside inline `...` code spans.
func scanLineWikiLinks(line string) []string {
	var targets []string
	i := 0
	for i < len(line) {
		if line[i] == '`' {
			tickEnd := i
			for tickEnd < len(line) && line[tickEnd] == '`' {
				tickEnd++
			}
			tickLen := tickEnd - i
			closeIdx := findInlineCodeClose(line, tickEnd, tickLen)
			if closeIdx >= 0 {
				i = closeIdx + tickLen
				continue
			}
			i = tickEnd
			continue
		}
		if i+1 < len(line) && line[i] == '[' && line[i+1] == '[' {
			if i > 0 && line[i-1] == '!' {
				// Skip embeds ![[...]] (typically assets)
				end := strings.Index(line[i+2:], "]]")
				if end >= 0 {
					i = i + 2 + end + 2
					continue
				}
			}
			end := strings.Index(line[i+2:], "]]")
			if end >= 0 {
				targets = append(targets, line[i+2:i+2+end])
				i = i + 2 + end + 2
				continue
			}
		}
		i++
	}
	return targets
}

func findInlineCodeClose(line string, start, tickLen int) int {
	for i := start; i < len(line); {
		if line[i] == '`' {
			j := i
			for j < len(line) && line[j] == '`' {
				j++
			}
			if j-i == tickLen {
				return i
			}
			i = j
			continue
		}
		i++
	}
	return -1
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
	count := 0
	for count < len(trimmed) && trimmed[count] == ch {
		count++
	}
	if count < 3 {
		return 0, 0, false
	}
	if ch == '`' && strings.ContainsRune(trimmed[count:], '`') {
		return 0, 0, false
	}
	return ch, count, true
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

// formatFooterLine formats a single Event link line for a Note's ## Events footer.
func formatFooterLine(ref LinkedEventRef) string {
	target := strings.TrimSuffix(strings.TrimPrefix(strings.ReplaceAll(ref.RelPath, "\\", "/"), "/"), ".md")
	ts := ref.OccurredAt.Format("2006-01-02 15:04")
	label := ts
	safeTitle := sanitizeYAMLSingleLine(ref.Title)
	safeTitle = strings.ReplaceAll(safeTitle, "]]", "] ]")
	if safeTitle != "" {
		label = ts + " — " + safeTitle
	}
	return fmt.Sprintf("- [[%s|%s]]", target, label)
}

// ReconcileNoteFooter maintains the <!-- braindump:events:start --> ... <!-- braindump:events:end -->
// block at the bottom of a Note, sorted newest at the top, without disturbing user Markdown or code fences.
func (s *Service) ReconcileNoteFooter(noteContent string, linkedEvents []LinkedEventRef) string {
	norm := strings.ReplaceAll(noteContent, "\r\n", "\n")
	lines := strings.Split(norm, "\n")

	startIdx, endIdx := findFooterSpanOutsideFences(lines)

	var beforeLines []string
	var afterLines []string
	if startIdx >= 0 && endIdx >= startIdx {
		beforeLines = lines[:startIdx]
		if endIdx+1 < len(lines) {
			afterLines = lines[endIdx+1:]
		}
	} else {
		beforeLines = lines
	}

	before := strings.TrimRight(strings.Join(beforeLines, "\n"), "\n")
	after := strings.Trim(strings.Join(afterLines, "\n"), "\n")

	deduped := deduplicateAndSortEventsNewestFirst(linkedEvents)
	if len(deduped) == 0 {
		var parts []string
		if before != "" {
			parts = append(parts, before)
		}
		if after != "" {
			parts = append(parts, after)
		}
		if len(parts) == 0 {
			return ""
		}
		return strings.Join(parts, "\n\n") + "\n"
	}

	var footer strings.Builder
	footer.WriteString(FooterStartMarker + "\n")
	footer.WriteString("## Events\n\n")
	for _, ref := range deduped {
		footer.WriteString(formatFooterLine(ref) + "\n")
	}
	footer.WriteString(FooterEndMarker)

	var out strings.Builder
	if before != "" {
		out.WriteString(before)
		out.WriteString("\n\n")
	}
	out.WriteString(footer.String())
	if after != "" {
		out.WriteString("\n\n")
		out.WriteString(after)
	}
	out.WriteByte('\n')
	return out.String()
}

func findFooterSpanOutsideFences(lines []string) (int, int) {
	inFence := false
	var fenceChar byte
	var fenceLen int
	startIdx := -1
	for i, line := range lines {
		if fc, fl, ok := parseFenceOpener(line); ok {
			if !inFence {
				inFence = true
				fenceChar = fc
				fenceLen = fl
			} else if isFenceCloser(line, fenceChar, fenceLen) {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if startIdx < 0 && trimmed == FooterStartMarker {
			startIdx = i
		} else if startIdx >= 0 && trimmed == FooterEndMarker {
			return startIdx, i
		}
	}
	return -1, -1
}

func deduplicateAndSortEventsNewestFirst(refs []LinkedEventRef) []LinkedEventRef {
	byPath := make(map[string]LinkedEventRef, len(refs))
	for _, ref := range refs {
		norm := strings.TrimSuffix(strings.TrimPrefix(strings.ReplaceAll(ref.RelPath, "\\", "/"), "/"), ".md")
		if norm == "" {
			continue
		}
		if !strings.HasPrefix(norm, "events/") {
			norm = "events/" + norm
		}
		byPath[norm+".md"] = LinkedEventRef{
			RelPath:    norm + ".md",
			OccurredAt: ref.OccurredAt,
			Title:      ref.Title,
		}
	}
	out := make([]LinkedEventRef, 0, len(byPath))
	for _, ref := range byPath {
		out = append(out, ref)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].OccurredAt.Equal(out[j].OccurredAt) {
			return out[i].OccurredAt.After(out[j].OccurredAt)
		}
		return out[i].RelPath > out[j].RelPath
	})
	return out
}

// VerifyOnOpen repairs/reconciles any out-of-order or stale ## Events footer when a Note is opened.
func (s *Service) VerifyOnOpen(ctx context.Context, mindFS ports.MindFS, notePath string, linkedEvents []LinkedEventRef) (VerifyResult, error) {
	if mindFS == nil {
		return VerifyResult{}, ErrNilMindFS
	}
	clean, err := ports.NormalizeMindPath(notePath, ports.WriteScopeUser, false)
	if err != nil {
		return VerifyResult{}, err
	}
	if strings.HasPrefix(clean, "events/") ||
		strings.HasPrefix(clean, "assets/") ||
		strings.HasPrefix(clean, "templates/") ||
		strings.HasPrefix(clean, ".braindump/") ||
		!strings.HasSuffix(strings.ToLower(clean), ".md") {
		return VerifyResult{}, ErrInvalidNotePath
	}

	raw, err := mindFS.ReadFile(ctx, clean)
	if err != nil {
		return VerifyResult{}, err
	}
	orig := string(raw)
	reconciled := s.ReconcileNoteFooter(orig, linkedEvents)
	if reconciled == orig {
		return VerifyResult{Path: clean, Repaired: false, Content: orig}, nil
	}
	if err := mindFS.WriteFileAtomic(ctx, clean, []byte(reconciled), ports.WriteScopeSystem); err != nil {
		return VerifyResult{}, err
	}
	return VerifyResult{Path: clean, Repaired: true, Content: reconciled}, nil
}

// extractFooterRefs parses existing LinkedEventRef entries from a Note's ## Events footer.
func extractFooterRefs(noteContent string) []LinkedEventRef {
	lines := strings.Split(strings.ReplaceAll(noteContent, "\r\n", "\n"), "\n")
	startIdx, endIdx := findFooterSpanOutsideFences(lines)
	if startIdx < 0 || endIdx <= startIdx {
		return nil
	}
	var refs []LinkedEventRef
	for _, line := range lines[startIdx+1 : endIdx] {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "- [[") {
			continue
		}
		endBracket := strings.Index(trimmed[4:], "]]")
		if endBracket < 0 {
			continue
		}
		inner := trimmed[4 : 4+endBracket]
		target := inner
		alias := ""
		if pipe := strings.IndexByte(inner, '|'); pipe >= 0 {
			target = inner[:pipe]
			alias = inner[pipe+1:]
		}
		target = strings.TrimSpace(target)
		if !strings.HasPrefix(target, "events/") {
			continue
		}
		relPath := strings.TrimSuffix(target, ".md") + ".md"
		var ts time.Time
		title := alias
		if dashIdx := strings.Index(alias, " — "); dashIdx >= 0 {
			if parsed, err := time.Parse("2006-01-02 15:04", strings.TrimSpace(alias[:dashIdx])); err == nil {
				ts = parsed
				title = strings.TrimSpace(alias[dashIdx+len(" — "):])
			}
		} else if parsed, err := time.Parse("2006-01-02 15:04", strings.TrimSpace(alias)); err == nil {
			ts = parsed
			title = ""
		}
		if ts.IsZero() {
			if parsed, ok := parseTimestampFromEventPath(relPath); ok {
				ts = parsed
			}
		}
		refs = append(refs, LinkedEventRef{
			RelPath:    relPath,
			OccurredAt: ts,
			Title:      title,
		})
	}
	return refs
}

// rewriteEventReferencesInMarkdown rewrites [[events/<oldStem>...]] and [[<oldStem>...]] references
// outside fenced code blocks and inline code spans.
func rewriteEventReferencesInMarkdown(raw, oldStem, newStem string, newTime time.Time, title string) (string, bool) {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	changed := false
	inFence := false
	var fenceChar byte
	var fenceLen int

	for idx, line := range lines {
		if fc, fl, ok := parseFenceOpener(line); ok {
			if !inFence {
				inFence = true
				fenceChar = fc
				fenceLen = fl
			} else if isFenceCloser(line, fenceChar, fenceLen) {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		updated, lineChanged := rewriteLineEventLinks(line, oldStem, newStem, newTime, title)
		if lineChanged {
			lines[idx] = updated
			changed = true
		}
	}
	if !changed {
		return raw, false
	}
	return strings.Join(lines, "\n"), true
}

func rewriteLineEventLinks(line, oldStem, newStem string, newTime time.Time, title string) (string, bool) {
	var b strings.Builder
	changed := false
	i := 0
	for i < len(line) {
		if line[i] == '`' {
			tickEnd := i
			for tickEnd < len(line) && line[tickEnd] == '`' {
				tickEnd++
			}
			tickLen := tickEnd - i
			closeIdx := findInlineCodeClose(line, tickEnd, tickLen)
			if closeIdx >= 0 {
				b.WriteString(line[i : closeIdx+tickLen])
				i = closeIdx + tickLen
				continue
			}
			b.WriteString(line[i:tickEnd])
			i = tickEnd
			continue
		}
		if i+1 < len(line) && line[i] == '[' && line[i+1] == '[' {
			end := strings.Index(line[i+2:], "]]")
			if end >= 0 {
				inner := line[i+2 : i+2+end]
				rewritten, ok := rewriteSingleEventWikiInner(inner, oldStem, newStem, newTime, title)
				if ok {
					b.WriteString("[[")
					b.WriteString(rewritten)
					b.WriteString("]]")
					changed = true
					i = i + 2 + end + 2
					continue
				}
			}
		}
		b.WriteByte(line[i])
		i++
	}
	if !changed {
		return line, false
	}
	return b.String(), true
}

func rewriteSingleEventWikiInner(inner, oldStem, newStem string, newTime time.Time, title string) (string, bool) {
	targetPart := inner
	aliasPart := ""
	hasAlias := false
	if pipe := strings.IndexByte(inner, '|'); pipe >= 0 {
		targetPart = inner[:pipe]
		aliasPart = inner[pipe+1:]
		hasAlias = true
	}
	headingPart := ""
	if hash := strings.IndexByte(targetPart, '#'); hash >= 0 {
		headingPart = targetPart[hash:]
		targetPart = targetPart[:hash]
	}

	trimmedTarget := strings.TrimSuffix(strings.TrimSpace(strings.ReplaceAll(targetPart, "\\", "/")), ".md")
	isMatch := trimmedTarget == "events/"+oldStem || trimmedTarget == oldStem
	if !isMatch {
		return inner, false
	}

	newTarget := "events/" + newStem + headingPart
	if !hasAlias {
		return newTarget, true
	}

	// If alias looks like a canonical timestamp label ("YYYY-MM-DD HH:mm" or "YYYY-MM-DD HH:mm — ..."), update timestamp.
	if len(aliasPart) >= 16 {
		if _, err := time.Parse("2006-01-02 15:04", aliasPart[:16]); err == nil {
			newTS := newTime.Format("2006-01-02 15:04")
			if strings.HasPrefix(aliasPart[16:], " — ") {
				return newTarget + "|" + newTS + aliasPart[16:], true
			}
			if len(aliasPart) == 16 {
				if title != "" {
					return newTarget + "|" + newTS + " — " + title, true
				}
				return newTarget + "|" + newTS, true
			}
		}
	}
	return newTarget + "|" + aliasPart, true
}
