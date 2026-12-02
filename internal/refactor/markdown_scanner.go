package refactor

import (
	"net/url"
	"path"
	"strings"
)

// mindLinkIndex holds file paths and unambiguous short-name lookup tables for a Mind.
type mindLinkIndex struct {
	allFiles           map[string]struct{}
	mdByBaseNoExt      map[string]string
	ambiguousBaseNoExt map[string]bool
	otherByBase        map[string]string
	ambiguousOtherBase map[string]bool
}

func buildMindLinkIndex(paths []string) *mindLinkIndex {
	idx := &mindLinkIndex{
		allFiles:           make(map[string]struct{}, len(paths)),
		mdByBaseNoExt:      make(map[string]string, len(paths)),
		ambiguousBaseNoExt: make(map[string]bool),
		otherByBase:        make(map[string]string),
		ambiguousOtherBase: make(map[string]bool),
	}
	for _, p := range paths {
		idx.allFiles[p] = struct{}{}
		base := path.Base(p)
		if strings.HasSuffix(base, ".md") {
			stem := strings.TrimSuffix(base, ".md")
			if idx.ambiguousBaseNoExt[stem] {
				continue
			}
			if prev, exists := idx.mdByBaseNoExt[stem]; exists && prev != p {
				delete(idx.mdByBaseNoExt, stem)
				idx.ambiguousBaseNoExt[stem] = true
			} else {
				idx.mdByBaseNoExt[stem] = p
			}
		} else {
			if idx.ambiguousOtherBase[base] {
				continue
			}
			if prev, exists := idx.otherByBase[base]; exists && prev != p {
				delete(idx.otherByBase, base)
				idx.ambiguousOtherBase[base] = true
			} else {
				idx.otherByBase[base] = p
			}
		}
	}
	return idx
}

// resolveWikiTarget resolves a raw WikiLink target (without #anchor or |alias) to a Mind-relative file path.
func resolveWikiTarget(sourceDir, rawTarget string, idx *mindLinkIndex, virtualNotePath string) (string, bool) {
	trimmed := strings.TrimSpace(rawTarget)
	if trimmed == "" {
		return "", false
	}
	slashed := strings.ReplaceAll(trimmed, "\\", "/")
	hasSlash := strings.Contains(slashed, "/")

	var norm string
	if strings.HasPrefix(slashed, "./") || strings.HasPrefix(slashed, "../") {
		cand := path.Clean(path.Join(sourceDir, slashed))
		if cand == "." || cand == ".." || strings.HasPrefix(cand, "../") {
			return "", false
		}
		norm = cand
	} else {
		cleaned := path.Clean(strings.TrimPrefix(slashed, "/"))
		if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return "", false
		}
		norm = cleaned
	}

	if _, ok := idx.allFiles[norm]; ok {
		return norm, true
	}
	if !strings.HasSuffix(norm, ".md") {
		mdCand := norm + ".md"
		if _, ok := idx.allFiles[mdCand]; ok {
			return mdCand, true
		}
		if virtualNotePath != "" && mdCand == virtualNotePath {
			return mdCand, true
		}
	} else if virtualNotePath != "" && norm == virtualNotePath {
		return norm, true
	}

	if !hasSlash {
		stem := strings.TrimSuffix(norm, ".md")
		if !idx.ambiguousBaseNoExt[stem] {
			if target, ok := idx.mdByBaseNoExt[stem]; ok {
				return target, true
			}
			if virtualNotePath != "" && strings.HasSuffix(virtualNotePath, ".md") {
				vStem := strings.TrimSuffix(path.Base(virtualNotePath), ".md")
				if stem == vStem {
					return virtualNotePath, true
				}
			}
		}
		if !strings.HasSuffix(norm, ".md") && !idx.ambiguousOtherBase[norm] {
			if target, ok := idx.otherByBase[norm]; ok {
				return target, true
			}
		}
	}

	return "", false
}

