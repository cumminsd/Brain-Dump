package index

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/darin/braindump/internal/ports"
)

var knownNonMarkdownExts = map[string]string{
	".png":  "images",
	".jpg":  "images",
	".jpeg": "images",
	".gif":  "images",
	".webp": "images",
	".svg":  "images",
	".pdf":  "pdfs",
	".docx": "word",
	".doc":  "word",
	".xlsx": "excel",
	".xls":  "excel",
	".csv":  "excel",
	".pptx": "powerpoint",
	".ppt":  "powerpoint",
	".opus": "audio",
	".wav":  "audio",
	".mp3":  "audio",
	".m4a":  "audio",
}

func classifyAssetCategory(relPath string) string {
	clean := strings.ReplaceAll(relPath, "\\", "/")
	if strings.HasPrefix(clean, "assets/") {
		rest := strings.TrimPrefix(clean, "assets/")
		if slashIdx := strings.IndexByte(rest, '/'); slashIdx > 0 {
			sub := rest[:slashIdx]
			switch sub {
			case "images", "pdfs", "word", "excel", "powerpoint", "audio", "other":
				return sub
			}
		}
	}
	ext := strings.ToLower(path.Ext(clean))
	if cat, ok := knownNonMarkdownExts[ext]; ok {
		return cat
	}
	return "other"
}

// ParseEventFilename validates canonical Event paths (events/YYYY-MM-DDTHH-mm-ss[-suffix].md)
// and derives the calendar date and default ISO-8601 timestamp.
func ParseEventFilename(relPath string) (dateISO string, occurredISO string, ok bool) {
	clean := path.Clean(strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/"))
	dir, base := path.Split(clean)
	if dir != "events/" || !strings.HasSuffix(strings.ToLower(base), ".md") {
		return "", "", false
	}
	stem := base[:len(base)-3]
	var parsed time.Time
	var suffixStart int
	if len(stem) >= 19 {
		if t, err := time.ParseInLocation("2006-01-02T15-04-05", stem[:19], time.Local); err == nil {
			parsed = t
			suffixStart = 19
		}
	}
	if parsed.IsZero() && len(stem) >= 16 {
		if t, err := time.ParseInLocation("2006-01-02T15-04", stem[:16], time.Local); err == nil {
			parsed = t
			suffixStart = 16
		}
	}
	if parsed.IsZero() {
		return "", "", false
	}
	if len(stem) > suffixStart {
		if stem[suffixStart] != '-' || len(stem) == suffixStart+1 {
			return "", "", false
		}
		for i := suffixStart + 1; i < len(stem); i++ {
			ch := stem[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_') {
				return "", "", false
			}
		}
	}
	return parsed.Format("2006-01-02"), parsed.Format(time.RFC3339), true
}

// NormalizeLinkTarget normalizes a Mind-relative WikiLink or asset target into its canonical files.path form.
func NormalizeLinkTarget(_ string, rawTarget string) (string, bool) {
	s := strings.TrimSpace(rawTarget)
	if s == "" {
		return "", false
	}
	// Strip wrapping [[...]] or ![[...]] if passed from YAML frontmatter.
	if strings.HasPrefix(s, "![[") && strings.HasSuffix(s, "]]") {
		s = s[3 : len(s)-2]
	} else if strings.HasPrefix(s, "[[") && strings.HasSuffix(s, "]]") {
		s = s[2 : len(s)-2]
	}
	if pipeIdx := strings.IndexByte(s, '|'); pipeIdx >= 0 {
		s = s[:pipeIdx]
	}
	if hashIdx := strings.IndexByte(s, '#'); hashIdx >= 0 {
		s = s[:hashIdx]
	}
	s = strings.TrimSpace(strings.ReplaceAll(s, "\\", "/"))
	s = strings.TrimPrefix(s, "/")
	if s == "" {
		return "", false
	}

	cleaned, err := ports.NormalizeMindPath(s, ports.WriteScopeSystem, false)
	if err != nil {
		return "", false
	}

	if strings.HasPrefix(cleaned, "assets/") {
		return cleaned, true
	}
	ext := strings.ToLower(path.Ext(cleaned))
	if ext == ".md" {
		return cleaned, true
	}
	if _, isAssetExt := knownNonMarkdownExts[ext]; isAssetExt {
		return cleaned, true
	}
	return cleaned + ".md", true
}

func normalizeRelativeMarkdownTarget(sourcePath, rawTarget string) (string, bool) {
	s := strings.TrimSpace(rawTarget)
	if hashIdx := strings.IndexByte(s, '#'); hashIdx >= 0 {
		s = s[:hashIdx]
	}
	if qIdx := strings.IndexByte(s, '?'); qIdx >= 0 {
		s = s[:qIdx]
	}
	s = strings.TrimSpace(strings.ReplaceAll(s, "\\", "/"))
	if s == "" || strings.HasPrefix(s, "/") {
		return "", false
	}
	baseDir := path.Dir(strings.ReplaceAll(sourcePath, "\\", "/"))
	var joined string
	if strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") {
		joined = path.Join(baseDir, s)
	} else {
		joined = s
	}
	return NormalizeLinkTarget(sourcePath, joined)
}

