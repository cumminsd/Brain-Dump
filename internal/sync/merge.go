package sync

import (
	"bytes"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

const maxMergeableTextBytes = 4 * 1024 * 1024

type diffHunk struct {
	baseStart int
	baseEnd   int
	lines     []string
}

// isMergeableText reports whether a file is small UTF-8 text suitable for 3-way line merging.
func isMergeableText(relPath string, data []byte) bool {
	if len(data) > maxMergeableTextBytes {
		return false
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return false
	}
	switch strings.ToLower(path.Ext(relPath)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".pdf", ".docx", ".xlsx", ".pptx", ".mp3", ".wav", ".ogg", ".webm", ".zip", ".zst":
		return false
	default:
		return true
	}
}

// ThreeWayMerge performs a deterministic line-based 3-way merge of local and remote against base.
// Non-overlapping edits and identical edits merge cleanly; colliding edits emit standard conflict markers.
func ThreeWayMerge(base, local, remote string) (string, bool) {
	if local == remote {
		return normalizeLF(local), false
	}
	baseLines := splitLines(base)
	localLines := splitLines(local)
	remoteLines := splitLines(remote)

	localHunks := diffHunks(baseLines, localLines)
	remoteHunks := diffHunks(baseLines, remoteLines)

	var out []string
	hasConflict := false
	li, ri := 0, 0
	pos := 0

	for pos <= len(baseLines) {
		var lh, rh *diffHunk
		if li < len(localHunks) && localHunks[li].baseStart == pos {
			lh = &localHunks[li]
		}
		if ri < len(remoteHunks) && remoteHunks[ri].baseStart == pos {
			rh = &remoteHunks[ri]
		}

		if lh == nil && rh == nil {
			if pos < len(baseLines) {
				out = append(out, baseLines[pos])
			}
			pos++
			continue
		}

		// Single-sided insertion at pos when the other side has no edit starting at pos.
		if lh != nil && lh.baseStart == lh.baseEnd && rh == nil {
			out = append(out, lh.lines...)
			li++
			continue
		}
		if rh != nil && rh.baseStart == rh.baseEnd && lh == nil {
			out = append(out, rh.lines...)
			ri++
			continue
		}

		// Expand conflict/edit span until both hunk streams align at a clean base index.
		spanStart := pos
		spanEnd := pos
		if lh != nil && lh.baseEnd > spanEnd {
			spanEnd = lh.baseEnd
		}
		if rh != nil && rh.baseEnd > spanEnd {
			spanEnd = rh.baseEnd
		}

		lStart, rStart := li, ri
		for {
			advanced := false
			for li < len(localHunks) && (localHunks[li].baseStart < spanEnd || (localHunks[li].baseStart == spanEnd && localHunks[li].baseStart == localHunks[li].baseEnd && spanEnd == spanStart)) {
				if localHunks[li].baseEnd > spanEnd {
					spanEnd = localHunks[li].baseEnd
				}
				li++
				advanced = true
			}
			for ri < len(remoteHunks) && (remoteHunks[ri].baseStart < spanEnd || (remoteHunks[ri].baseStart == spanEnd && remoteHunks[ri].baseStart == remoteHunks[ri].baseEnd && spanEnd == spanStart)) {
				if remoteHunks[ri].baseEnd > spanEnd {
					spanEnd = remoteHunks[ri].baseEnd
				}
				ri++
				advanced = true
			}
			if !advanced {
				break
			}
		}

		localSpan := applyHunksToSpan(baseLines, spanStart, spanEnd, localHunks[lStart:li])
		remoteSpan := applyHunksToSpan(baseLines, spanStart, spanEnd, remoteHunks[rStart:ri])

		if slices.Equal(localSpan, remoteSpan) {
			out = append(out, localSpan...)
		} else if li == lStart {
			// Only remote changed in this span.
			out = append(out, remoteSpan...)
		} else if ri == rStart {
			// Only local changed in this span.
			out = append(out, localSpan...)
		} else {
			hasConflict = true
			out = append(out, "<<<<<<< Local")
			out = append(out, localSpan...)
			out = append(out, "=======")
			out = append(out, remoteSpan...)
			out = append(out, ">>>>>>> Remote")
		}

		if spanEnd == pos {
			if pos < len(baseLines) {
				out = append(out, baseLines[pos])
			}
			pos++
		} else {
			pos = spanEnd
		}
	}

	return strings.Join(out, "\n"), hasConflict
}

func applyHunksToSpan(baseLines []string, start, end int, hunks []diffHunk) []string {
	var res []string
	cur := start
	for _, h := range hunks {
		if h.baseStart > cur {
			res = append(res, baseLines[cur:h.baseStart]...)
		}
		res = append(res, h.lines...)
		cur = h.baseEnd
	}
	if cur < end {
		res = append(res, baseLines[cur:end]...)
	}
	return res
}

func diffHunks(a, b []string) []diffHunk {
	n, m := len(a), len(b)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	var hunks []diffHunk
	i, j := 0, 0
	for i < n || j < m {
		if i < n && j < m && a[i] == b[j] {
			i++
			j++
			continue
		}
		aStart, bStart := i, j
		for (i < n || j < m) && !(i < n && j < m && a[i] == b[j] && dp[i][j] >= dp[i+1][j] && dp[i][j] >= dp[i][j+1]) {
			if i < n && (j == m || dp[i+1][j] >= dp[i][j+1]) {
				i++
			} else {
				j++
			}
		}
		lines := make([]string, j-bStart)
		copy(lines, b[bStart:j])
		hunks = append(hunks, diffHunk{
			baseStart: aStart,
			baseEnd:   i,
			lines:     lines,
		})
	}
	return hunks
}

func normalizeLF(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}

func splitLines(s string) []string {
	return strings.Split(normalizeLF(s), "\n")
}
