package todos

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/darin/braindump/internal/index"
)

// ClassifySourceKind returns SourceKindEvent for paths under events/ and SourceKindNote otherwise.
func ClassifySourceKind(cleanRel string) string {
	if cleanRel == "events" || strings.HasPrefix(cleanRel, "events/") {
		return SourceKindEvent
	}
	return SourceKindNote
}

// isQueryEligibleMarkdown returns true for Note and Event .md files, skipping internal metadata/assets/templates.
func isQueryEligibleMarkdown(cleanRel string) bool {
	if !strings.HasSuffix(strings.ToLower(cleanRel), ".md") {
		return false
	}
	if cleanRel == ".braindump" || strings.HasPrefix(cleanRel, ".braindump/") {
		return false
	}
	if cleanRel == "assets" || strings.HasPrefix(cleanRel, "assets/") {
		return false
	}
	if cleanRel == "templates" || strings.HasPrefix(cleanRel, "templates/") {
		return false
	}
	return true
}

// LineFingerprint computes the SHA-256 hex digest of a normalized single line.
func LineFingerprint(line string) string {
	normalized := strings.TrimSuffix(line, "\r")
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

// ParseDocument extracts all inline todos from a Markdown Note or Event, skipping frontmatter and fenced code blocks.
func ParseDocument(sourcePath string, raw []byte) ([]Todo, error) {
	cleanRel := strings.ReplaceAll(strings.TrimSpace(sourcePath), "\\", "/")
	doc, err := index.ParseMarkdown(cleanRel, raw)
	if err != nil {
		return nil, err
	}
	kind := ClassifySourceKind(cleanRel)
	out := make([]Todo, 0, len(doc.Todos))
	for _, pt := range doc.Todos {
		out = append(out, parsedToTodo(cleanRel, kind, pt))
	}
	return out, nil
}

func parsedToTodo(sourcePath, sourceKind string, pt index.ParsedTodo) Todo {
	props := make(map[string]string, len(pt.Properties))
	for k, v := range pt.Properties {
		props[k] = v
	}
	return Todo{
		TodoID:          pt.TodoID,
		SourcePath:      sourcePath,
		SourceKind:      sourceKind,
		LineNumber:      pt.LineNumber,
		LineFingerprint: pt.LineFingerprint,
		Completed:       pt.Completed,
		Body:            pt.Body,
		Category:        pt.Category,
		DueDate:         pt.DueDate,
		Priority:        props["priority"],
		CompletedDate:   props["completed"],
		Properties:      props,
	}
}

type propSpan struct {
	start int
	end   int // exclusive
	key   string
	value string
}

// findTodoPrefixOffset locates the list marker offset after leading whitespace and '>' blockquote markers.
func findTodoPrefixOffset(line string) (int, bool) {
	i := 0
	for i < len(line) {
		if line[i] == ' ' || line[i] == '\t' {
			i++
			continue
		}
		if line[i] == '>' {
			i++
			if i < len(line) && line[i] == ' ' {
				i++
			}
			continue
		}
		break
	}
	rest := line[i:]
	if len(rest) < 6 {
		return 0, false
	}
	if rest[0] != '-' && rest[0] != '*' && rest[0] != '+' {
		return 0, false
	}
	if rest[1] != ' ' && rest[1] != '\t' {
		return 0, false
	}
	if rest[2] != '[' || rest[4] != ']' {
		return 0, false
	}
	if rest[3] != ' ' && rest[3] != 'x' && rest[3] != 'X' {
		return 0, false
	}
	if rest[5] != ' ' && rest[5] != '\t' {
		return 0, false
	}
	return i, true
}

func computeInlineCodeMask(line string) []bool {
	mask := make([]bool, len(line))
	i := 0
	for i < len(line) {
		if line[i] != '`' {
			i++
			continue
		}
		tickLen := 0
		for i+tickLen < len(line) && line[i+tickLen] == '`' {
			tickLen++
		}
		closeIdx := -1
		j := i + tickLen
		for j < len(line) {
			if line[j] != '`' {
				j++
				continue
			}
			run := 0
			for j+run < len(line) && line[j+run] == '`' {
				run++
			}
			if run == tickLen {
				closeIdx = j
				break
			}
			j += run
		}
		if closeIdx < 0 {
			i += tickLen
			continue
		}
		for k := i; k < closeIdx+tickLen; k++ {
			mask[k] = true
		}
		i = closeIdx + tickLen
	}
	return mask
}

func scanPropertySpans(line string, contentStart int, codeMask []bool) []propSpan {
	var spans []propSpan
	for i := contentStart; i < len(line); i++ {
		if codeMask[i] || line[i] != '[' {
			continue
		}
		if i+1 < len(line) && line[i+1] == '[' {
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
		spans = append(spans, propSpan{
			start: i,
			end:   closeIdx + 1,
			key:   key,
			value: val,
		})
		i = closeIdx
	}
	return spans
}

func rewriteTodoLine(line string, setCheck *bool, setProps map[string]string, removeKeys []string) (string, error) {
	prefixOffset, ok := findTodoPrefixOffset(line)
	if !ok {
		return "", fmt.Errorf("%w: target line is not a valid todo", ErrTodoNotFound)
	}

	buf := []byte(line)
	if setCheck != nil {
		if *setCheck {
			buf[prefixOffset+3] = 'x'
		} else {
			buf[prefixOffset+3] = ' '
		}
	}
	updated := string(buf)

	if len(setProps) == 0 && len(removeKeys) == 0 {
		return updated, nil
	}

	removeSet := make(map[string]bool, len(removeKeys))
	for _, k := range removeKeys {
		k = strings.TrimSpace(k)
		if k != "" {
			removeSet[k] = true
		}
	}

	contentStart := prefixOffset + 6
	for contentStart < len(updated) && (updated[contentStart] == ' ' || updated[contentStart] == '\t') {
		contentStart++
	}
	codeMask := computeInlineCodeMask(updated)
	spans := scanPropertySpans(updated, contentStart, codeMask)

	// Track which keys in setProps were updated in-place.
	handled := make(map[string]bool, len(setProps))
	var out strings.Builder
	cursor := 0
	for _, sp := range spans {
		if removeSet[sp.key] {
			seg := updated[cursor:sp.start]
			// Trim a single separating space before or after the removed property to avoid double spaces.
			if strings.HasSuffix(seg, " ") && sp.end < len(updated) && updated[sp.end] == ' ' {
				seg = seg[:len(seg)-1]
			} else if strings.HasSuffix(seg, " ") && sp.end == len(updated) {
				seg = seg[:len(seg)-1]
			}
			out.WriteString(seg)
			cursor = sp.end
			continue
		}
		if newVal, hasSet := setProps[sp.key]; hasSet {
			out.WriteString(updated[cursor:sp.start])
			out.WriteString("[" + sp.key + ":: " + strings.TrimSpace(newVal) + "]")
			cursor = sp.end
			handled[sp.key] = true
			continue
		}
	}
	out.WriteString(updated[cursor:])

	result := strings.TrimRight(out.String(), " \t")

	// Append any new properties in deterministic sorted key order.
	var toAppend []string
	for k := range setProps {
		if !handled[k] {
			toAppend = append(toAppend, k)
		}
	}
	sort.Strings(toAppend)
	for _, k := range toAppend {
		result += " [" + k + ":: " + strings.TrimSpace(setProps[k]) + "]"
	}

	return result, nil
}
