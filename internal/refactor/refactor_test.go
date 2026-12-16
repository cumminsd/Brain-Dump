package refactor_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/refactor"
	"github.com/darin/braindump/internal/testkit"
)

func TestNewService_FailFastValidation(t *testing.T) {
	t.Parallel()
	if _, err := refactor.NewService(nil); !errors.Is(err, refactor.ErrNilEventBus) {
		t.Fatalf("expected ErrNilEventBus when eventBus is nil, got %v", err)
	}
}

func TestMoveOrRename_ProtectedEventsDirAndTraversal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bus := testkit.NewInMemoryEventBus()
	svc, err := refactor.NewService(bus)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	fs := testkit.NewInMemoryMindFS()
	_ = fs.WriteFileAtomic(ctx, "People/Sara.md", []byte("# Sara\n"), ports.WriteScopeUser)
	_ = fs.WriteFileAtomic(ctx, "events/2026-11-28T10-00-00.md", []byte("# Sync\n"), ports.WriteScopeEventEngine)

	protectedCases := [][2]string{
		{"events/2026-11-28T10-00-00.md", "Notes/Meeting.md"},
		{"People/Sara.md", "events/2026-11-28T11-00-00.md"},
		{"events", "Archive/events"},
		{"People", "events"},
		{"People/Sara.md", "events/Sara.md"},
	}
	for _, tc := range protectedCases {
		if _, err := svc.MoveOrRename(ctx, fs, tc[0], tc[1]); !errors.Is(err, ports.ErrProtectedEventsDir) {
			t.Errorf("MoveOrRename(%q -> %q): expected ErrProtectedEventsDir, got %v", tc[0], tc[1], err)
		}
	}

	traversalCases := [][2]string{
		{"../outside.md", "Notes/in.md"},
		{"People/Sara.md", "../../escape.md"},
		{"/etc/passwd", "Notes/passwd.md"},
	}
	for _, tc := range traversalCases {
		if _, err := svc.MoveOrRename(ctx, fs, tc[0], tc[1]); !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Errorf("MoveOrRename(%q -> %q): expected ErrPathOutsideMind, got %v", tc[0], tc[1], err)
		}
	}
}