// rewriteMarkdownDocument rewrites WikiLinks and relative Markdown links across frontmatter and body,
// strictly skipping fenced code blocks (``` / ~~~) and inline code spans (`...`).
// Returns (rewrittenBytes, changed).
func rewriteMarkdownDocument(
	content []byte,
	oldSourcePath string,
	newSourcePath string,
	moveMap map[string]string,
	idx *mindLinkIndex,
) ([]byte, bool) {
	if len(content) == 0 {
		return content, false
	}

	text := string(content)
	oldSourceDir := path.Dir(oldSourcePath)
	newSourceDir := path.Dir(newSourcePath)

	frontmatterEndLine := detectFrontmatterEndLine(text)

	var sb strings.Builder
	changed := false

	var inFence bool
	var fenceChar byte
	var fenceLen int

	lineIdx := 0
	offset := 0
	for offset < len(text) {
		lineIdx++
		nlPos := strings.IndexByte(text[offset:], '\n')
		var rawLine, lineEnding string
		var nextOffset int
		if nlPos == -1 {
			rawLine = text[offset:]
			lineEnding = ""
			nextOffset = len(text)
		} else {
			lineEndIdx := offset + nlPos
			rawLine = text[offset:lineEndIdx]
			lineEnding = "\n"
			if strings.HasSuffix(rawLine, "\r") {
				rawLine = rawLine[:len(rawLine)-1]
				lineEnding = "\r\n"
			}
			nextOffset = lineEndIdx + 1
		}

		inFrontmatter := frontmatterEndLine > 0 && lineIdx <= frontmatterEndLine
		var newLine string
		var lineChanged bool

		if inFrontmatter {
			// YAML frontmatter lines: rewrite [[WikiLinks]] without Markdown code-fence/backtick rules.
			if lineIdx > 1 && lineIdx < frontmatterEndLine && strings.IndexByte(rawLine, '[') >= 0 {
				newLine, lineChanged = rewriteSegmentLinks(rawLine, oldSourceDir, newSourceDir, moveMap, idx, false)
			} else {
				newLine = rawLine
			}
		} else {
			if inFence {
				if isClosingFenceLine(rawLine, fenceChar, fenceLen) {
					inFence = false
				}
				newLine = rawLine
			} else if ch, count, ok := parseOpeningFenceLine(rawLine); ok {
				inFence = true
				fenceChar = ch
				fenceLen = count
				newLine = rawLine
			} else if strings.IndexByte(rawLine, '[') >= 0 {
				newLine, lineChanged = rewriteSegmentLinks(rawLine, oldSourceDir, newSourceDir, moveMap, idx, true)
			} else {
				newLine = rawLine
			}
		}

		if lineChanged && !changed {
			changed = true
			sb.Grow(len(text) + 64)
			sb.WriteString(text[:offset])
		}
		if changed {
			sb.WriteString(newLine)
			sb.WriteString(lineEnding)
		}

		offset = nextOffset
	}

	if !changed {
		return content, false
	}
	return []byte(sb.String()), true
}

// collectBacklinksInDocument scans a Note Markdown document for links targeting targetNotePath,
// skipping fenced code blocks and inline code spans.
func collectBacklinksInDocument(
	content []byte,
	sourcePath string,
	targetNotePath string,
	idx *mindLinkIndex,
) []Backlink {
	if len(content) == 0 {
		return nil
	}
	text := string(content)
	if strings.IndexByte(text, '[') == -1 {
		return nil
	}

	sourceDir := path.Dir(sourcePath)
	frontmatterEndLine := detectFrontmatterEndLine(text)

	var results []Backlink
	var inFence bool
	var fenceChar byte
	var fenceLen int

	lineIdx := 0
	offset := 0
	for offset < len(text) {
		lineIdx++
		nlPos := strings.IndexByte(text[offset:], '\n')
		var rawLine string
		var nextOffset int
		if nlPos == -1 {
			rawLine = text[offset:]
			nextOffset = len(text)
		} else {
			lineEndIdx := offset + nlPos
			rawLine = strings.TrimSuffix(text[offset:lineEndIdx], "\r")
			nextOffset = lineEndIdx + 1
		}

		inFrontmatter := frontmatterEndLine > 0 && lineIdx <= frontmatterEndLine
		matched := false

		if inFrontmatter {
			if lineIdx > 1 && lineIdx < frontmatterEndLine && strings.IndexByte(rawLine, '[') >= 0 {
				matched = lineLinksToTarget(rawLine, sourceDir, targetNotePath, idx, false)
			}
		} else {
			if inFence {
				if isClosingFenceLine(rawLine, fenceChar, fenceLen) {
					inFence = false
				}
			} else if ch, count, ok := parseOpeningFenceLine(rawLine); ok {
				inFence = true
				fenceChar = ch
				fenceLen = count
			} else if strings.IndexByte(rawLine, '[') >= 0 {
				matched = lineLinksToTarget(rawLine, sourceDir, targetNotePath, idx, true)
			}
		}

		if matched {
			results = append(results, Backlink{
				SourcePath: sourcePath,
				LineNumber: lineIdx,
				Snippet:    strings.TrimSpace(rawLine),
			})
		}

		offset = nextOffset
	}

	return results
}

