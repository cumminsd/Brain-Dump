package history

import (
	"bytes"
	"fmt"
	"strings"
)

// DiffKind identifies the operation on a line in a version diff.
type DiffKind string

const (
	DiffEqual  DiffKind = "equal"
	DiffDelete DiffKind = "delete"
	DiffInsert DiffKind = "insert"
)

// DiffLine represents a single line in a structured line-by-line diff.
type DiffLine struct {
	Kind    DiffKind `json:"kind"`
	Text    string   `json:"text"`
	OldLine int      `json:"oldLine,omitempty"`
	NewLine int      `json:"newLine,omitempty"`
}

// DiffResult contains both structured line-by-line diff ops and unified diff text.
type DiffResult struct {
	SnapshotID string     `json:"snapshotId"`
	RelPath    string     `json:"relPath"`
	HasChanges bool       `json:"hasChanges"`
	Lines      []DiffLine `json:"lines"`
	Unified    string     `json:"unified"`
}

func splitLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	normalized := strings.ReplaceAll(string(data), "\r\n", "\n")
	normalized = strings.TrimSuffix(normalized, "\n")
	return strings.Split(normalized, "\n")
}

func computeLineDiff(snapshotID, relPath string, oldBytes, newBytes []byte) DiffResult {
	oldLines := splitLines(oldBytes)
	newLines := splitLines(newBytes)

	if bytes.Equal(oldBytes, newBytes) {
		lines := make([]DiffLine, len(oldLines))
		for i, text := range oldLines {
			lines[i] = DiffLine{
				Kind:    DiffEqual,
				Text:    text,
				OldLine: i + 1,
				NewLine: i + 1,
			}
		}
		return DiffResult{
			SnapshotID: snapshotID,
			RelPath:    relPath,
			HasChanges: false,
			Lines:      lines,
		}
	}

	// Trim matching prefix and suffix in O(N) before running Myers O(ND) on the middle window.
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}

	oldEnd := len(oldLines)
	newEnd := len(newLines)
	for oldEnd > prefix && newEnd > prefix && oldLines[oldEnd-1] == newLines[newEnd-1] {
		oldEnd--
		newEnd--
	}

	midOps := myersDiff(oldLines[prefix:oldEnd], newLines[prefix:newEnd])

	lines := make([]DiffLine, 0, prefix+len(midOps)+(len(oldLines)-oldEnd)+2)
	oldLineNum := 1
	newLineNum := 1

	for i := 0; i < prefix; i++ {
		lines = append(lines, DiffLine{
			Kind:    DiffEqual,
			Text:    oldLines[i],
			OldLine: oldLineNum,
			NewLine: newLineNum,
		})
		oldLineNum++
		newLineNum++
	}

	hasLineEdits := len(midOps) > 0
	for _, op := range midOps {
		switch op.Kind {
		case DiffEqual:
			lines = append(lines, DiffLine{
				Kind:    DiffEqual,
				Text:    op.Text,
				OldLine: oldLineNum,
				NewLine: newLineNum,
			})
			oldLineNum++
			newLineNum++
		case DiffDelete:
			lines = append(lines, DiffLine{
				Kind:    DiffDelete,
				Text:    op.Text,
				OldLine: oldLineNum,
			})
			oldLineNum++
		case DiffInsert:
			lines = append(lines, DiffLine{
				Kind:    DiffInsert,
				Text:    op.Text,
				NewLine: newLineNum,
			})
			newLineNum++
		}
	}

	for i := oldEnd; i < len(oldLines); i++ {
		lines = append(lines, DiffLine{
			Kind:    DiffEqual,
			Text:    oldLines[i],
			OldLine: oldLineNum,
			NewLine: newLineNum,
		})
		oldLineNum++
		newLineNum++
	}

	// Handle trailing-newline-only difference cleanly if all split lines matched.
	if !hasLineEdits && len(oldLines) > 0 {
		lastIdx := len(lines) - 1
		lastText := lines[lastIdx].Text
		lines = append(lines[:lastIdx],
			DiffLine{Kind: DiffDelete, Text: lastText, OldLine: len(oldLines)},
			DiffLine{Kind: DiffInsert, Text: lastText, NewLine: len(newLines)},
		)
	}

	return DiffResult{
		SnapshotID: snapshotID,
		RelPath:    relPath,
		HasChanges: true,
		Lines:      lines,
		Unified:    formatUnifiedDiff(snapshotID, relPath, len(oldLines), len(newLines), lines),
	}
}

func myersDiff(a, b []string) []DiffLine {
	n := len(a)
	m := len(b)
	if n == 0 && m == 0 {
		return nil
	}
	if n == 0 {
		out := make([]DiffLine, m)
		for i, s := range b {
			out[i] = DiffLine{Kind: DiffInsert, Text: s}
		}
		return out
	}
	if m == 0 {
		out := make([]DiffLine, n)
		for i, s := range a {
			out[i] = DiffLine{Kind: DiffDelete, Text: s}
		}
		return out
	}

	maxD := n + m
	offset := maxD
	v := make([]int, 2*maxD+1)
	// trace[d] holds only the active [-d..d] window of v as it stood before step d,
	// so memory grows with the edit distance D (O(D^2)) instead of O(D*(N+M)).
	trace := make([][]int, 0, 64)

	var finalD int
found:
	for d := 0; d <= maxD; d++ {
		window := make([]int, 2*d+1)
		copy(window, v[offset-d:offset+d+1])
		trace = append(trace, window)

		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = v[offset+k+1]
			} else {
				x = v[offset+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[offset+k] = x
			if x >= n && y >= m {
				finalD = d
				break found
			}
		}
	}

	var rev []DiffLine
	x := n
	y := m
	for d := finalD; d > 0; d-- {
		vPrev := trace[d] // index with k+d
		k := x - y
		var prevK int
		if k == -d || (k != d && vPrev[d+k-1] < vPrev[d+k+1]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := vPrev[d+prevK]
		prevY := prevX - prevK

		for x > prevX && y > prevY {
			rev = append(rev, DiffLine{Kind: DiffEqual, Text: a[x-1]})
			x--
			y--
		}
		if x == prevX {
			rev = append(rev, DiffLine{Kind: DiffInsert, Text: b[y-1]})
			y--
		} else {
			rev = append(rev, DiffLine{Kind: DiffDelete, Text: a[x-1]})
			x--
		}
	}
	for x > 0 && y > 0 {
		rev = append(rev, DiffLine{Kind: DiffEqual, Text: a[x-1]})
		x--
		y--
	}

	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

func formatUnifiedDiff(snapshotID, relPath string, oldCount, newCount int, lines []DiffLine) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- snapshot/%s\n", snapshotID)
	fmt.Fprintf(&sb, "+++ current/%s\n", relPath)
	oldStart := 1
	if oldCount == 0 {
		oldStart = 0
	}
	newStart := 1
	if newCount == 0 {
		newStart = 0
	}
	fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
	for _, ln := range lines {
		switch ln.Kind {
		case DiffEqual:
			sb.WriteByte(' ')
		case DiffDelete:
			sb.WriteByte('-')
		case DiffInsert:
			sb.WriteByte('+')
		}
		sb.WriteString(ln.Text)
		sb.WriteByte('\n')
	}
	return sb.String()
}