func TestMoveOrRename_SingleNote_RewritesAllLinkFormsAndSkipsCode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bus := testkit.NewInMemoryEventBus()
	svc, err := refactor.NewService(bus)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	var events []refactor.MovedEvent
	unsub := bus.Subscribe(refactor.TopicRefactorMoved, func(payload any) {
		ev, ok := payload.(refactor.MovedEvent)
		if !ok {
			t.Errorf("unexpected payload type %T", payload)
			return
		}
		events = append(events, ev)
	})
	defer unsub()

	fs := testkit.NewInMemoryMindFS()
	mustWrite(t, fs, "People/Sara.md", "# Sara\n\nSee [Alpha](../Projects/Project-Alpha.md#Goals) and ![Spec](../assets/pdfs/Spec.pdf).\n", ports.WriteScopeUser)
	mustWrite(t, fs, "Projects/Project-Alpha.md", `# Project Alpha

Lead: [[People/Sara]]
Short: [[Sara]]
Aliased: [[People/Sara|Sara Chen]]
Anchored: [[People/Sara#Bio]]
Anchor+Alias: [[Sara#Bio|her bio]]
Embed: ![[People/Sara#Summary]]
Relative: [Sara Profile](../People/Sara.md#Bio)

Inline code guard: `+"`[[People/Sara]]`"+` and `+"``[Sara](../People/Sara.md)``"+` must stay untouched.

`+"```markdown"+`
[[People/Sara]]
[[Sara]]
[Sara](../People/Sara.md)
`+"```"+`

~~~yaml
links:
  - "[[People/Sara]]"
~~~
`, ports.WriteScopeUser)

	mustWrite(t, fs, "events/2026-11-28T14-30-00.md", `---
type: event
id: evt_01
links:
  - "[[People/Sara]]"
  - "[[Projects/Project-Alpha]]"
---

# 1:1 Sync

Spoke with [[People/Sara|Sara]] about roadmap.
`, ports.WriteScopeEventEngine)

	mustWrite(t, fs, "events/2026-11-28T15-00-00.md", `---
type: event
links: ["[[People/Sara]]", "[[Projects/Project-Alpha]]"]
---

Quick follow-up with [[Sara]].
`, ports.WriteScopeEventEngine)

	mustWrite(t, fs, "Notes/Unrelated.md", "# Unrelated\n\nNothing to rewrite here.\n", ports.WriteScopeUser)

	// Move People/Sara.md -> Org/Coworkers/Sarah-Chen.md (both folder depth AND basename change!)
	res, err := svc.MoveOrRename(ctx, fs, "People/Sara.md", "Org/Coworkers/Sarah-Chen.md")
	if err != nil {
		t.Fatalf("MoveOrRename failed: %v", err)
	}

	if _, err := fs.ReadFile(ctx, "People/Sara.md"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("old path should be removed, got err=%v", err)
	}

	// Verify outgoing relative links inside moved note updated for deeper directory depth.
	movedContent := mustRead(t, fs, "Org/Coworkers/Sarah-Chen.md")
	wantMoved := "# Sara\n\nSee [Alpha](../../Projects/Project-Alpha.md#Goals) and ![Spec](../../assets/pdfs/Spec.pdf).\n"
	if movedContent != wantMoved {
		t.Errorf("moved note content mismatch:\ngot:\n%s\nwant:\n%s", movedContent, wantMoved)
	}

	// Verify Project-Alpha.md rewrites all real links while preserving aliases, anchors, and code blocks/spans.
	alphaContent := mustRead(t, fs, "Projects/Project-Alpha.md")
	wantAlpha := `# Project Alpha

Lead: [[Org/Coworkers/Sarah-Chen]]
Short: [[Org/Coworkers/Sarah-Chen]]
Aliased: [[Org/Coworkers/Sarah-Chen|Sara Chen]]
Anchored: [[Org/Coworkers/Sarah-Chen#Bio]]
Anchor+Alias: [[Org/Coworkers/Sarah-Chen#Bio|her bio]]
Embed: ![[Org/Coworkers/Sarah-Chen#Summary]]
Relative: [Sara Profile](../Org/Coworkers/Sarah-Chen.md#Bio)

Inline code guard: ` + "`[[People/Sara]]`" + ` and ` + "``[Sara](../People/Sara.md)``" + ` must stay untouched.

` + "```markdown" + `
[[People/Sara]]
[[Sara]]
[Sara](../People/Sara.md)
` + "```" + `

~~~yaml
links:
  - "[[People/Sara]]"
~~~
`
	if alphaContent != wantAlpha {
		t.Errorf("Project-Alpha.md mismatch:\ngot:\n%s\nwant:\n%s", alphaContent, wantAlpha)
	}

	// Verify both Event YAML frontmatter variants (block list & inline list) + Event body rewritten.
	ev1 := mustRead(t, fs, "events/2026-11-28T14-30-00.md")
	wantEv1 := `---
type: event
id: evt_01
links:
  - "[[Org/Coworkers/Sarah-Chen]]"
  - "[[Projects/Project-Alpha]]"
---

# 1:1 Sync

Spoke with [[Org/Coworkers/Sarah-Chen|Sara]] about roadmap.
`
	if ev1 != wantEv1 {
		t.Errorf("event 1 mismatch:\ngot:\n%s\nwant:\n%s", ev1, wantEv1)
	}

	ev2 := mustRead(t, fs, "events/2026-11-28T15-00-00.md")
	wantEv2 := `---
type: event
links: ["[[Org/Coworkers/Sarah-Chen]]", "[[Projects/Project-Alpha]]"]
---

Quick follow-up with [[Org/Coworkers/Sarah-Chen]].
`
	if ev2 != wantEv2 {
		t.Errorf("event 2 mismatch:\ngot:\n%s\nwant:\n%s", ev2, wantEv2)
	}

	// Verify event bus broadcast.
	if len(events) != 1 {
		t.Fatalf("expected 1 refactor.moved event, got %d", len(events))
	}
	wantRewritten := []string{
		"Org/Coworkers/Sarah-Chen.md",
		"Projects/Project-Alpha.md",
		"events/2026-11-28T14-30-00.md",
		"events/2026-11-28T15-00-00.md",
	}
	if res.OldPath != "People/Sara.md" || res.NewPath != "Org/Coworkers/Sarah-Chen.md" {
		t.Errorf("unexpected result paths: %+v", res)
	}
	if !reflect.DeepEqual(res.RewrittenFiles, wantRewritten) {
		t.Errorf("RewrittenFiles = %v, want %v", res.RewrittenFiles, wantRewritten)
	}
	if !reflect.DeepEqual(events[0], res) {
		t.Errorf("bus event %+v != result %+v", events[0], res)
	}
}

