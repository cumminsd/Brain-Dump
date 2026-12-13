// Package mdmeta provides shared, pure Markdown metadata parsers for YAML frontmatter,
// event timestamps, and asset category classification.
package mdmeta

import (
	"strings"
	"unicode"
)

// LinkEntry records a raw link value extracted from YAML frontmatter and its 1-based line number.
type LinkEntry struct {
	Raw  string
	Line int
}

// Frontmatter holds parsed YAML frontmatter metadata common across Notes and Events.
type Frontmatter struct {
	Type         string
	ID           string
	CreatedAt    string
	Title        string
	Category     string
	Audio        string
	AudioFiles   []string
	Links        []string
	Tags         []string
	Aliases      []string
	ExcludeTodos bool
}

// FrontmatterResult contains parsed frontmatter fields and structural line metadata.
type FrontmatterResult struct {
	Frontmatter    Frontmatter
	LinkEntries    []LinkEntry
	AudioLine      int
	BodyStartIndex int
	HasFrontmatter bool
}

// FrontmatterEndLine returns the 1-based closing delimiter line index of leading YAML
// frontmatter (`---` closed by `---` or `...`), or 0 if no valid frontmatter is present.
func FrontmatterEndLine(text string) int {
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

// SplitFrontmatter splits leading YAML frontmatter (`---` ... `---`/`...`) from the Markdown body.
// It strips an optional UTF-8 BOM and normalizes CRLF line endings to LF.
func SplitFrontmatter(raw string) (fmLines []string, body string, hasFM bool) {
	norm := normalizeMarkdownNewlines(raw)
	lines := strings.Split(norm, "\n")
	closeIdx := findFrontmatterCloseIdx(lines)
	if closeIdx < 0 {
		return nil, norm, false
	}
	return lines[1:closeIdx], strings.Join(lines[closeIdx+1:], "\n"), true
}

// UnquoteYAMLValue unquotes a YAML scalar value and strips unquoted inline comments (` #...`).
func UnquoteYAMLValue(s string) string {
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

// ParseFlowList parses a YAML flow list (`[a, "b, c", 'd']`) into unquoted non-empty items.
func ParseFlowList(s string) ([]string, bool) {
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
			if val := UnquoteYAMLValue(cur.String()); val != "" {
				items = append(items, val)
			}
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if val := UnquoteYAMLValue(cur.String()); val != "" {
		items = append(items, val)
	}
	return items, true
}

// ParseFrontmatter parses leading YAML frontmatter from raw Markdown text.
func ParseFrontmatter(raw string) FrontmatterResult {
	norm := normalizeMarkdownNewlines(raw)
	return ParseFrontmatterLines(strings.Split(norm, "\n"))
}

// ParseFrontmatterLines parses leading YAML frontmatter from pre-split normalized lines.
func ParseFrontmatterLines(lines []string) FrontmatterResult {
	closeIdx := findFrontmatterCloseIdx(lines)
	if closeIdx < 0 {
		return FrontmatterResult{}
	}

	var res FrontmatterResult
	res.HasFrontmatter = true
	res.BodyStartIndex = closeIdx + 1
	activeListKey := ""

	for i := 1; i < closeIdx; i++ {
		lineNum := i + 1
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		if strings.HasPrefix(trimmed, "- ") || trimmed == "-" {
			itemVal := UnquoteYAMLValue(strings.TrimSpace(strings.TrimPrefix(trimmed, "-")))
			if itemVal != "" {
				appendFrontmatterListItem(&res, activeListKey, itemVal, lineNum)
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
			res.Frontmatter.Type = UnquoteYAMLValue(rest)
		case "id":
			res.Frontmatter.ID = UnquoteYAMLValue(rest)
		case "created_at":
			res.Frontmatter.CreatedAt = UnquoteYAMLValue(rest)
		case "title":
			res.Frontmatter.Title = UnquoteYAMLValue(rest)
		case "category":
			res.Frontmatter.Category = UnquoteYAMLValue(rest)
		case "audio":
			res.AudioLine = lineNum
			activeListKey = parseListField(&res, "audio", rest, lineNum, false)
		case "exclude_todos", "ignore_todos":
			val := strings.ToLower(strings.TrimSpace(UnquoteYAMLValue(rest)))
			if val == "true" || val == "1" || val == "yes" {
				res.Frontmatter.ExcludeTodos = true
			} else if val == "false" || val == "0" || val == "no" {
				res.Frontmatter.ExcludeTodos = false
			}
		case "todos":
			val := strings.ToLower(strings.TrimSpace(UnquoteYAMLValue(rest)))
			if val == "false" || val == "0" || val == "no" {
				res.Frontmatter.ExcludeTodos = true
			}
		case "links":
			activeListKey = parseListField(&res, "links", rest, lineNum, false)
		case "tags":
			activeListKey = parseListField(&res, "tags", rest, lineNum, true)
		case "alias", "aliases":
			activeListKey = parseListField(&res, "aliases", rest, lineNum, false)
		}
	}

	return res
}

func normalizeMarkdownNewlines(raw string) string {
	content := strings.TrimPrefix(raw, "\uFEFF")
	return strings.ReplaceAll(content, "\r\n", "\n")
}

func findFrontmatterCloseIdx(lines []string) int {
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return -1
	}
	for i := 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "---" || trimmed == "..." {
			return i
		}
	}
	return -1
}

func appendFrontmatterListItem(res *FrontmatterResult, key, item string, lineNum int) {
	switch key {
	case "links":
		res.Frontmatter.Links = append(res.Frontmatter.Links, item)
		res.LinkEntries = append(res.LinkEntries, LinkEntry{Raw: item, Line: lineNum})
	case "tags":
		res.Frontmatter.Tags = append(res.Frontmatter.Tags, item)
	case "aliases":
		res.Frontmatter.Aliases = append(res.Frontmatter.Aliases, item)
	case "audio":
		res.Frontmatter.AudioFiles = append(res.Frontmatter.AudioFiles, item)
		if res.Frontmatter.Audio == "" {
			res.Frontmatter.Audio = item
		}
	}
}

func parseListField(res *FrontmatterResult, key, rest string, lineNum int, splitTagScalar bool) string {
	if rest == "" {
		return key
	}
	if items, ok := ParseFlowList(rest); ok {
		for _, it := range items {
			appendFrontmatterListItem(res, key, it, lineNum)
		}
		return ""
	}
	val := UnquoteYAMLValue(rest)
	if val == "" {
		return ""
	}
	if splitTagScalar {
		for _, part := range strings.FieldsFunc(val, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
			if part != "" {
				appendFrontmatterListItem(res, key, part, lineNum)
			}
		}
		return ""
	}
	appendFrontmatterListItem(res, key, val, lineNum)
	return ""
}
