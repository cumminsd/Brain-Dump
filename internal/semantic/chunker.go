package semantic

import (
	"regexp"
	"strings"
)

const (
	footerStartMarker = "<!-- braindump:events:start -->"
	footerEndMarker   = "<!-- braindump:events:end -->"
)

var headingLineRe = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*$`)

// ChunkMarkdown splits a Markdown document into heading-scoped chunks while skipping
// YAML frontmatter, fenced code blocks, and <!-- braindump:events:start --> footers.
func ChunkMarkdown(relPath, content string, maxChunkChars int) []Chunk {
	if maxChunkChars <= 0 {
		maxChunkChars = 1000
	}
	normalized := strings.ReplaceAll(strings.TrimPrefix(content, "\uFEFF"), "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	startIdx := 0
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			trimmed := strings.TrimSpace(lines[i])
			if trimmed == "---" || trimmed == "..." {
				startIdx = i + 1
				break
			}
		}
	}

	var chunks []Chunk
	currentHeading := ""
	var buf strings.Builder
	var inFence bool
	var fenceChar byte
	var fenceLen int
	var inFooter bool

	flush := func() {
		text := strings.TrimSpace(buf.String())
		buf.Reset()
		if text == "" {
			return
		}
		for len(text) > maxChunkChars {
			cut := maxChunkChars
			if sp := strings.LastIndexByte(text[:cut], ' '); sp > maxChunkChars/2 {
				cut = sp
			}
			part := strings.TrimSpace(text[:cut])
			if part != "" {
				chunks = append(chunks, Chunk{
					Path:       relPath,
					ChunkIndex: len(chunks),
					Heading:    currentHeading,
					Text:       part,
				})
			}
			text = strings.TrimSpace(text[cut:])
		}
		if text != "" {
			chunks = append(chunks, Chunk{
				Path:       relPath,
				ChunkIndex: len(chunks),
				Heading:    currentHeading,
				Text:       text,
			})
		}
	}

	for i := startIdx; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		if inFooter {
			if trimmed == footerEndMarker {
				inFooter = false
			}
			continue
		}
		if !inFence && trimmed == footerStartMarker {
			flush()
			inFooter = true
			continue
		}

		if inFence {
			if isFenceClose(trimmed, fenceChar, fenceLen) {
				inFence = false
			}
			continue
		}
		if ch, n, ok := isFenceOpen(trimmed); ok {
			inFence = true
			fenceChar, fenceLen = ch, n
			continue
		}

		if hm := headingLineRe.FindStringSubmatch(trimmed); hm != nil {
			flush()
			currentHeading = strings.TrimSpace(hm[2])
			continue
		}

		if trimmed == "" {
			if buf.Len() > maxChunkChars/2 {
				flush()
			} else if buf.Len() > 0 {
				buf.WriteByte('\n')
			}
			continue
		}

		if buf.Len() > 0 {
			buf.WriteByte('\n')
		}
		buf.WriteString(trimmed)
	}
	flush()
	return chunks
}

func isFenceOpen(trimmed string) (byte, int, bool) {
	if len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0, false
	}
	ch := trimmed[0]
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	return ch, n, true
}

func isFenceClose(trimmed string, ch byte, minLen int) bool {
	if len(trimmed) < minLen || trimmed[0] != ch {
		return false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	return n >= minLen && strings.TrimSpace(trimmed[n:]) == ""
}