type fmLinkEntry struct {
	raw  string
	line int
}

func parseFrontmatterBlock(lines []string) (Frontmatter, []fmLinkEntry, int, int, bool) {
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return Frontmatter{}, nil, 0, 0, false
	}
	closeIdx := -1
	for i := 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "---" || trimmed == "..." {
			closeIdx = i
			break
		}
	}
	if closeIdx == -1 {
		return Frontmatter{}, nil, 0, 0, false
	}

	var fm Frontmatter
	var fmLinks []fmLinkEntry
	audioLine := 0
	activeListKey := ""

	for i := 1; i < closeIdx; i++ {
		lineNum := i + 1
		rawLine := lines[i]
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		if strings.HasPrefix(trimmed, "- ") || trimmed == "-" {
			itemVal := unquoteYAMLValue(strings.TrimSpace(strings.TrimPrefix(trimmed, "-")))
			if itemVal != "" {
				switch activeListKey {
				case "links":
					fm.Links = append(fm.Links, itemVal)
					fmLinks = append(fmLinks, fmLinkEntry{raw: itemVal, line: lineNum})
				case "tags":
					fm.Tags = append(fm.Tags, itemVal)
				}
			}
			continue
		}

		colonIdx := strings.IndexByte(trimmed, ':')
		if colonIdx <= 0 {
			activeListKey = ""
			continue
		}
		key := strings.ToLower(strings.TrimSpace(trimmed[:colonIdx]))
		rest := strings.TrimSpace(trimmed[colonIdx+1:])
		activeListKey = ""

		switch key {
		case "type":
			fm.Type = unquoteYAMLValue(rest)
		case "id":
			fm.ID = unquoteYAMLValue(rest)
		case "created_at":
			fm.CreatedAt = unquoteYAMLValue(rest)
		case "title":
			fm.Title = unquoteYAMLValue(rest)
		case "audio":
			fm.Audio = unquoteYAMLValue(rest)
			audioLine = lineNum
		case "exclude_todos", "ignore_todos":
			val := strings.ToLower(strings.TrimSpace(unquoteYAMLValue(rest)))
			if val == "true" || val == "1" || val == "yes" {
				fm.ExcludeTodos = true
			} else if val == "false" || val == "0" || val == "no" {
				fm.ExcludeTodos = false
			}
		case "todos":
			val := strings.ToLower(strings.TrimSpace(unquoteYAMLValue(rest)))
			if val == "false" || val == "0" || val == "no" {
				fm.ExcludeTodos = true
			}
		case "links":
			if rest == "" {
				activeListKey = "links"
			} else if items, ok := parseFlowList(rest); ok {
				for _, it := range items {
					fm.Links = append(fm.Links, it)
					fmLinks = append(fmLinks, fmLinkEntry{raw: it, line: lineNum})
				}
			} else if val := unquoteYAMLValue(rest); val != "" {
				fm.Links = append(fm.Links, val)
				fmLinks = append(fmLinks, fmLinkEntry{raw: val, line: lineNum})
			}
		case "tags":
			if rest == "" {
				activeListKey = "tags"
			} else if items, ok := parseFlowList(rest); ok {
				fm.Tags = append(fm.Tags, items...)
			} else if val := unquoteYAMLValue(rest); val != "" {
				for _, part := range strings.FieldsFunc(val, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
					if part != "" {
						fm.Tags = append(fm.Tags, part)
					}
				}
			}
		}
	}

	return fm, fmLinks, audioLine, closeIdx + 1, true
}