func TestMoveOrRename_DirectorySubtreeAndAmbiguousShortName(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bus := testkit.NewInMemoryEventBus()
	svc, err := refactor.NewService(bus)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	fs := testkit.NewInMemoryMindFS()
	mustWrite(t, fs, "People/Sara.md", "# Sara\n\nWorks with [Bob](Leads/Bob.md) on [Alpha](../Projects/Alpha.md).\n", ports.WriteScopeUser)
	mustWrite(t, fs, "People/Leads/Bob.md", "# Bob\n\nReports to [[People/Sara]].\n", ports.WriteScopeUser)
	// Ambiguous second Sara.md in Clients/!
	mustWrite(t, fs, "Clients/Sara.md", "# Client Sara\n", ports.WriteScopeUser)
	mustWrite(t, fs, "Projects/Alpha.md", "Team: [[People/Sara]], [[People/Leads/Bob]], [[Bob]], and ambiguous [[Sara]].\n", ports.WriteScopeUser)

	res, err := svc.MoveOrRename(ctx, fs, "People/", "Directory/Coworkers/")
	if err != nil {
		t.Fatalf("MoveOrRename subtree failed: %v", err)
	}

	if res.OldPath != "People" || res.NewPath != "Directory/Coworkers" {
		t.Errorf("got paths %q -> %q", res.OldPath, res.NewPath)
	}

	// Intra-subtree relative link [Bob](Leads/Bob.md) remains valid as Leads/Bob.md,
	// while external relative link ../Projects/Alpha.md becomes ../../Projects/Alpha.md!
	gotSara := mustRead(t, fs, "Directory/Coworkers/Sara.md")
	wantSara := "# Sara\n\nWorks with [Bob](Leads/Bob.md) on [Alpha](../../Projects/Alpha.md).\n"
	if gotSara != wantSara {
		t.Errorf("Sara.md mismatch:\ngot:  %q\nwant: %q", gotSara, wantSara)
	}

	gotBob := mustRead(t, fs, "Directory/Coworkers/Leads/Bob.md")
	wantBob := "# Bob\n\nReports to [[Directory/Coworkers/Sara]].\n"
	if gotBob != wantBob {
		t.Errorf("Bob.md mismatch:\ngot:  %q\nwant: %q", gotBob, wantBob)
	}

	// Unambiguous [[Bob]] IS rewritten, while ambiguous [[Sara]] is preserved untouched!
	gotAlpha := mustRead(t, fs, "Projects/Alpha.md")
	wantAlpha := "Team: [[Directory/Coworkers/Sara]], [[Directory/Coworkers/Leads/Bob]], [[Directory/Coworkers/Leads/Bob]], and ambiguous [[Sara]].\n"
	if gotAlpha != wantAlpha {
		t.Errorf("Alpha.md mismatch:\ngot:  %q\nwant: %q", gotAlpha, wantAlpha)
	}
}

