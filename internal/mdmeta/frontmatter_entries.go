package mdmeta

import "strings"

// FrontmatterEntry represents a key/value entry in YAML frontmatter.
type FrontmatterEntry struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ParsedFrontmatterEntries holds parsed key/value entries and the Markdown body.
type ParsedFrontmatterEntries struct {
	Entries        []FrontmatterEntry `json:"entries"`
	Body           string             `json:"body"`
	HasFrontmatter bool               `json:"hasFrontmatter"`
	TodosExcluded  bool               `json:"todosExcluded"`
}

// ParseFrontmatterEntries extracts key/value entries from leading YAML frontmatter.
func ParseFrontmatterEntries(markdown string) ParsedFrontmatterEntries {
	fmLines, body, hasFM := SplitFrontmatter(markdown)
	if !hasFM {
		return ParsedFrontmatterEntries{
			Entries: []FrontmatterEntry{},
			Body:    body,
		}
	}

	entries := make([]FrontmatterEntry, 0, len(fmLines))
	todosExcluded := false
	for _, line := range fmLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if colonIdx := strings.IndexByte(line, ':'); colonIdx > 0 {
			key := strings.TrimSpace(line[:colonIdx])
			val := strings.TrimSpace(line[colonIdx+1:])
			entries = append(entries, FrontmatterEntry{
				Key:   key,
				Value: val,
			})
			lowerKey := strings.ToLower(key)
			lowerVal := strings.ToLower(UnquoteYAMLValue(val))
			switch lowerKey {
			case "exclude_todos", "ignore_todos":
				if lowerVal == "true" || lowerVal == "1" || lowerVal == "yes" {
					todosExcluded = true
				} else if lowerVal == "false" || lowerVal == "0" || lowerVal == "no" {
					todosExcluded = false
				}
			case "todos":
				if lowerVal == "false" || lowerVal == "0" || lowerVal == "no" {
					todosExcluded = true
				}
			}
		} else if len(entries) > 0 && strings.HasPrefix(trimmed, "- ") {
			item := strings.TrimSpace(trimmed[2:])
			if entries[len(entries)-1].Value != "" {
				entries[len(entries)-1].Value += ", " + item
			} else {
				entries[len(entries)-1].Value = item
			}
		}
	}

	return ParsedFrontmatterEntries{
		Entries:        entries,
		Body:           body,
		HasFrontmatter: true,
		TodosExcluded:  todosExcluded,
	}
}

// ApplyFrontmatterEntries replaces leading YAML frontmatter with the provided entries.
func ApplyFrontmatterEntries(markdown string, entries []FrontmatterEntry) string {
	_, body, _ := SplitFrontmatter(markdown)
	cleaned := make([]FrontmatterEntry, 0, len(entries))
	for _, e := range entries {
		k := sanitizeSingleLineYAML(e.Key)
		k = strings.ReplaceAll(k, ":", "")
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		cleaned = append(cleaned, FrontmatterEntry{
			Key:   k,
			Value: sanitizeSingleLineYAML(e.Value),
		})
	}
	if len(cleaned) == 0 {
		return strings.TrimLeft(body, "\r\n")
	}
	yamlLines := make([]string, 0, len(cleaned))
	for _, e := range cleaned {
		yamlLines = append(yamlLines, formatFrontmatterEntry(e.Key, e.Value))
	}
	if body == "" {
		return "---\n" + strings.Join(yamlLines, "\n") + "\n---"
	}
	return "---\n" + strings.Join(yamlLines, "\n") + "\n---\n" + body
}

// ApplyRawFrontmatterYAML replaces leading YAML frontmatter with raw YAML text.
func ApplyRawFrontmatterYAML(markdown, rawYAMLInput string) string {
	_, body, _ := SplitFrontmatter(markdown)
	norm := normalizeMarkdownNewlines(strings.TrimSpace(rawYAMLInput))
	rawLines := strings.Split(norm, "\n")
	if len(rawLines) > 0 && strings.TrimSpace(rawLines[0]) == "---" {
		rawLines = rawLines[1:]
	}
	if len(rawLines) > 0 {
		last := strings.TrimSpace(rawLines[len(rawLines)-1])
		if last == "---" || last == "..." {
			rawLines = rawLines[:len(rawLines)-1]
		}
	}
	safeLines := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		t := strings.TrimSpace(line)
		// Strip embedded frontmatter closing delimiters to prevent breaking out of YAML block.
		if t == "---" || t == "..." {
			continue
		}
		safeLines = append(safeLines, line)
	}
	cleaned := strings.TrimSpace(strings.Join(safeLines, "\n"))
	if cleaned == "" {
		return strings.TrimLeft(body, "\r\n")
	}
	if body == "" {
		return "---\n" + cleaned + "\n---"
	}
	return "---\n" + cleaned + "\n---\n" + body
}

func sanitizeSingleLineYAML(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.TrimSpace(s)
	if s == "---" || s == "..." {
		return ""
	}
	return s
}

func formatFrontmatterEntry(key, value string) string {
	if value == "" {
		return key + ":"
	}
	lowerKey := strings.ToLower(key)
	isListKey := lowerKey == "aliases" || lowerKey == "alias" || lowerKey == "tags"
	if isListKey && strings.Contains(value, ",") && !(strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]")) {
		parts := strings.Split(value, ",")
		items := make([]string, 0, len(parts))
		for _, p := range parts {
			if t := strings.TrimSpace(p); t != "" {
				items = append(items, t)
			}
		}
		if len(items) > 0 {
			return key + ": [" + strings.Join(items, ", ") + "]"
		}
	}
	return key + ": " + value
}