func unquoteYAMLValue(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			inner := s[1 : len(s)-1]
			if s[0] == '"' {
				inner = strings.ReplaceAll(inner, `\"`, `"`)
				inner = strings.ReplaceAll(inner, `\\`, `\`)
			}
			return strings.TrimSpace(inner)
		}
	}
	if idx := strings.Index(s, " #"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func parseFlowList(s string) ([]string, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil, false
	}
	inner := s[1 : len(s)-1]
	var items []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if quote != 0 {
			if ch == '\\' && i+1 < len(inner) {
				cur.WriteByte(ch)
				i++
				cur.WriteByte(inner[i])
				continue
			}
			if ch == quote {
				quote = 0
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			cur.WriteByte(ch)
			continue
		}
		if ch == ',' {
			if val := unquoteYAMLValue(cur.String()); val != "" {
				items = append(items, val)
			}
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if val := unquoteYAMLValue(cur.String()); val != "" {
		items = append(items, val)
	}
	return items, true
}

func stripBlockquoteAndIndent(line string) (string, int) {
	i := 0
	for i < len(line) {
		spaces := 0
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			spaces++
			i++
		}
		if i < len(line) && line[i] == '>' {
			i++
			if i < len(line) && line[i] == ' ' {
				i++
			}
			continue
		}
		return line[i:], i
	}
	return "", len(line)
}

func detectFenceOpen(trimmed string) (byte, int, bool) {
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
	// Per CommonMark, backtick fence info strings may not contain backticks.
	if ch == '`' && strings.IndexByte(trimmed[n:], '`') >= 0 {
		return 0, 0, false
	}
	return ch, n, true
}

func detectFenceClose(trimmed string, fenceChar byte, minLen int) bool {
	if len(trimmed) < minLen || trimmed[0] != fenceChar {
		return false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == fenceChar {
		n++
	}
	if n < minLen {
		return false
	}
	return strings.TrimSpace(trimmed[n:]) == ""
}

func computeInlineCodeMask(line string) []bool {
	mask := make([]bool, len(line))
	i := 0
	for i < len(line) {
		if line[i] != '`' {
			i++
			continue
		}
		k := 0
		for i+k < len(line) && line[i+k] == '`' {
			k++
		}
		// Find matching run of exact length k.
		j := i + k
		matched := -1
		for j < len(line) {
			if line[j] != '`' {
				j++
				continue
			}
			run := 0
			for j+run < len(line) && line[j+run] == '`' {
				run++
			}
			if run == k {
				matched = j
				break
			}
			j += run
		}
		if matched >= 0 {
			for m := i; m < matched+k; m++ {
				mask[m] = true
			}
			i = matched + k
		} else {
			i += k
		}
	}
	return mask
}

func maskHTMLComments(line string, masked []bool) {
	i := 0
	for i+4 <= len(line) {
		idx := strings.Index(line[i:], "<!--")
		if idx < 0 {
			return
		}
		start := i + idx
		endRel := strings.Index(line[start+4:], "-->")
		if endRel < 0 {
			for m := start; m < len(line); m++ {
				masked[m] = true
			}
			return
		}
		end := start + 4 + endRel + 3
		for m := start; m < end; m++ {
			masked[m] = true
		}
		i = end
	}
}