func TestNoteBacklinks_ExcludesEventsAndCodeBlocks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bus := testkit.NewInMemoryEventBus()
	svc, err := refactor.NewService(bus)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	fs := testkit.NewInMemoryMindFS()
	mustWrite(t, fs, "People/Sara.md", "# Sara\n\nSelf mention [[People/Sara#Bio]] should not self-backlink.\n", ports.WriteScopeUser)
	mustWrite(t, fs, "Projects/Alpha.md", "# Alpha\n\n  Owner is [[People/Sara|Sara Chen]] for Q4.  \n`[[People/Sara]]`\n```\n[[People/Sara]]\n```\nFollow up with [Sara](../People/Sara.md).\n", ports.WriteScopeUser)
	mustWrite(t, fs, "Notes/Overview.md", "Unambiguous short link to [[Sara]] here.\n", ports.WriteScopeUser)
	mustWrite(t, fs, "events/2026-11-28T10-00-00.md", "---\nlinks: [\"[[People/Sara]]\"]\n---\nMet with [[People/Sara]].\n", ports.WriteScopeEventEngine)

	got, err := svc.NoteBacklinks(ctx, fs, "People/Sara.md")
	if err != nil {
		t.Fatalf("NoteBacklinks failed: %v", err)
	}

	want := []refactor.Backlink{
		{
			SourcePath: "Notes/Overview.md",
			LineNumber: 1,
			Snippet:    "Unambiguous short link to [[Sara]] here.",
		},
		{
			SourcePath: "Projects/Alpha.md",
			LineNumber: 3,
			Snippet:    "Owner is [[People/Sara|Sara Chen]] for Q4.",
		},
		{
			SourcePath: "Projects/Alpha.md",
			LineNumber: 8,
			Snippet:    "Follow up with [Sara](../People/Sara.md).",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("NoteBacklinks mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestRemoveIncomingLinks_CleansWikiAndMarkdownLinksSkipsCode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bus := testkit.NewInMemoryEventBus()
	svc, err := refactor.NewService(bus)
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}

	fs := testkit.NewInMemoryMindFS()
	mustWrite(t, fs, "People/Sara.md", "# Sara\n", ports.WriteScopeUser)
	mustWrite(t, fs, "Projects/Alpha.md", "# Alpha\n\nOwner is [[People/Sara|Sara Chen]] and [[Sara]].\n`[[People/Sara]]`\n```\n[[People/Sara]]\n```\nSee [Sara](../People/Sara.md).\n", ports.WriteScopeUser)
	mustWrite(t, fs, "events/2026-11-28T10-00-00.md", "---\nlinks: [\"[[People/Sara]]\"]\n---\nMet with [[People/Sara]].\n", ports.WriteScopeEventEngine)

	rewritten, err := svc.RemoveIncomingLinks(ctx, fs, "People/Sara.md")
	if err != nil {
		t.Fatalf("RemoveIncomingLinks failed: %v", err)
	}
	if len(rewritten) != 2 {
		t.Fatalf("expected 2 rewritten files, got %v", rewritten)
	}
	alpha := mustRead(t, fs, "Projects/Alpha.md")
	wantAlpha := "# Alpha\n\nOwner is Sara Chen and Sara.\n`[[People/Sara]]`\n```\n[[People/Sara]]\n```\nSee Sara.\n"
	if alpha != wantAlpha {
		t.Fatalf("Projects/Alpha.md mismatch:\ngot:\n%s\nwant:\n%s", alpha, wantAlpha)
	}
	ev := mustRead(t, fs, "events/2026-11-28T10-00-00.md")
	if strings.Contains(ev, "[[People/Sara]]") {
		t.Fatalf("expected links to People/Sara removed from event, got:\n%s", ev)
	}
}

func TestService_RemoveIncomingLinksBatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()
	svc, err := refactor.NewService(bus)
	if err != nil {
		t.Fatal(err)
	}

	mustWrite(t, fs, "Archive/OldA.md", "# OldA\n", ports.WriteScopeUser)
	mustWrite(t, fs, "Archive/OldB.md", "# OldB\n", ports.WriteScopeUser)
	mustWrite(t, fs, "Notes/Hub.md", "# Hub\nSee [[Archive/OldA]] and [[Archive/OldB|Bob]].\n", ports.WriteScopeUser)
	mustWrite(t, fs, "Notes/Unrelated.md", "# Unrelated\nPlain text without brackets.\n", ports.WriteScopeUser)

	_ = fs.Remove(ctx, "Archive/OldA.md", ports.WriteScopeUser)
	_ = fs.Remove(ctx, "Archive/OldB.md", ports.WriteScopeUser)

	rewritten, err := svc.RemoveIncomingLinksBatch(ctx, fs, []string{"Archive/OldA.md", "Archive/OldB.md"})
	if err != nil {
		t.Fatalf("RemoveIncomingLinksBatch failed: %v", err)
	}
	if len(rewritten) != 1 || rewritten[0] != "Notes/Hub.md" {
		t.Fatalf("expected [Notes/Hub.md], got %v", rewritten)
	}
	hub := mustRead(t, fs, "Notes/Hub.md")
	if strings.Contains(hub, "[[") {
		t.Fatalf("expected all links to removed targets stripped, got:\n%s", hub)
	}
}