// detectFrontmatterEndLine returns the 1-based closing delimiter line index of leading YAML frontmatter,
// or 0 if the document does not start with valid YAML frontmatter.
func detectFrontmatterEndLine(text string) int {
	firstNL := strings.IndexByte(text, '\n')
	if firstNL == -1 {
		return 0
	}
	firstLine := strings.TrimSuffix(text[:firstNL], "\r")
	if strings.TrimRight(firstLine, " \t") != "---" {
		return 0
	}

	lineIdx := 1
	offset := firstNL + 1
	for offset < len(text) {
		lineIdx++
		nl := strings.IndexByte(text[offset:], '\n')
		var line string
		var next int
		if nl == -1 {
			line = text[offset:]
			next = len(text)
		} else {
			line = strings.TrimSuffix(text[offset:offset+nl], "\r")
			next = offset + nl + 1
		}
		trimmed := strings.TrimRight(line, " \t")
		if trimmed == "---" || trimmed == "..." {
			return lineIdx
		}
		offset = next
	}
	return 0
}

func stripBlockquoteAndIndent(line string) string {
	s := line
	for {
		spaces := 0
		for spaces < len(s) && spaces < 3 && s[spaces] == ' ' {
			spaces++
		}
		s = s[spaces:]
		if len(s) > 0 && s[0] == '>' {
			s = s[1:]
			if len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
				s = s[1:]
			}
			continue
		}
		break
	}
	return s
}

