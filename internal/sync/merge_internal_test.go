package sync

import (
	"bytes"
	"testing"
)

func TestIsMergeableText(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		path string
		data []byte
		want bool
	}{
		{
			name: "plain markdown",
			path: "notes/todo.md",
			data: []byte("# Title\n- [ ] task\n"),
			want: true,
		},
		{
			name: "empty text file",
			path: "notes/empty.md",
			data: nil,
			want: true,
		},
		{
			name: "binary extension png",
			path: "assets/images/pic.PNG",
			data: []byte("not-actually-png-bytes"),
			want: false,
		},
		{
			name: "binary extension pdf",
			path: "assets/pdfs/doc.pdf",
			data: []byte("%PDF-1.4"),
			want: false,
		},
		{
			name: "binary extension docx",
			path: "assets/word/spec.docx",
			data: []byte("plain"),
			want: false,
		},
		{
			name: "binary extension zst",
			path: "archive.zst",
			data: []byte("plain"),
			want: false,
		},
		{
			name: "nul byte in markdown",
			path: "notes/nul.md",
			data: []byte("hello\x00world"),
			want: false,
		},
		{
			name: "invalid utf-8",
			path: "notes/bad-utf8.md",
			data: []byte{0xff, 0xfe, 0xfd},
			want: false,
		},
		{
			name: "exactly 4 MiB valid utf-8",
			path: "notes/exact.md",
			data: bytes.Repeat([]byte("a"), maxMergeableTextBytes),
			want: true,
		},
		{
			name: "over 4 MiB",
			path: "notes/oversize.md",
			data: bytes.Repeat([]byte("a"), maxMergeableTextBytes+1),
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := isMergeableText(tc.path, tc.data); got != tc.want {
				t.Fatalf("isMergeableText(%q, len=%d) = %v, want %v", tc.path, len(tc.data), got, tc.want)
			}
		})
	}
}
