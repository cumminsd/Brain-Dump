package mdmeta

import (
	"reflect"
	"testing"
)

func TestFrontmatterEndLine(t *testing.T) {
	cases := []struct {
		name string
		text string
		want int
	}{
		{
			name: "no frontmatter",
			text: "# Heading\nBody text\n",
			want: 0,
		},
		{
			name: "single line without newline",
			text: "---",
			want: 0,
		},
		{
			name: "unclosed frontmatter",
			text: "---\ntitle: Hello\nbody\n",
			want: 0,
		},
		{
			name: "standard triple dash",
			text: "---\ntitle: Hello\ntags: [a, b]\n---\n# Body\n",
			want: 4,
		},
		{
			name: "dot delimiter with crlf and trailing spaces",
			text: "---  \r\ntitle: Hello\r\n... \t\r\nBody",
			want: 3,
		},
		{
			name: "empty frontmatter",
			text: "---\n---\nBody",
			want: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FrontmatterEndLine(tc.text); got != tc.want {
				t.Errorf("FrontmatterEndLine() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestSplitFrontmatter(t *testing.T) {
	raw := "\uFEFF---\r\nid: evt-1\r\ntitle: \"Standup\"\r\n---\r\n\r\n# Notes\r\n"
	fmLines, body, hasFM := SplitFrontmatter(raw)
	if !hasFM {
		t.Fatalf("expected hasFM=true")
	}
	wantLines := []string{"id: evt-1", `title: "Standup"`}
	if !reflect.DeepEqual(fmLines, wantLines) {
		t.Errorf("fmLines = %#v, want %#v", fmLines, wantLines)
	}
	if body != "\n# Notes\n" {
		t.Errorf("body = %q, want %q", body, "\n# Notes\n")
	}

	fmLines, body, hasFM = SplitFrontmatter("# Just a heading\r\n")
	if hasFM || fmLines != nil || body != "# Just a heading\n" {
		t.Errorf("unexpected non-frontmatter split: fm=%v body=%q hasFM=%v", fmLines, body, hasFM)
	}
}

func TestUnquoteYAMLValue(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`  "hello \"world\" \\ test"  `, `hello "world" \ test`},
		{`'single quoted'`, `single quoted`},
		{`plain value # inline comment`, `plain value`},
		{`"quoted # not a comment"`, `quoted # not a comment`},
		{`  `, ``},
	}
	for _, tc := range cases {
		if got := UnquoteYAMLValue(tc.in); got != tc.want {
			t.Errorf("UnquoteYAMLValue(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseFlowList(t *testing.T) {
	got, ok := ParseFlowList(`["[[People/Sara, Jr]]", '[[Projects/Alpha]]', tag1, ""]`)
	if !ok {
		t.Fatalf("expected ok=true")
	}
	want := []string{"[[People/Sara, Jr]]", "[[Projects/Alpha]]", "tag1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseFlowList() = %#v, want %#v", got, want)
	}

	if _, ok := ParseFlowList("not-a-list"); ok {
		t.Errorf("expected ok=false for non-list")
	}
}

func TestParseFrontmatter(t *testing.T) {
	raw := `---
type: event
id: evt_123
created_at: 2026-12-05T10:00:00Z
title: "Weekly Sync"
category: phone-call
audio: "[[assets/audio/rec.opus]]"
exclude_todos: true
links:
  - "[[People/Alice]]"
  - [[Projects/Roadmap]]
tags: [work, planning]
aliases:
  - "Sync"
  - Standup
---
# Body
`
	res := ParseFrontmatter(raw)
	if !res.HasFrontmatter {
		t.Fatalf("expected HasFrontmatter=true")
	}
	if res.BodyStartIndex != 16 {
		t.Errorf("BodyStartIndex = %d, want 16", res.BodyStartIndex)
	}
	if res.AudioLine != 7 {
		t.Errorf("AudioLine = %d, want 7", res.AudioLine)
	}
	fm := res.Frontmatter
	if fm.Type != "event" || fm.ID != "evt_123" || fm.CreatedAt != "2026-12-05T10:00:00Z" ||
		fm.Title != "Weekly Sync" || fm.Category != "phone-call" || fm.Audio != "[[assets/audio/rec.opus]]" || !fm.ExcludeTodos {
		t.Errorf("unexpected scalar fields: %+v", fm)
	}
	wantLinks := []string{"[[People/Alice]]", "[[Projects/Roadmap]]"}
	if !reflect.DeepEqual(fm.Links, wantLinks) {
		t.Errorf("Links = %#v, want %#v", fm.Links, wantLinks)
	}
	wantEntries := []LinkEntry{
		{Raw: "[[People/Alice]]", Line: 10},
		{Raw: "[[Projects/Roadmap]]", Line: 11},
	}
	if !reflect.DeepEqual(res.LinkEntries, wantEntries) {
		t.Errorf("LinkEntries = %#v, want %#v", res.LinkEntries, wantEntries)
	}
	if !reflect.DeepEqual(fm.Tags, []string{"work", "planning"}) {
		t.Errorf("Tags = %#v", fm.Tags)
	}
	if !reflect.DeepEqual(fm.Aliases, []string{"Sync", "Standup"}) {
		t.Errorf("Aliases = %#v", fm.Aliases)
	}
}

func TestParseFrontmatterAliasVariants(t *testing.T) {
	res1 := ParseFrontmatter("---\nalias: \"Single Alias\"\n---\n")
	if !reflect.DeepEqual(res1.Frontmatter.Aliases, []string{"Single Alias"}) {
		t.Errorf("scalar alias = %#v", res1.Frontmatter.Aliases)
	}
	res2 := ParseFrontmatter("---\naliases: [\"A\", 'B']\n---\n")
	if !reflect.DeepEqual(res2.Frontmatter.Aliases, []string{"A", "B"}) {
		t.Errorf("flow aliases = %#v", res2.Frontmatter.Aliases)
	}
	res3 := ParseFrontmatter("---\ntodos: false\n---\n")
	if !res3.Frontmatter.ExcludeTodos {
		t.Errorf("expected todos: false to set ExcludeTodos=true")
	}
}