func parseOpeningFenceLine(line string) (byte, int, bool) {
	s := stripBlockquoteAndIndent(line)
	if len(s) < 3 {
		return 0, 0, false
	}
	ch := s[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	count := 0
	for count < len(s) && s[count] == ch {
		count++
	}
	if count < 3 {
		return 0, 0, false
	}
	info := s[count:]
	// Per CommonMark: backtick fence info strings cannot contain backticks (e.g. ```inline``` is a code span).
	if ch == '`' && strings.IndexByte(info, '`') >= 0 {
		return 0, 0, false
	}
	return ch, count, true
}

func isClosingFenceLine(line string, fenceChar byte, minLen int) bool {
	s := stripBlockquoteAndIndent(line)
	if len(s) < minLen {
		return false
	}
	count := 0
	for count < len(s) && s[count] == fenceChar {
		count++
	}
	if count < minLen {
		return false
	}
	rest := s[count:]
	for i := 0; i < len(rest); i++ {
		if rest[i] != ' ' && rest[i] != '\t' {
			return false
		}
	}
	return true
}

// findInlineCodeSpanEnd checks if line[start:] begins an inline code span (`...`) with a matching closing run.
// Returns the exclusive end index in line, or -1 if unmatched.
func findInlineCodeSpanEnd(line string, start int) int {
	tickLen := 0
	for start+tickLen < len(line) && line[start+tickLen] == '`' {
		tickLen++
	}
	i := start + tickLen
	for i < len(line) {
		if line[i] != '`' {
			i++
			continue
		}
		run := 0
		for i+run < len(line) && line[i+run] == '`' {
			run++
		}
		if run == tickLen {
			return i + run
		}
		i += run
	}
	return -1
}

func isASCIIPunctuation(b byte) bool {
	switch b {
	case '!', '"', '#', '$', '%', '&', '\'', '(', ')', '*', '+', ',', '-', '.', '/',
		':', ';', '<', '=', '>', '?', '@', '[', '\\', ']', '^', '_', '`', '{', '|', '}', '~':
		return true
	default:
		return false
	}
}

func rewriteSegmentLinks(
	line string,
	oldSourceDir string,
	newSourceDir string,
	moveMap map[string]string,
	idx *mindLinkIndex,
	honorInlineCode bool,
) (string, bool) {
	var sb strings.Builder
	changed := false
	lastCopied := 0

	i := 0
	for i < len(line) {
		ch := line[i]

		if ch == '\\' && i+1 < len(line) && isASCIIPunctuation(line[i+1]) {
			i += 2
			continue
		}

		if honorInlineCode && ch == '`' {
			if end := findInlineCodeSpanEnd(line, i); end > i {
				i = end
				continue
			}
			// Advance past unmatched run of backticks so inner backticks don't re-match shorter runs.
			for i < len(line) && line[i] == '`' {
				i++
			}
			continue
		}

		// Check embed prefix ![[ or ![
		embedPrefix := false
		bracketStart := i
		if ch == '!' && i+1 < len(line) && line[i+1] == '[' {
			embedPrefix = true
			bracketStart = i + 1
		} else if ch != '[' {
			i++
			continue
		}

		// Case 1: WikiLink [[...]] or WikiEmbed ![[...]]
		if bracketStart+1 < len(line) && line[bracketStart+1] == '[' {
			if closeIdx := findWikiLinkClose(line, bracketStart+2); closeIdx >= 0 {
				fullEnd := closeIdx + 2
				inner := line[bracketStart+2 : closeIdx]
				if replacement, ok := rewriteWikiLinkInner(inner, embedPrefix, oldSourceDir, moveMap, idx); ok {
					if !changed {
						changed = true
						sb.Grow(len(line) + 32)
					}
					sb.WriteString(line[lastCopied:i])
					sb.WriteString(replacement)
					lastCopied = fullEnd
				}
				i = fullEnd
				continue
			}
		}

		// Case 2: Standard Markdown Link [label](dest) or Image ![alt](dest)
		if labelClose, destClose, ok := findMarkdownLinkBounds(line, bracketStart); ok {
			fullEnd := destClose + 1
			label := line[bracketStart+1 : labelClose]
			destContent := line[labelClose+2 : destClose]

			rewrittenLabel, labelChanged := label, false
			if strings.IndexByte(label, '[') >= 0 {
				rewrittenLabel, labelChanged = rewriteSegmentLinks(label, oldSourceDir, newSourceDir, moveMap, idx, honorInlineCode)
			}
			rewrittenDest, destChanged := rewriteMarkdownDest(destContent, oldSourceDir, newSourceDir, moveMap, idx)

			if labelChanged || destChanged {
				if !changed {
					changed = true
					sb.Grow(len(line) + 32)
				}
				sb.WriteString(line[lastCopied:i])
				if embedPrefix {
					sb.WriteByte('!')
				}
				sb.WriteByte('[')
				sb.WriteString(rewrittenLabel)
				sb.WriteString("](")
				sb.WriteString(rewrittenDest)
				sb.WriteByte(')')
				lastCopied = fullEnd
			}
			i = fullEnd
			continue
		}

		i = bracketStart + 1
	}

	if !changed {
		return line, false
	}
	sb.WriteString(line[lastCopied:])
	return sb.String(), true
}

func lineLinksToTarget(
	line string,
	sourceDir string,
	targetNotePath string,
	idx *mindLinkIndex,
	honorInlineCode bool,
) bool {
	i := 0
	for i < len(line) {
		ch := line[i]

		if ch == '\\' && i+1 < len(line) && isASCIIPunctuation(line[i+1]) {
			i += 2
			continue
		}

		if honorInlineCode && ch == '`' {
			if end := findInlineCodeSpanEnd(line, i); end > i {
				i = end
				continue
			}
			for i < len(line) && line[i] == '`' {
				i++
			}
			continue
		}

		bracketStart := i
		if ch == '!' && i+1 < len(line) && line[i+1] == '[' {
			bracketStart = i + 1
		} else if ch != '[' {
			i++
			continue
		}

		if bracketStart+1 < len(line) && line[bracketStart+1] == '[' {
			if closeIdx := findWikiLinkClose(line, bracketStart+2); closeIdx >= 0 {
				inner := line[bracketStart+2 : closeIdx]
				rawTarget, _, _, _, _ := splitWikiLinkParts(inner)
				if resolved, ok := resolveWikiTarget(sourceDir, rawTarget, idx, targetNotePath); ok && resolved == targetNotePath {
					return true
				}
				i = closeIdx + 2
				continue
			}
		}

		if labelClose, destClose, ok := findMarkdownLinkBounds(line, bracketStart); ok {
			label := line[bracketStart+1 : labelClose]
			if strings.IndexByte(label, '[') >= 0 && lineLinksToTarget(label, sourceDir, targetNotePath, idx, honorInlineCode) {
				return true
			}
			destContent := line[labelClose+2 : destClose]
			if resolved, _, ok := resolveMarkdownDestTarget(destContent, sourceDir, idx, targetNotePath); ok && resolved == targetNotePath {
				return true
			}
			i = destClose + 1
			continue
		}

		i = bracketStart + 1
	}
	return false
}

// findWikiLinkClose finds the closing "]]" starting from contentStart.
func findWikiLinkClose(line string, contentStart int) int {
	for j := contentStart; j+1 < len(line); j++ {
		if line[j] == '[' && line[j+1] == '[' {
			return -1
		}
		if line[j] == ']' && line[j+1] == ']' {
			return j
		}
	}
	return -1
}

// splitWikiLinkParts decomposes inner text of [[...]] into:
// (rawTarget, leadingWS, preSuffixWS, anchorSuffix, aliasSuffix).
func splitWikiLinkParts(inner string) (string, string, string, string, string) {
	targetAndAnchor := inner
	aliasSuffix := ""

	if pipeIdx := strings.IndexByte(inner, '|'); pipeIdx >= 0 {
		if pipeIdx > 0 && inner[pipeIdx-1] == '\\' {
			targetAndAnchor = inner[:pipeIdx-1]
			aliasSuffix = inner[pipeIdx-1:] // preserves \|alias in Markdown tables
		} else {
			targetAndAnchor = inner[:pipeIdx]
			aliasSuffix = inner[pipeIdx:] // preserves |alias
		}
	}

	rawTargetWithWS := targetAndAnchor
	anchorSuffix := ""
	if hashIdx := strings.IndexByte(targetAndAnchor, '#'); hashIdx >= 0 {
		rawTargetWithWS = targetAndAnchor[:hashIdx]
		anchorSuffix = targetAndAnchor[hashIdx:]
	}

	leadingLen := len(rawTargetWithWS) - len(strings.TrimLeft(rawTargetWithWS, " \t"))
	leadingWS := rawTargetWithWS[:leadingLen]
	rest := rawTargetWithWS[leadingLen:]

	trimmedTarget := strings.TrimRight(rest, " \t")
	preSuffixWS := rest[len(trimmedTarget):]

	return trimmedTarget, leadingWS, preSuffixWS, anchorSuffix, aliasSuffix
}

func rewriteWikiLinkInner(
	inner string,
	isEmbed bool,
	oldSourceDir string,
	moveMap map[string]string,
	idx *mindLinkIndex,
) (string, bool) {
	rawTarget, leadingWS, preSuffixWS, anchorSuffix, aliasSuffix := splitWikiLinkParts(inner)
	if rawTarget == "" {
		return "", false
	}

	resolvedOld, ok := resolveWikiTarget(oldSourceDir, rawTarget, idx, "")
	if !ok {
		return "", false
	}
	newTargetPath, moved := moveMap[resolvedOld]
	if !moved {
		return "", false
	}

	newWikiTarget := newTargetPath
	if strings.HasSuffix(newWikiTarget, ".md") {
		newWikiTarget = strings.TrimSuffix(newWikiTarget, ".md")
	}

	var b strings.Builder
	b.Grow(len(inner) + 16)
	if isEmbed {
		b.WriteString("![[")
	} else {
		b.WriteString("[[")
	}
	b.WriteString(leadingWS)
	b.WriteString(newWikiTarget)
	b.WriteString(preSuffixWS)
	b.WriteString(anchorSuffix)
	b.WriteString(aliasSuffix)
	b.WriteString("]]")
	return b.String(), true
}

// findMarkdownLinkBounds locates matching ']' and ')' for '[' at bracketStart when followed immediately by '('.
func findMarkdownLinkBounds(line string, bracketStart int) (int, int, bool) {
	depth := 1
	j := bracketStart + 1
	for j < len(line) && depth > 0 {
		ch := line[j]
		if ch == '\\' && j+1 < len(line) {
			j += 2
			continue
		}
		if ch == '`' {
			if end := findInlineCodeSpanEnd(line, j); end > j {
				j = end
				continue
			}
		}
		if ch == '[' {
			depth++
		} else if ch == ']' {
			depth--
			if depth == 0 {
				break
			}
		}
		j++
	}
	if depth != 0 || j+1 >= len(line) || line[j+1] != '(' {
		return 0, 0, false
	}
	labelClose := j

	// Scan destination + optional title inside (...) starting at j+2.
	k := j + 2
	for k < len(line) && (line[k] == ' ' || line[k] == '\t') {
		k++
	}
	if k < len(line) && line[k] == '<' {
		// Angle-bracketed destination <...>, then optional title, then ')'
		k++
		for k < len(line) && line[k] != '>' {
			if line[k] == '\\' && k+1 < len(line) {
				k += 2
				continue
			}
			k++
		}
		if k >= len(line) {
			return 0, 0, false
		}
		k++ // past '>'
		parenDepth := 1
		for k < len(line) {
			if line[k] == '\\' && k+1 < len(line) {
				k += 2
				continue
			}
			if line[k] == '(' {
				parenDepth++
			} else if line[k] == ')' {
				parenDepth--
				if parenDepth == 0 {
					return labelClose, k, true
				}
			}
			k++
		}
		return 0, 0, false
	}

	parenDepth := 1
	inQuote := byte(0)
	for k < len(line) {
		ch := line[k]
		if ch == '\\' && k+1 < len(line) {
			k += 2
			continue
		}
		if inQuote != 0 {
			if ch == inQuote {
				inQuote = 0
			}
			k++
			continue
		}
		if ch == '"' || ch == '\'' {
			if k > j+2 && (line[k-1] == ' ' || line[k-1] == '\t') {
				inQuote = ch
				k++
				continue
			}
		}
		if ch == '(' {
			parenDepth++
		} else if ch == ')' {
			parenDepth--
			if parenDepth == 0 {
				return labelClose, k, true
			}
		}
		k++
	}
	return 0, 0, false
}

type parsedMarkdownDest struct {
	leadingWS   string
	angleWrap   bool
	rawPathPart string
	anchorPart  string
	titlePart   string
}

func parseMarkdownDest(destContent string) (parsedMarkdownDest, bool) {
	var d parsedMarkdownDest
	trimLeft := strings.TrimLeft(destContent, " \t")
	d.leadingWS = destContent[:len(destContent)-len(trimLeft)]
	if trimLeft == "" {
		return d, false
	}

	var href string
	if trimLeft[0] == '<' {
		gt := strings.IndexByte(trimLeft[1:], '>')
		if gt == -1 {
			return d, false
		}
		d.angleWrap = true
		href = trimLeft[1 : 1+gt]
		d.titlePart = trimLeft[2+gt:]
	} else {
		wsIdx := strings.IndexAny(trimLeft, " \t")
		if wsIdx == -1 {
			href = trimLeft
		} else {
			href = trimLeft[:wsIdx]
			d.titlePart = trimLeft[wsIdx:]
		}
	}

	if href == "" || strings.HasPrefix(href, "#") || hasURLScheme(href) {
		return d, false
	}

	if hashIdx := strings.IndexByte(href, '#'); hashIdx >= 0 {
		d.rawPathPart = href[:hashIdx]
		d.anchorPart = href[hashIdx:]
	} else {
		d.rawPathPart = href
	}
	if d.rawPathPart == "" {
		return d, false
	}
	return d, true
}

func hasURLScheme(href string) bool {
	if strings.HasPrefix(href, "//") {
		return true
	}
	colon := strings.IndexByte(href, ':')
	if colon <= 0 {
		return false
	}
	for i := 0; i < colon; i++ {
		c := href[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func unescapeLinkPath(raw string) string {
	if strings.IndexByte(raw, '%') == -1 {
		return raw
	}
	if unescaped, err := url.PathUnescape(raw); err == nil {
		return unescaped
	}
	return raw
}

func resolveMarkdownDestTarget(
	destContent string,
	sourceDir string,
	idx *mindLinkIndex,
	virtualNotePath string,
) (resolvedPath string, omittedMdExt bool, ok bool) {
	d, valid := parseMarkdownDest(destContent)
	if !valid {
		return "", false, false
	}

	unescaped := strings.ReplaceAll(unescapeLinkPath(d.rawPathPart), "\\", "/")
	var cand string
	if strings.HasPrefix(unescaped, "/") {
		cand = path.Clean(strings.TrimPrefix(unescaped, "/"))
	} else {
		cand = path.Clean(path.Join(sourceDir, unescaped))
	}
	if cand == "." || cand == ".." || strings.HasPrefix(cand, "../") {
		return "", false, false
	}

	if _, exists := idx.allFiles[cand]; exists {
		return cand, false, true
	}
	if virtualNotePath != "" && cand == virtualNotePath {
		return cand, false, true
	}
	if !strings.HasSuffix(cand, ".md") && path.Ext(cand) == "" {
		mdCand := cand + ".md"
		if _, exists := idx.allFiles[mdCand]; exists {
			return mdCand, true, true
		}
		if virtualNotePath != "" && mdCand == virtualNotePath {
			return mdCand, true, true
		}
	}

	return cand, false, true
}

func rewriteMarkdownDest(
	destContent string,
	oldSourceDir string,
	newSourceDir string,
	moveMap map[string]string,
	idx *mindLinkIndex,
) (string, bool) {
	d, valid := parseMarkdownDest(destContent)
	if !valid {
		return destContent, false
	}

	unescaped := strings.ReplaceAll(unescapeLinkPath(d.rawPathPart), "\\", "/")
	rootAnchored := strings.HasPrefix(unescaped, "/")

	var cand string
	if rootAnchored {
		cand = path.Clean(strings.TrimPrefix(unescaped, "/"))
	} else {
		cand = path.Clean(path.Join(oldSourceDir, unescaped))
	}
	if cand == "." || cand == ".." || strings.HasPrefix(cand, "../") {
		return destContent, false
	}

	resolvedOld := cand
	omittedMdExt := false
	if _, exists := idx.allFiles[cand]; !exists && path.Ext(cand) == "" {
		if _, mdExists := idx.allFiles[cand+".md"]; mdExists {
			resolvedOld = cand + ".md"
			omittedMdExt = true
		} else if _, movedMd := moveMap[cand+".md"]; movedMd {
			resolvedOld = cand + ".md"
			omittedMdExt = true
		}
	}

	newTargetPath := resolvedOld
	targetMoved := false
	if movedTo, ok := moveMap[resolvedOld]; ok {
		newTargetPath = movedTo
		targetMoved = true
	}

	sourceDirChanged := !rootAnchored && (oldSourceDir != newSourceDir)
	if !targetMoved && !sourceDirChanged {
		return destContent, false
	}

	var updatedPath string
	if rootAnchored {
		updatedPath = "/" + newTargetPath
	} else {
		updatedPath = relPathBetweenDirs(newSourceDir, newTargetPath)
		if !strings.Contains(updatedPath, "/") && strings.HasPrefix(unescaped, "./") {
			updatedPath = "./" + updatedPath
		}
	}

	if omittedMdExt && strings.HasSuffix(updatedPath, ".md") {
		updatedPath = strings.TrimSuffix(updatedPath, ".md")
	}
	if !d.angleWrap && strings.Contains(updatedPath, " ") {
		updatedPath = strings.ReplaceAll(updatedPath, " ", "%20")
	}

	var b strings.Builder
	b.Grow(len(destContent) + 16)
	b.WriteString(d.leadingWS)
	if d.angleWrap {
		b.WriteByte('<')
		b.WriteString(updatedPath)
		b.WriteString(d.anchorPart)
		b.WriteByte('>')
	} else {
		b.WriteString(updatedPath)
		b.WriteString(d.anchorPart)
	}
	b.WriteString(d.titlePart)
	return b.String(), true
}

// relPathBetweenDirs computes the clean forward-slash relative path from fromDir to toFilePath.
func relPathBetweenDirs(fromDir, toFilePath string) string {
	fromSegs := splitMindDir(fromDir)
	toDirSegs := splitMindDir(path.Dir(toFilePath))
	toBase := path.Base(toFilePath)

	common := 0
	for common < len(fromSegs) && common < len(toDirSegs) && fromSegs[common] == toDirSegs[common] {
		common++
	}

	upCount := len(fromSegs) - common
	downSegs := toDirSegs[common:]

	parts := make([]string, 0, upCount+len(downSegs)+1)
	for i := 0; i < upCount; i++ {
		parts = append(parts, "..")
	}
	parts = append(parts, downSegs...)
	parts = append(parts, toBase)
	return strings.Join(parts, "/")
}

func splitMindDir(dir string) []string {
	if dir == "" || dir == "." {
		return nil
	}
	return strings.Split(dir, "/")
}

func removeTargetLinksInDocument(sourcePath, text, targetClean string, idx *mindLinkIndex) (string, bool) {
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) == 0 {
		return text, false
	}

	sourceDir := path.Dir(sourcePath)
	if sourceDir == "." {
		sourceDir = ""
	}
	targetStem := strings.TrimSuffix(path.Base(targetClean), path.Ext(targetClean))

	fmEnd := detectFrontmatterEndLine(norm)
	changed := false
	inFence := false
	var fenceChar byte
	fenceMinLen := 0

	for i, line := range lines {
		if i <= fmEnd {
			// Clean wiki-links inside YAML frontmatter (e.g., Event links: ["[[People/Sara]]"]).
			if strings.Contains(line, "[[") {
				if updated, ok := removeLineTargetLinks(line, sourceDir, targetClean, targetStem, idx, false, true); ok {
					lines[i] = updated
					changed = true
				}
			}
			continue
		}

		stripped := stripBlockquoteAndIndent(line)
		if !inFence {
			if fc, fl, ok := parseOpeningFenceLine(stripped); ok {
				inFence = true
				fenceChar = fc
				fenceMinLen = fl
				continue
			}
		} else if isClosingFenceLine(stripped, fenceChar, fenceMinLen) {
			inFence = false
			continue
		}
		if inFence {
			continue
		}

		if updated, ok := removeLineTargetLinks(line, sourceDir, targetClean, targetStem, idx, true, false); ok {
			lines[i] = updated
			changed = true
		}
	}

	if !changed {
		return text, false
	}
	return strings.Join(lines, "\n"), true
}

func removeLineTargetLinks(
	line string,
	sourceDir string,
	targetClean string,
	targetStem string,
	idx *mindLinkIndex,
	honorInlineCode bool,
	isFrontmatter bool,
) (string, bool) {
	var sb strings.Builder
	changed := false
	lastCopied := 0

	i := 0
	for i < len(line) {
		ch := line[i]
		if ch == '\\' && i+1 < len(line) && isASCIIPunctuation(line[i+1]) {
			i += 2
			continue
		}
		if honorInlineCode && ch == '`' {
			if end := findInlineCodeSpanEnd(line, i); end > i {
				i = end
				continue
			}
			for i < len(line) && line[i] == '`' {
				i++
			}
			continue
		}

		embedPrefix := false
		bracketStart := i
		if ch == '!' && i+1 < len(line) && line[i+1] == '[' {
			embedPrefix = true
			bracketStart = i + 1
		} else if ch != '[' {
			i++
			continue
		}

		if bracketStart+1 < len(line) && line[bracketStart+1] == '[' {
			if closeIdx := findWikiLinkClose(line, bracketStart+2); closeIdx >= 0 {
				inner := line[bracketStart+2 : closeIdx]
				rawTarget, _, _, _, alias := splitWikiLinkParts(inner)
				resolved, ok := resolveWikiTarget(sourceDir, rawTarget, idx, "")
				if ok && resolved == targetClean {
					sb.WriteString(line[lastCopied:i])
					if !isFrontmatter {
						cleanAlias := strings.TrimSpace(strings.TrimPrefix(alias, "|"))
						if cleanAlias != "" {
							sb.WriteString(cleanAlias)
						} else if !embedPrefix {
							sb.WriteString(targetStem)
						}
					}
					changed = true
					lastCopied = closeIdx + 2
					i = lastCopied
					continue
				}
				i = closeIdx + 2
				continue
			}
		}

		if labelEnd, destClose, ok := findMarkdownLinkBounds(line, bracketStart); ok {
			label := line[bracketStart+1 : labelEnd]
			destContent := line[labelEnd+2 : destClose]
			resolved, _, rOK := resolveMarkdownDestTarget(destContent, sourceDir, idx, "")
			if rOK && resolved == targetClean {
				sb.WriteString(line[lastCopied:i])
				if !embedPrefix {
					sb.WriteString(label)
				}
				changed = true
				lastCopied = destClose + 1
				i = lastCopied
				continue
			}
			i = destClose + 1
			continue
		}

		i++
	}

	if !changed {
		return line, false
	}
	sb.WriteString(line[lastCopied:])
	return sb.String(), true
}