func hasURLScheme(s string) bool {
	colon := strings.IndexByte(s, ':')
	if colon <= 0 {
		return false
	}
	for i := 0; i < colon; i++ {
		ch := s[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (i > 0 && ((ch >= '0' && ch <= '9') || ch == '+' || ch == '-' || ch == '.'))) {
			return false
		}
	}
	return true
}

func extractDomain(rawURL string) (string, bool) {
	if err := ports.ValidateExternalURL(rawURL); err != nil {
		return "", false
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Hostname() == "" {
		return "", false
	}
	return strings.ToLower(parsed.Hostname()), true
}

func trimBareURLPunctuation(u string) string {
	for len(u) > 0 {
		last := u[len(u)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?':
			u = u[:len(u)-1]
			continue
		case ')':
			opens := strings.Count(u, "(")
			closes := strings.Count(u, ")")
			if closes > opens {
				u = u[:len(u)-1]
				continue
			}
		}
		break
	}
	return u
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func computeTodoID(sourcePath, cleanBody string, occurrence int) string {
	h := sha256.New()
	h.Write([]byte(sourcePath))
	h.Write([]byte{0})
	h.Write([]byte(cleanBody))
	h.Write([]byte{0})
	h.Write([]byte(strconv.Itoa(occurrence)))
	return "todo_" + hex.EncodeToString(h.Sum(nil))[:24]
}

// ParseMarkdown parses a Note or Event Markdown document, skipping fenced code blocks and
// inline code spans when extracting WikiLinks, embeds, external URLs, tags, and inline Todos.
func ParseMarkdown(relPath string, raw []byte) (*ParsedDocument, error) {
	cleanRel := strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/")
	content := strings.TrimPrefix(string(raw), "\uFEFF")
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	fm, fmLinks, audioLine, bodyStartIdx, hasFM := parseFrontmatterBlock(lines)

	doc := &ParsedDocument{
		Frontmatter:    fm,
		HasFrontmatter: hasFM,
	}

	tagSeen := make(map[string]bool)
	addTag := func(rawTag string) {
		tg := strings.TrimPrefix(strings.TrimSpace(rawTag), "#")
		if tg == "" || tagSeen[tg] {
			return
		}
		tagSeen[tg] = true
		doc.Tags = append(doc.Tags, tg)
	}

	for _, t := range fm.Tags {
		addTag(t)
	}
	for _, l := range fmLinks {
		if target, ok := NormalizeLinkTarget(cleanRel, l.raw); ok {
			doc.Links = append(doc.Links, ParsedLink{
				TargetPath: target,
				IsEmbed:    false,
				LineNumber: l.line,
			})
		}
	}

	var audioAssetPath string
	if fm.Audio != "" {
		if target, ok := NormalizeLinkTarget(cleanRel, fm.Audio); ok {
			audioAssetPath = target
			doc.Links = append(doc.Links, ParsedLink{
				TargetPath: target,
				IsEmbed:    false,
				LineNumber: audioLine,
			})
		}
	}

	if dateISO, derivedOccurredISO, isCanonicalEvent := ParseEventFilename(cleanRel); isCanonicalEvent || strings.EqualFold(fm.Type, "event") {
		occurred := derivedOccurredISO
		if fm.CreatedAt != "" {
			if _, err := time.Parse(time.RFC3339, fm.CreatedAt); err == nil {
				occurred = fm.CreatedAt
			} else if _, err := time.Parse("2006-01-02T15:04:05", fm.CreatedAt); err == nil {
				occurred = fm.CreatedAt
			}
		}
		if dateISO == "" && len(occurred) >= 10 {
			dateISO = occurred[:10]
		}
		doc.EventMeta = &ParsedEventMeta{
			EventID:        fm.ID,
			OccurredAtISO:  occurred,
			EventDate:      dateISO,
			AudioAssetPath: audioAssetPath,
		}
	}

	firstH1 := ""
	var inFence bool
	var fenceChar byte
	var fenceLen int
	todoBodyOccurrences := make(map[string]int)

	for idx := bodyStartIdx; idx < len(lines); idx++ {
		lineNum := idx + 1
		line := lines[idx]

		stripped, prefixOffset := stripBlockquoteAndIndent(line)

		if inFence {
			if detectFenceClose(stripped, fenceChar, fenceLen) {
				inFence = false
			}
			continue
		}
		if ch, flen, opened := detectFenceOpen(stripped); opened {
			inFence = true
			fenceChar = ch
			fenceLen = flen
			continue
		}

		if firstH1 == "" && strings.HasPrefix(stripped, "# ") {
			h := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(stripped[2:]), "#"))
			if h != "" {
				firstH1 = h
			}
		}

		codeMask := computeInlineCodeMask(line)
		spanMask := make([]bool, len(line))
		copy(spanMask, codeMask)
		maskHTMLComments(line, spanMask)

		// 1. Extract WikiLinks [[...]] and embeds ![[...]].
		for i := 0; i+3 < len(line); i++ {
			if spanMask[i] {
				continue
			}
			isEmbed := false
			openStart := i
			innerStart := -1
			if line[i] == '!' && i+4 <= len(line) && line[i+1] == '[' && line[i+2] == '[' && !spanMask[i+1] && !spanMask[i+2] {
				isEmbed = true
				innerStart = i + 3
			} else if line[i] == '[' && line[i+1] == '[' && !spanMask[i+1] {
				innerStart = i + 2
			}
			if innerStart < 0 {
				continue
			}

			closePos := -1
			for j := innerStart; j+1 < len(line); j++ {
				if codeMask[j] || codeMask[j+1] {
					continue
				}
				if line[j] == ']' && line[j+1] == ']' {
					closePos = j
					break
				}
			}
			if closePos < 0 {
				continue
			}

			rawInner := line[innerStart:closePos]
			for m := openStart; m < closePos+2; m++ {
				spanMask[m] = true
			}
			if target, ok := NormalizeLinkTarget(cleanRel, rawInner); ok {
				doc.Links = append(doc.Links, ParsedLink{
					TargetPath: target,
					IsEmbed:    isEmbed,
					LineNumber: lineNum,
				})
			}
			i = closePos + 1
		}

		// 2. Extract Markdown links [Label](target) and Bookmark Cards ![Label](target).
		for i := 0; i < len(line); i++ {
			if spanMask[i] {
				continue
			}
			isBang := false
			bracketOpen := -1
			if line[i] == '!' && i+1 < len(line) && line[i+1] == '[' && !spanMask[i+1] {
				isBang = true
				bracketOpen = i + 1
			} else if line[i] == '[' {
				bracketOpen = i
			}
			if bracketOpen < 0 {
				continue
			}

			bracketClose := -1
			depth := 1
			for j := bracketOpen + 1; j < len(line); j++ {
				if codeMask[j] {
					continue
				}
				if line[j] == '[' {
					depth++
				} else if line[j] == ']' {
					depth--
					if depth == 0 {
						bracketClose = j
						break
					}
				}
			}
			if bracketClose < 0 || bracketClose+1 >= len(line) || line[bracketClose+1] != '(' || codeMask[bracketClose+1] {
				continue
			}

			parenOpen := bracketClose + 1
			parenClose := -1
			pDepth := 1
			for j := parenOpen + 1; j < len(line); j++ {
				if codeMask[j] {
					continue
				}
				if line[j] == '(' {
					pDepth++
				} else if line[j] == ')' {
					pDepth--
					if pDepth == 0 {
						parenClose = j
						break
					}
				}
			}
			if parenClose < 0 {
				continue
			}

			label := strings.TrimSpace(line[bracketOpen+1 : bracketClose])
			rawDest := strings.TrimSpace(line[parenOpen+1 : parenClose])
			if quoteIdx := strings.IndexAny(rawDest, " \t"); quoteIdx > 0 && (strings.HasPrefix(strings.ToLower(rawDest), "http://") || strings.HasPrefix(strings.ToLower(rawDest), "https://")) {
				rawDest = strings.TrimSpace(rawDest[:quoteIdx])
			}
			rawDest = strings.TrimPrefix(strings.TrimSuffix(rawDest, ">"), "<")

			for m := i; m <= parenClose; m++ {
				spanMask[m] = true
			}

			lowerDest := strings.ToLower(rawDest)
			if strings.HasPrefix(lowerDest, "https://") || strings.HasPrefix(lowerDest, "http://") {
				if domain, ok := extractDomain(rawDest); ok {
					doc.ExternalLinks = append(doc.ExternalLinks, ParsedExternalLink{
						URL:            rawDest,
						Domain:         domain,
						Label:          label,
						IsBookmarkCard: isBang,
						LineNumber:     lineNum,
					})
				}
			} else if rawDest != "" && !strings.HasPrefix(rawDest, "#") && !hasURLScheme(rawDest) {
				if target, ok := normalizeRelativeMarkdownTarget(cleanRel, rawDest); ok {
					doc.Links = append(doc.Links, ParsedLink{
						TargetPath: target,
						IsEmbed:    isBang,
						LineNumber: lineNum,
					})
				}
			}

			i = parenClose
		}

		// 3. Extract bare https:// and http:// URLs outside code and existing link spans.
		for i := 0; i+8 <= len(line); i++ {
			if spanMask[i] {
				continue
			}
			if !(strings.HasPrefix(line[i:], "https://") || strings.HasPrefix(line[i:], "http://") ||
				strings.HasPrefix(strings.ToLower(line[i:minInt(len(line), i+8)]), "https://") ||
				strings.HasPrefix(strings.ToLower(line[i:minInt(len(line), i+7)]), "http://")) {
				continue
			}
			if i > 0 {
				prev := line[i-1]
				if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') {
					continue
				}
			}
			end := i
			for end < len(line) && !codeMask[end] {
				ch := line[end]
				if ch == ' ' || ch == '\t' || ch == '<' || ch == '>' || ch == '"' || ch == '\'' || ch == '`' || ch == '[' || ch == ']' {
					break
				}
				end++
			}
			candidate := trimBareURLPunctuation(line[i:end])
			for m := i; m < i+len(candidate); m++ {
				spanMask[m] = true
			}
			if domain, ok := extractDomain(candidate); ok {
				doc.ExternalLinks = append(doc.ExternalLinks, ParsedExternalLink{
					URL:            candidate,
					Domain:         domain,
					Label:          "",
					IsBookmarkCard: false,
					LineNumber:     lineNum,
				})
			}
			if len(candidate) > 0 {
				i += len(candidate) - 1
			}
		}

		// 4. Extract inline #tags outside code spans, links, and comments.
		for i := 0; i < len(line); i++ {
			if spanMask[i] || line[i] != '#' {
				continue
			}
			if i > 0 {
				prev := line[i-1]
				if prev != ' ' && prev != '\t' && prev != '(' && prev != '[' {
					continue
				}
			}
			if i+1 >= len(line) {
				continue
			}
			firstRune, firstWidth := utf8.DecodeRuneInString(line[i+1:])
			if !unicode.IsLetter(firstRune) && firstRune != '_' {
				continue
			}
			end := i + 1 + firstWidth
			for end < len(line) && !spanMask[end] {
				r, w := utf8.DecodeRuneInString(line[end:])
				if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '/' {
					end += w
				} else {
					break
				}
			}
			addTag(line[i+1 : end])
			i = end - 1
		}

		// 5. Extract inline Todo (- [ ] / - [x]) unless excluded by frontmatter.
		if !fm.ExcludeTodos && prefixOffset < len(line) && !codeMask[prefixOffset] {
			if todo, ok := parseTodoLine(cleanRel, line, lineNum, prefixOffset, codeMask, todoBodyOccurrences); ok {
				doc.Todos = append(doc.Todos, todo)
			}
		}
	}

	// Title precedence: Frontmatter title -> first H1 heading -> filename stem.
	switch {
	case strings.TrimSpace(fm.Title) != "":
		doc.Title = strings.TrimSpace(fm.Title)
	case firstH1 != "":
		doc.Title = firstH1
	default:
		base := path.Base(cleanRel)
		ext := path.Ext(base)
		doc.Title = strings.TrimSuffix(base, ext)
	}

	if bodyStartIdx < len(lines) {
		doc.SearchBody = strings.Join(lines[bodyStartIdx:], "\n")
	}

	return doc, nil
}