func TestMergeNotes_MergesBodyRewritesLinksAndDeletesSource(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()
	svc, err := refactor.NewService(bus)
	if err != nil {
		t.Fatal(err)
	}

	mustWrite(t, fs, "brad.md", "# brad\n\nMet Brad at conference.\n", ports.WriteScopeUser)
	mustWrite(t, fs, "people/brad.md", "# Brad\n\nEngineer at Acme.\n", ports.WriteScopeUser)
	mustWrite(t, fs, "events/2026-12-16T09-00-00.md", "---\ntype: event\nid: e1\ncreated_at: 2026-12-16T09:00:00Z\n---\n# Sync\n\nTalked to [[brad]].\n", ports.WriteScopeEventEngine)

	moved, err := svc.MergeNotes(ctx, fs, "brad.md", "people/brad.md")
	if err != nil {
		t.Fatalf("MergeNotes: %v", err)
	}
	if moved.OldPath != "brad.md" || moved.NewPath != "people/brad.md" {
		t.Fatalf("unexpected MovedEvent: %+v", moved)
	}
	if _, err := fs.ReadFile(ctx, "brad.md"); err == nil {
		t.Fatal("expected brad.md to be deleted after merge")
	}
	merged := mustRead(t, fs, "people/brad.md")
	if !strings.Contains(merged, "Engineer at Acme.") || !strings.Contains(merged, "Met Brad at conference.") {
		t.Fatalf("expected merged content from both files, got:\n%s", merged)
	}
	ev := mustRead(t, fs, "events/2026-12-16T09-00-00.md")
	if !strings.Contains(ev, "[[people/brad]]") || strings.Contains(ev, "[[brad]]") {
		t.Fatalf("expected incoming link rewritten to [[people/brad]], got:\n%s", ev)
	}
}

func TestRewriteLinkTarget_RewritesUnresolvedShortLinksAcrossMind(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()
	svc, err := refactor.NewService(bus)
	if err != nil {
		t.Fatal(err)
	}

	mustWrite(t, fs, "people/Keith.md", "# Keith\n", ports.WriteScopeUser)
	mustWrite(t, fs, "events/2026-12-16T09-00-00.md", "---\ntype: event\nid: e1\ncreated_at: 2026-12-16T09:00:00Z\n---\n# Standup\nSpoke with [[Keith]] and [[people/Keith]].\n", ports.WriteScopeEventEngine)

	ev, err := svc.RewriteLinkTarget(ctx, fs, "Keith.md", "people/Keith.md")
	if err != nil {
		t.Fatalf("RewriteLinkTarget: %v", err)
	}
	if ev.OldPath != "Keith.md" || ev.NewPath != "people/Keith.md" {
		t.Fatalf("unexpected MovedEvent: %+v", ev)
	}

	got := mustRead(t, fs, "events/2026-12-16T09-00-00.md")
	if strings.Contains(got, "[[Keith]]") {
		t.Fatalf("expected [[Keith]] to be rewritten, got:\n%s", got)
	}
	if strings.Count(got, "[[people/Keith]]") != 2 {
		t.Fatalf("expected two [[people/Keith]] links, got:\n%s", got)
	}
}

func mustWrite(t *testing.T, fs ports.MindFS, relPath, content string, scope ports.WriteScope) {
	t.Helper()
	if err := fs.WriteFileAtomic(context.Background(), relPath, []byte(content), scope); err != nil {
		t.Fatalf("WriteFileAtomic(%s): %v", relPath, err)
	}
}

func mustRead(t *testing.T, fs ports.MindFS, relPath string) string {
	t.Helper()
	b, err := fs.ReadFile(context.Background(), relPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", relPath, err)
	}
	return string(b)
}
