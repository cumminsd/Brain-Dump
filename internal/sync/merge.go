package sync

import (
	"bytes"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	maxMergeableTextBytes = 4 * 1024 * 1024
	// maxMyersD bounds edit-distance search per span so pathological 4 MiB files
	// with hundreds of thousands of completely rewritten lines stay fast and bounded.
	maxMyersD = 8192
)

type diffHunk struct {
	baseStart int
	baseEnd   int
	lines     []string
}

type matchPair struct {
	a int
	b int
}

// isMergeableTextExt reports whether a file extension can be 3-way line merged.
func isMergeableTextExt(relPath string) bool {
	switch strings.ToLower(path.Ext(relPath)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".pdf", ".docx", ".xlsx", ".pptx", ".mp3", ".wav", ".ogg", ".webm", ".zip", ".zst":
		return false
	default:
		return true
	}
}

// isMergeableText reports whether a file is small UTF-8 text suitable for 3-way line merging.
func isMergeableText(relPath string, data []byte) bool {
	if len(data) > maxMergeableTextBytes || !isMergeableTextExt(relPath) {
		return false
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return false
	}
	return true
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
	prefix := 0
	for prefix < n && prefix < m && a[prefix] == b[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < n-prefix && suffix < m-prefix && a[n-1-suffix] == b[m-1-suffix] {
		suffix++
	}

	aMidEnd := n - suffix
	bMidEnd := m - suffix
	if prefix == aMidEnd && prefix == bMidEnd {
		return nil
	}
	if prefix == aMidEnd {
		lines := make([]string, bMidEnd-prefix)
		copy(lines, b[prefix:bMidEnd])
		return []diffHunk{{
			baseStart: prefix,
			baseEnd:   prefix,
			lines:     lines,
		}}
	}
	if prefix == bMidEnd {
		return []diffHunk{{
			baseStart: prefix,
			baseEnd:   aMidEnd,
		}}
	}

	maxD := (aMidEnd - prefix + bMidEnd - prefix + 1) / 2
	if maxD > maxMyersD {
		maxD = maxMyersD
	}
	bufSize := 2*maxD + 3
	vf := make([]int, bufSize)
	vb := make([]int, bufSize)

	var matches []matchPair
	myersLCS(a, prefix, aMidEnd, b, prefix, bMidEnd, vf, vb, maxD+1, &matches)
	matches = append(matches, matchPair{a: aMidEnd, b: bMidEnd})

	var hunks []diffHunk
	curA, curB := prefix, prefix
	for _, mp := range matches {
		if curA < mp.a || curB < mp.b {
			lines := make([]string, mp.b-curB)
			copy(lines, b[curB:mp.b])
			hunks = append(hunks, diffHunk{
				baseStart: curA,
				baseEnd:   mp.a,
				lines:     lines,
			})
		}
		curA = mp.a + 1
		curB = mp.b + 1
	}
	return hunks
}

func myersLCS(a []string, a0, a1 int, b []string, b0, b1 int, vf, vb []int, offset int, matches *[]matchPair) {
	for a0 < a1 && b0 < b1 && a[a0] == b[b0] {
		*matches = append(*matches, matchPair{a: a0, b: b0})
		a0++
		b0++
	}
	sufStartA := a1
	for a0 < a1 && b0 < b1 && a[a1-1] == b[b1-1] {
		a1--
		b1--
	}

	n, m := a1-a0, b1-b0
	if n > 0 && m > 0 {
		if x, y, u, v, ok := findMiddleSnake(a, a0, a1, b, b0, b1, vf, vb, offset); ok {
			myersLCS(a, a0, a0+x, b, b0, b0+y, vf, vb, offset, matches)
			for t := 0; t < u-x; t++ {
				*matches = append(*matches, matchPair{a: a0 + x + t, b: b0 + y + t})
			}
			myersLCS(a, a0+u, a1, b, b0+v, b1, vf, vb, offset, matches)
		}
	}

	for a1 < sufStartA {
		*matches = append(*matches, matchPair{a: a1, b: b1})
		a1++
		b1++
	}
}

func findMiddleSnake(a []string, a0, a1 int, b []string, b0, b1 int, vf, vb []int, offset int) (x, y, u, v int, ok bool) {
	n, m := a1-a0, b1-b0
	delta := n - m
	odd := (delta & 1) != 0
	maxD := (n + m + 1) / 2
	if maxD > maxMyersD {
		maxD = maxMyersD
	}

	vf[offset+1] = 0
	vb[offset+1] = n

	for d := 0; d <= maxD; d++ {
		for k := -d; k <= d; k += 2 {
			var fx int
			if k == -d || (k != d && vf[offset+k-1] < vf[offset+k+1]) {
				fx = vf[offset+k+1]
			} else {
				fx = vf[offset+k-1] + 1
			}
			fy := fx - k
			sx, sy := fx, fy
			for fx < n && fy < m && a[a0+fx] == b[b0+fy] {
				fx++
				fy++
			}
			vf[offset+k] = fx
			if odd {
				c := delta - k
				if c >= -(d-1) && c <= d-1 && fx >= vb[offset+c] {
					return sx, sy, fx, fy, true
				}
			}
		}

		for c := -d; c <= d; c += 2 {
			var bx int
			if c == -d || (c != d && vb[offset+c-1] > vb[offset+c+1]) {
				bx = vb[offset+c+1]
			} else {
				bx = vb[offset+c-1] - 1
			}
			by := bx - (delta - c)
			ex, ey := bx, by
			for bx > 0 && by > 0 && a[a0+bx-1] == b[b0+by-1] {
				bx--
				by--
			}
			vb[offset+c] = bx
			if !odd {
				k := delta - c
				if k >= -d && k <= d && vf[offset+k] >= bx {
					return bx, by, ex, ey, true
				}
			}
		}
	}
	return 0, 0, 0, 0, false
}

func normalizeLF(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}

func splitLines(s string) []string {
	return strings.Split(normalizeLF(s), "\n")
}