func parseTodoLine(sourcePath, line string, lineNum, markerIdx int, codeMask []bool, occurrences map[string]int) (ParsedTodo, bool) {
	rest := line[markerIdx:]
	if len(rest) < 6 {
		return ParsedTodo{}, false
	}
	if rest[0] != '-' && rest[0] != '*' && rest[0] != '+' {
		return ParsedTodo{}, false
	}
	if rest[1] != ' ' && rest[1] != '\t' {
		return ParsedTodo{}, false
	}
	if rest[2] != '[' || rest[4] != ']' {
		return ParsedTodo{}, false
	}
	checkChar := rest[3]
	var completed bool
	switch checkChar {
	case ' ':
		completed = false
	case 'x', 'X':
		completed = true
	default:
		return ParsedTodo{}, false
	}
	if rest[5] != ' ' && rest[5] != '\t' {
		return ParsedTodo{}, false
	}

	contentStart := markerIdx + 6
	for contentStart < len(line) && (line[contentStart] == ' ' || line[contentStart] == '\t') {
		contentStart++
	}

	propMask := make([]bool, len(line))
	props := make(map[string]string)

	for i := contentStart; i < len(line); i++ {
		if codeMask[i] || line[i] != '[' {
			continue
		}
		if i+1 < len(line) && line[i+1] == '[' {
			// Skip [[WikiLink]]
			i++
			continue
		}
		closeIdx := -1
		colonColonIdx := -1
		for j := i + 1; j < len(line); j++ {
			if codeMask[j] {
				continue
			}
			if colonColonIdx < 0 && j+1 < len(line) && line[j] == ':' && line[j+1] == ':' && !codeMask[j+1] {
				colonColonIdx = j
			}
			if line[j] == ']' {
				closeIdx = j
				break
			}
		}
		if closeIdx < 0 || colonColonIdx < 0 || colonColonIdx >= closeIdx {
			continue
		}
		key := strings.TrimSpace(line[i+1 : colonColonIdx])
		val := strings.TrimSpace(line[colonColonIdx+2 : closeIdx])
		if key == "" || strings.ContainsAny(key, " \t[]") {
			continue
		}
		props[key] = val
		for m := i; m <= closeIdx; m++ {
			propMask[m] = true
		}
		i = closeIdx
	}

	var cleanBuf strings.Builder
	prevSpace := false
	for i := contentStart; i < len(line); i++ {
		if propMask[i] {
			continue
		}
		if codeMask[i] {
			cleanBuf.WriteByte(line[i])
			prevSpace = false
			continue
		}
		if line[i] == ' ' || line[i] == '\t' {
			if !prevSpace && cleanBuf.Len() > 0 {
				cleanBuf.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		cleanBuf.WriteByte(line[i])
		prevSpace = false
	}
	cleanBody := strings.TrimSpace(cleanBuf.String())

	occ := occurrences[cleanBody]
	occurrences[cleanBody] = occ + 1

	propsJSONBytes, err := json.Marshal(props)
	if err != nil || len(props) == 0 {
		propsJSONBytes = []byte("{}")
	}

	return ParsedTodo{
		TodoID:          computeTodoID(sourcePath, cleanBody, occ),
		LineNumber:      lineNum,
		LineFingerprint: sha256Hex([]byte(line)),
		Completed:       completed,
		Body:            cleanBody,
		Category:        props["category"],
		DueDate:         props["due"],
		Properties:      props,
		PropertiesJSON:  string(propsJSONBytes),
	}, true
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
