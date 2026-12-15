package events_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func newTestService(t *testing.T) (*events.Service, *testkit.FixedClock, *testkit.InMemoryEventBus, *testkit.InMemoryMindFS) {
	t.Helper()
	loc := time.FixedZone("MST", -7*3600)
	clk := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 0, 0, loc))
	bus := testkit.NewInMemoryEventBus()
	fs := testkit.NewInMemoryMindFSWithClock(clk)
	svc, err := events.NewService(clk, bus)
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	return svc, clk, bus, fs
}

func TestNewService_FailFastOnNilDeps(t *testing.T) {
	t.Parallel()
	clk := testkit.NewFixedClock(time.Now())
	bus := testkit.NewInMemoryEventBus()

	if _, err := events.NewService(nil, bus); !errors.Is(err, events.ErrNilClock) {
		t.Fatalf("expected ErrNilClock, got %v", err)
	}
	if _, err := events.NewService(clk, nil); !errors.Is(err, events.ErrNilEventBus) {
		t.Fatalf("expected ErrNilEventBus, got %v", err)
	}
}

func TestCreateEvent_GuardedNamingAndCollision(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, _, bus, fs := newTestService(t)

	if err := fs.WriteFileAtomic(ctx, "Projects/Project-Alpha.md", []byte("# Project Alpha\n\nNotes here.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	var created []events.EventRecord
	unsub := bus.Subscribe(events.TopicEventCreated, func(p any) {
		if rec, ok := p.(events.EventRecord); ok {
			created = append(created, rec)
		}
	})
	defer unsub()

	rec1, err := svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title: "Q4 Architecture Sync",
		Body:  "Discussed storage with [[Projects/Project-Alpha]].",
		Tags:  []string{"architecture", "q4-planning"},
	})
	if err != nil {
		t.Fatalf("CreateEvent 1 failed: %v", err)
	}
	if rec1.RelPath != "events/2026-11-28T14-30.md" {
		t.Fatalf("unexpected RelPath: %q", rec1.RelPath)
	}
	if !strings.HasPrefix(rec1.ID, "evt_") {
		t.Fatalf("expected evt_ prefix on ID, got %q", rec1.ID)
	}
	if !strings.Contains(rec1.RawMarkdown, "---\n# Q4 Architecture Sync\n") {
		t.Fatalf("expected header immediately after frontmatter without extra blank line, got:\n%s", rec1.RawMarkdown)
	}

	// Same-minute collision must advance by 1 minute instead of appending -<short-id>.
	rec2, err := svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title: "Follow-up Sync",
		Body:  "Second event in same second.",
	})
	if err != nil {
		t.Fatalf("CreateEvent 2 failed: %v", err)
	}
	if rec2.RelPath != "events/2026-11-28T14-31.md" {
		t.Fatalf("expected same-minute collision to advance by 1 minute to events/2026-11-28T14-31.md, got %q", rec2.RelPath)
	}
	if !rec2.OccurredAt.Equal(rec1.OccurredAt.Add(time.Minute)) {
		t.Fatalf("expected OccurredAt %v, got %v", rec1.OccurredAt.Add(time.Minute), rec2.OccurredAt)
	}
	if len(created) != 2 {
		t.Fatalf("expected 2 TopicEventCreated broadcasts, got %d", len(created))
	}

	// Verify Project-Alpha.md footer was updated automatically.
	noteBytes, err := fs.ReadFile(ctx, "Projects/Project-Alpha.md")
	if err != nil {
		t.Fatal(err)
	}
	noteStr := string(noteBytes)
	if !strings.Contains(noteStr, "---\n\n## Events") || !strings.Contains(noteStr, "[[events/2026-11-28T14-30|2026-11-28 14:30 — Q4 Architecture Sync]]") {
		t.Fatalf("expected Project-Alpha.md footer to contain --- separator and new event link, got:\n%s", noteStr)
	}
}

func TestCreateEvent_WithTemplateAndQuickCapture(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, _, _, fs := newTestService(t)

	tpl := "# {{title}}\nDate: {{date}} {{time}}\n- [ ] Action item\n"
	if err := fs.WriteFileAtomic(ctx, "templates/meeting.md", []byte(tpl), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	rec, err := svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title:        "Design Review",
		TemplateName: "meeting",
	})
	if err != nil {
		t.Fatalf("CreateEvent with template failed: %v", err)
	}
	if !strings.Contains(rec.RawMarkdown, "Date: 2026-11-28 14:30") {
		t.Fatalf("expected rendered template in RawMarkdown, got:\n%s", rec.RawMarkdown)
	}

	// QuickCapture
	qc, err := svc.QuickCaptureEvent(ctx, fs, "Call vendor about SLA [[Projects/Alpha]]", []string{"People/Sarah"})
	if err != nil {
		t.Fatalf("QuickCaptureEvent failed: %v", err)
	}
	if qc.Title != "Call vendor about SLA [[Projects/Alpha]]" {
		t.Fatalf("unexpected QuickCapture title: %q", qc.Title)
	}
	if !strings.Contains(qc.RawMarkdown, "[[People/Sarah]]") {
		t.Fatalf("expected linked note in QuickCapture frontmatter, got:\n%s", qc.RawMarkdown)
	}

	if _, err := svc.QuickCaptureEvent(ctx, fs, "   \n\t ", nil); !errors.Is(err, events.ErrEmptyQuickCapture) {
		t.Fatalf("expected ErrEmptyQuickCapture for blank input, got %v", err)
	}
}

func TestReconcileNoteFooter_SortingCodeFenceSafetyAndVerifyOnOpen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, _, _, fs := newTestService(t)

	loc := time.FixedZone("MST", -7*3600)
	t1 := time.Date(2026, 11, 25, 10, 0, 0, 0, loc)
	t2 := time.Date(2026, 11, 28, 14, 30, 0, 0, loc)
	t3 := time.Date(2026, 11, 29, 9, 15, 0, 0, loc)

	note := strings.Join([]string{
		"# Project Alpha",
		"",
		"Example fence:",
		"```markdown",
		"<!-- braindump:events:start -->",
		"fake inside code block",
		"<!-- braindump:events:end -->",
		"```",
		"",
		"<!-- braindump:events:start -->",
		"## Events",
		"",
		"- [[events/2026-11-25T10-00-00|2026-11-25 10:00 — Kickoff]]",
		"<!-- braindump:events:end -->",
		"",
	}, "\n")

	reconciled := svc.ReconcileNoteFooter(note, []events.LinkedEventRef{
		{RelPath: "events/2026-11-25T10-00-00.md", OccurredAt: t1, Title: "Kickoff"},
		{RelPath: "events/2026-11-29T09-15-00.md", OccurredAt: t3, Title: "Retro"},
		{RelPath: "events/2026-11-28T14-30-00.md", OccurredAt: t2, Title: "Arch Sync"},
	})

	// Code block must be untouched.
	if !strings.Contains(reconciled, "fake inside code block") {
		t.Fatalf("fenced code block marker was corrupted:\n%s", reconciled)
	}
	// A subsequent heading placed after ## Events must be preserved on reconciliation.
	withFollowingSection := reconciled + "\n## Appendix\n\nKeep this section.\n"
	reconciledWithAppendix := svc.ReconcileNoteFooter(withFollowingSection, []events.LinkedEventRef{
		{RelPath: "events/2026-11-29T09-15-00.md", OccurredAt: t3, Title: "Retro"},
	})
	if !strings.Contains(reconciledWithAppendix, "## Appendix\n\nKeep this section.") {
		t.Fatalf("expected ## Appendix after ## Events to be preserved, got:\n%s", reconciledWithAppendix)
	}
	// Real footer must be sorted newest at top: t3, t2, t1, without XML comment markers outside code blocks.
	afterFence := reconciled[strings.LastIndex(reconciled, "```"):]
	if strings.Contains(afterFence, events.FooterStartMarker) || strings.Contains(afterFence, events.FooterEndMarker) {
		t.Fatalf("expected no XML footer markers, got:\n%s", reconciled)
	}
	idx3 := strings.Index(reconciled, "2026-11-29 09:15 — Retro")
	idx2 := strings.Index(reconciled, "2026-11-28 14:30 — Arch Sync")
	idx1 := strings.Index(reconciled, "2026-11-25 10:00 — Kickoff")
	if !(idx3 > 0 && idx3 < idx2 && idx2 < idx1) {
		t.Fatalf("expected newest-first order (t3 < t2 < t1), got:\n%s", reconciled)
	}

	// VerifyOnOpen repairs stale note on disk and is idempotent on second call.
	if err := fs.WriteFileAtomic(ctx, "Projects/Alpha.md", []byte(note), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	res1, err := svc.VerifyOnOpen(ctx, fs, "Projects/Alpha.md", []events.LinkedEventRef{
		{RelPath: "events/2026-11-25T10-00-00.md", OccurredAt: t1, Title: "Kickoff"},
		{RelPath: "events/2026-11-28T14-30-00.md", OccurredAt: t2, Title: "Arch Sync"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res1.Repaired {
		t.Fatalf("expected Repaired=true on stale footer")
	}
	res2, err := svc.VerifyOnOpen(ctx, fs, "Projects/Alpha.md", []events.LinkedEventRef{
		{RelPath: "events/2026-11-25T10-00-00.md", OccurredAt: t1, Title: "Kickoff"},
		{RelPath: "events/2026-11-28T14-30-00.md", OccurredAt: t2, Title: "Arch Sync"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Repaired {
		t.Fatalf("expected Repaired=false when already reconciled")
	}
}

func TestStreamEventBufferDelta_LiveKeystrokePreview(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, _, bus, _ := newTestService(t)

	var mu sync.Mutex
	var previews []events.LivePreviewPayload
	unsub := bus.Subscribe(events.TopicEventLivePreview, func(p any) {
		mu.Lock()
		defer mu.Unlock()
		if payload, ok := p.(events.LivePreviewPayload); ok {
			previews = append(previews, payload)
		}
	})
	defer unsub()

	raw := `---
type: event
id: evt_123
created_at: 2026-11-28T14:30:00-07:00
title: Live Sync
links:
  - "[[People/Sarah-Chen]]"
---

Working on [[Projects/Project-Alpha|Alpha]] and ` + "`[[Ignored/InlineCode]]`" + `.
` + "```" + `
[[Ignored/CodeFence]]
` + "```" + `
`
	emitted, err := svc.StreamEventBufferDelta(ctx, "events/2026-11-28T14-30-00.md", raw)
	if err != nil {
		t.Fatalf("StreamEventBufferDelta failed: %v", err)
	}
	if len(emitted) != 2 {
		t.Fatalf("expected 2 live preview targets, got %d: %+v", len(emitted), emitted)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(previews) != 2 {
		t.Fatalf("expected 2 bus deliveries, got %d", len(previews))
	}
	if previews[0].TargetNote != "People/Sarah-Chen.md" || previews[1].TargetNote != "Projects/Project-Alpha.md" {
		t.Fatalf("unexpected targets: %+v", previews)
	}
	if !strings.Contains(previews[0].FormattedLine, "2026-11-28 14:30 — Live Sync") {
		t.Fatalf("unexpected formatted line: %q", previews[0].FormattedLine)
	}
}

func TestRescheduleEvent_UpdatesFrontmatterAudioLinksAndFooters(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, _, bus, fs := newTestService(t)

	loc := time.FixedZone("MST", -7*3600)
	oldTS := "2026-11-28T14-30-00"
	oldEventPath := "events/" + oldTS + ".md"
	oldAudioPath := "assets/audio/" + oldTS + ".opus"

	eventMD := `---
type: event
id: evt_resched1
created_at: 2026-11-28T14:30:00-07:00
title: Q4 Architecture Sync
links:
  - "[[Projects/Project-Alpha]]"
audio: "[[assets/audio/2026-11-28T14-30-00.opus]]"
---

# Q4 Architecture Sync

Notes for [[Projects/Project-Alpha]].
`
	otherEventMD := `---
type: event
id: evt_other
created_at: 2026-11-28T16:00:00-07:00
title: Follow-up
---

See [[events/2026-11-28T14-30-00|Q4 Architecture Sync]].
`
	noteMD := `# Project Alpha

## Events

- [[events/2026-11-28T16-00-00|2026-11-28 16:00 — Follow-up]]
- [[events/2026-11-28T14-30-00|2026-11-28 14:30 — Q4 Architecture Sync]]
`
	if err := fs.WriteFileAtomic(ctx, oldEventPath, []byte(eventMD), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "events/2026-11-28T16-00-00.md", []byte(otherEventMD), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, oldAudioPath, []byte("opus-bytes"), ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "Projects/Project-Alpha.md", []byte(noteMD), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	var busEvents []events.RescheduleResult
	unsub := bus.Subscribe(events.TopicEventRescheduled, func(p any) {
		if r, ok := p.(events.RescheduleResult); ok {
			busEvents = append(busEvents, r)
		}
	})
	defer unsub()

	newTime := time.Date(2026, 11, 29, 9, 0, 0, 0, loc)
	res, err := svc.RescheduleEvent(ctx, fs, oldEventPath, newTime)
	if err != nil {
		t.Fatalf("RescheduleEvent failed: %v", err)
	}
	if res.NewPath != "events/2026-11-29T09-00.md" {
		t.Fatalf("unexpected NewPath: %q", res.NewPath)
	}
	if res.NewAudioPath != "assets/audio/2026-11-29T09-00.opus" {
		t.Fatalf("unexpected NewAudioPath: %q", res.NewAudioPath)
	}
	if len(busEvents) != 1 {
		t.Fatalf("expected 1 TopicEventRescheduled event, got %d", len(busEvents))
	}

	// Old event and audio should be gone.
	if _, err := fs.ReadFile(ctx, oldEventPath); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected old event to be removed, got %v", err)
	}
	if _, err := fs.ReadFile(ctx, oldAudioPath); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected old audio to be removed, got %v", err)
	}

	// New event should preserve immutable created_at and update audio frontmatter.
	newEventBytes, err := fs.ReadFile(ctx, res.NewPath)
	if err != nil {
		t.Fatal(err)
	}
	newEventStr := string(newEventBytes)
	if !strings.Contains(newEventStr, "created_at: 2026-11-28T14:30:00-07:00") {
		t.Fatalf("expected immutable created_at to be preserved:\n%s", newEventStr)
	}
	if !strings.Contains(newEventStr, "[[assets/audio/2026-11-29T09-00.opus]]") {
		t.Fatalf("audio frontmatter not updated:\n%s", newEventStr)
	}

	// Other event link should be rewritten.
	otherBytes, err := fs.ReadFile(ctx, "events/2026-11-28T16-00-00.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(otherBytes), "[[events/2026-11-29T09-00|Q4 Architecture Sync]]") {
		t.Fatalf("other event link not rewritten:\n%s", string(otherBytes))
	}

	// Note footer should be rewritten AND re-sorted so 2026-11-29 is now ABOVE 2026-11-28.
	noteBytes, err := fs.ReadFile(ctx, "Projects/Project-Alpha.md")
	if err != nil {
		t.Fatal(err)
	}
	noteStr := string(noteBytes)
	idxNew := strings.Index(noteStr, "2026-11-29 09:00 — Q4 Architecture Sync")
	idxOld := strings.Index(noteStr, "2026-11-28 16:00 — Follow-up")
	if !(idxNew > 0 && idxNew < idxOld) {
		t.Fatalf("expected rescheduled event to sort to top of Note footer, got:\n%s", noteStr)
	}
}

func TestCompileDailyNote_ChronologicalOldestToNewest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, _, _, fs := newTestService(t)

	loc := time.FixedZone("MST", -7*3600)
	_, err := svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title:      "Afternoon Sync",
		Body:       "Afternoon body",
		OccurredAt: time.Date(2026, 11, 28, 15, 0, 0, 0, loc),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title:      "Morning Standup",
		Body:       "Morning body",
		OccurredAt: time.Date(2026, 11, 28, 9, 0, 0, 0, loc),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title:      "Next Day",
		Body:       "Different date",
		OccurredAt: time.Date(2026, 11, 29, 9, 0, 0, 0, loc),
	})
	if err != nil {
		t.Fatal(err)
	}

	daily, err := svc.CompileDailyNote(ctx, fs, "2026-11-28")
	if err != nil {
		t.Fatalf("CompileDailyNote failed: %v", err)
	}
	if daily.URI != "daily://2026-11-28" || !daily.ReadOnly {
		t.Fatalf("unexpected DailyNote header: %+v", daily)
	}
	if len(daily.Cards) != 2 {
		t.Fatalf("expected 2 cards for 2026-11-28, got %d", len(daily.Cards))
	}
	if daily.Cards[0].Title != "Morning Standup" || daily.Cards[1].Title != "Afternoon Sync" {
		t.Fatalf("expected oldest-to-newest order, got %q then %q", daily.Cards[0].Title, daily.Cards[1].Title)
	}
	if !strings.Contains(daily.Cards[0].Body, "Morning body") {
		t.Fatalf("unexpected card body: %q", daily.Cards[0].Body)
	}

	if _, err := svc.CompileDailyNote(ctx, fs, "not-a-date"); !errors.Is(err, events.ErrInvalidDate) {
		t.Fatalf("expected ErrInvalidDate, got %v", err)
	}
}

func TestCreateEvent_SanitizesYAMLNewlineInjectionAndUTF8QuickCapture(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	svc, err := events.NewService(clk, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	fs := testkit.NewInMemoryMindFSWithClock(clk)
	_ = fs.WriteFileAtomic(ctx, "Projects/Alpha.md", []byte("# Alpha\n"), ports.WriteScopeUser)

	// Title containing newlines and closing frontmatter delimiter must not break YAML or inject keys.
	rec, err := svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title: "Sync\n---\ninjected: evil\n<!-- braindump:events:end -->]]",
		Links: []string{"[[Projects/Alpha]]", "[[templates/Meeting]]"},
		Body:  "Body",
	})
	if err != nil {
		t.Fatalf("CreateEvent failed: %v", err)
	}
	if strings.Contains(rec.RawMarkdown, "\ninjected: evil\n") {
		t.Fatalf("YAML frontmatter injection succeeded:\n%s", rec.RawMarkdown)
	}

	// QuickCapture with multi-byte UTF-8 emojis > 80 bytes must truncate cleanly on rune boundaries.
	emojiText := strings.Repeat("🧠", 90)
	qRec, err := svc.QuickCaptureEvent(ctx, fs, emojiText, nil)
	if err != nil {
		t.Fatalf("QuickCaptureEvent failed: %v", err)
	}
	if len([]rune(qRec.Title)) != 80 {
		t.Fatalf("expected 80 runes in QuickCapture title, got %d", len([]rune(qRec.Title)))
	}

	// Single-line QuickCapture must not duplicate the subject below # Heading.
	singleRec, err := svc.QuickCaptureEvent(ctx, fs, "Weekly Security Sync", nil)
	if err != nil {
		t.Fatalf("QuickCaptureEvent single line failed: %v", err)
	}
	if strings.Count(singleRec.RawMarkdown, "Weekly Security Sync") != 1 {
		t.Fatalf("expected subject once in RawMarkdown, got:\n%s", singleRec.RawMarkdown)
	}
}

func TestEventFormat_HeadingSubjectBodyLinksAndFilenameTimestamp(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()
	now := time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC)
	svc, err := events.NewService(testkit.NewFixedClock(now), bus)
	if err != nil {
		t.Fatal(err)
	}

	rec, err := svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title: "Security Review",
		Links: []string{"Security", "Architecture", "IT"},
		Body:  "Reviewed threat model.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rec.RawMarkdown, "\ntitle:") {
		t.Fatalf("expected no YAML title property, got:\n%s", rec.RawMarkdown)
	}
	if !strings.Contains(rec.RawMarkdown, "# Security Review\n") {
		t.Fatalf("expected # Security Review heading in body, got:\n%s", rec.RawMarkdown)
	}
	if !strings.Contains(rec.RawMarkdown, "[[Security]] [[Architecture]] [[IT]]") {
		t.Fatalf("expected inline body WikiLinks below heading, got:\n%s", rec.RawMarkdown)
	}

	// Writing an event whose filename was rescheduled must use the filename timestamp in DailyNote, not created_at.
	rescheduledPath := "events/2026-12-01T10-15-00.md"
	if err := fs.WriteFileAtomic(ctx, rescheduledPath, []byte("---\ntype: event\nid: evt_1\ncreated_at: 2026-11-28T14:30:00Z\n---\n\n# Security Review\n[[Security]]\n"), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}
	daily, err := svc.CompileDailyNote(ctx, fs, "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(daily.Cards) != 1 {
		t.Fatalf("expected 1 card on 2026-12-01, got %d", len(daily.Cards))
	}
	if daily.Cards[0].Title != "Security Review" {
		t.Fatalf("expected Title from # heading, got %q", daily.Cards[0].Title)
	}
	if daily.Cards[0].TimeLabel != "10:15" {
		t.Fatalf("expected filename time 10:15, got %q", daily.Cards[0].TimeLabel)
	}
}

func TestRescheduleEvent_RejectsTimestampConflict(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()
	now := time.Date(2026, 11, 29, 16, 0, 0, 0, time.UTC)
	svc, err := events.NewService(testkit.NewFixedClock(now), bus)
	if err != nil {
		t.Fatal(err)
	}

	// Existing event at 16:00:00
	_, err = svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title: "Existing",
		Body:  "First",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Second event at 16:05:00
	ev2, err := svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title:      "Move Me",
		OccurredAt: time.Date(2026, 11, 29, 16, 5, 0, 0, time.UTC),
		Body:       "Second",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Rescheduling ev2 to 16:00:00 must fail with ErrEventTimestampConflict instead of creating a duplicate.
	_, err = svc.RescheduleEvent(ctx, fs, ev2.RelPath, now)
	if !errors.Is(err, events.ErrEventTimestampConflict) {
		t.Fatalf("expected ErrEventTimestampConflict, got %v", err)
	}
}

func TestReconcileEventEdits_UpdatesTitleAndLinksInNoteFooters(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	svc, err := events.NewService(testkit.NewFixedClock(now), bus)
	if err != nil {
		t.Fatal(err)
	}

	if err := fs.WriteFileAtomic(ctx, "notes/alpha.md", []byte("# Alpha\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "notes/beta.md", []byte("# Beta\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	ev, err := svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title: "New Event",
		Links: []string{"notes/alpha"},
		Body:  "Initial notes [[notes/alpha]]",
	})
	if err != nil {
		t.Fatal(err)
	}

	updatedRaw := strings.Replace(ev.RawMarkdown, "# New Event", "# Architecture Sync", 1)
	updatedRaw = strings.Replace(updatedRaw, "[[notes/alpha]]", "[[notes/beta]] and [[notes/unresolved]]", 1)
	if err := fs.WriteFileAtomic(ctx, ev.RelPath, []byte(updatedRaw), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ReconcileEventEdits(ctx, fs, ev.RelPath, ev.RawMarkdown, updatedRaw, nil); err != nil {
		t.Fatalf("ReconcileEventEdits failed: %v", err)
	}

	evLink := strings.TrimSuffix(ev.RelPath, ".md")
	alphaBytes, err := fs.ReadFile(ctx, "notes/alpha.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(alphaBytes), evLink) {
		t.Fatalf("expected event removed from notes/alpha.md footer, got:\n%s", string(alphaBytes))
	}

	betaBytes, err := fs.ReadFile(ctx, "notes/beta.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(betaBytes), "Architecture Sync") || !strings.Contains(string(betaBytes), evLink) {
		t.Fatalf("expected updated event title in notes/beta.md footer, got:\n%s", string(betaBytes))
	}

	if _, err := fs.ReadFile(ctx, "notes/unresolved.md"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected unresolved wikilink not to auto-create note, got err=%v", err)
	}
}

func TestDeleteEvent_RemovesFileAndUpdatesNoteFootersAndLinks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	svc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}

	if err := fs.WriteFileAtomic(ctx, "notes/alpha.md", []byte("# Alpha\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	ev, err := svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title:      "Kickoff",
		OccurredAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		Links:      []string{"notes/alpha.md"},
		Body:       "Notes",
	})
	if err != nil {
		t.Fatal(err)
	}
	evLink := strings.TrimSuffix(ev.RelPath, ".md")
	if err := fs.WriteFileAtomic(ctx, "notes/other.md", []byte("See [["+evLink+"|Kickoff]].\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	modified, err := svc.DeleteEvent(ctx, fs, ev.RelPath)
	if err != nil {
		t.Fatalf("DeleteEvent failed: %v", err)
	}
	if len(modified) != 2 {
		t.Fatalf("expected 2 modified files, got %v", modified)
	}
	if _, err := fs.ReadFile(ctx, ev.RelPath); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected event deleted, got err=%v", err)
	}
	alphaRaw, err := fs.ReadFile(ctx, "notes/alpha.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(alphaRaw), evLink) || strings.Contains(string(alphaRaw), "<!-- braindump:events:start -->") {
		t.Fatalf("expected event footer removed from notes/alpha.md, got:\n%s", string(alphaRaw))
	}
	otherRaw, err := fs.ReadFile(ctx, "notes/other.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(otherRaw), "[[") {
		t.Fatalf("expected wikilink removed from notes/other.md, got:\n%s", string(otherRaw))
	}
}

type fakeEventIndexQuerier struct {
	eventsByDate  map[string][]index.EventRecord
	incomingLinks map[string][]index.LinkRecord
	listCalls     int
	linkCalls     int
}

func (f *fakeEventIndexQuerier) ListEventsByDate(_ context.Context, dateISO string) ([]index.EventRecord, error) {
	f.listCalls++
	return f.eventsByDate[dateISO], nil
}

func (f *fakeEventIndexQuerier) GetIncomingLinks(_ context.Context, targetPath string) ([]index.LinkRecord, error) {
	f.linkCalls++
	return f.incomingLinks[targetPath], nil
}

type trackingMindFS struct {
	ports.MindFS
	readPaths []string
	listCalls int
}

func (t *trackingMindFS) ReadFile(ctx context.Context, relPath string) ([]byte, error) {
	t.readPaths = append(t.readPaths, relPath)
	return t.MindFS.ReadFile(ctx, relPath)
}

func (t *trackingMindFS) ListFiles(ctx context.Context) ([]ports.FileEntry, error) {
	t.listCalls++
	return t.MindFS.ListFiles(ctx)
}

func TestService_UsesSQLiteIndexQuerierForDailyNoteAndDelete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, _, _, baseFS := newTestService(t)

	ev1 := "events/2026-12-01T09-00.md"
	ev2 := "events/2026-12-02T09-00.md"
	if err := baseFS.WriteFileAtomic(ctx, ev1, []byte("---\ntype: event\nid: evt_1\ncreated_at: 2026-12-01T09:00:00Z\n---\n# Day 1\nBody 1\n"), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}
	if err := baseFS.WriteFileAtomic(ctx, ev2, []byte("---\ntype: event\nid: evt_2\ncreated_at: 2026-12-02T09:00:00Z\n---\n# Day 2\nBody 2\n"), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}
	if err := baseFS.WriteFileAtomic(ctx, "notes/unrelated.md", []byte("# Unrelated\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := baseFS.WriteFileAtomic(ctx, "notes/linked.md", []byte("See [[events/2026-12-01T09-00|Day 1]].\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	tfs := &trackingMindFS{MindFS: baseFS}
	querier := &fakeEventIndexQuerier{
		eventsByDate: map[string][]index.EventRecord{
			"2026-12-01": {{Path: ev1, EventID: "evt_1", Title: "Day 1", EventDate: "2026-12-01"}},
		},
		incomingLinks: map[string][]index.LinkRecord{
			ev1: {{SourcePath: "notes/linked.md", TargetPath: ev1}},
		},
	}
	svc.SetIndexQuerier(querier)

	dn, err := svc.CompileDailyNote(ctx, tfs, "2026-12-01")
	if err != nil {
		t.Fatalf("CompileDailyNote: %v", err)
	}
	if querier.listCalls != 1 {
		t.Fatalf("expected ListEventsByDate called once, got %d", querier.listCalls)
	}
	if tfs.listCalls != 0 {
		t.Fatalf("expected 0 ListFiles calls in CompileDailyNote, got %d", tfs.listCalls)
	}
	if len(dn.Cards) != 1 || dn.Cards[0].EventPath != ev1 {
		t.Fatalf("unexpected DailyNote cards: %+v", dn.Cards)
	}

	tfs.readPaths = nil
	modified, err := svc.DeleteEvent(ctx, tfs, ev1)
	if err != nil {
		t.Fatalf("DeleteEvent: %v", err)
	}
	if querier.linkCalls != 1 {
		t.Fatalf("expected GetIncomingLinks called once, got %d", querier.linkCalls)
	}
	if len(modified) != 1 || modified[0] != "notes/linked.md" {
		t.Fatalf("unexpected modified files: %v", modified)
	}
	for _, p := range tfs.readPaths {
		if p == "notes/unrelated.md" {
			t.Fatalf("DeleteEvent should not have read unrelated note %s", p)
		}
	}
}

func TestCreateEvent_PersistsCategoryAndPropagatesToDailyNote(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, _, _, fs := newTestService(t)

	rec, err := svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title:      "Doctor Checkup",
		Category:   "doctor-medical",
		OccurredAt: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC),
		Body:       "Annual physical",
	})
	if err != nil {
		t.Fatalf("CreateEvent failed: %v", err)
	}
	if rec.Category != "doctor-medical" {
		t.Fatalf("expected Category 'doctor-medical', got %q", rec.Category)
	}
	if !strings.Contains(rec.RawMarkdown, "category: doctor-medical") {
		t.Fatalf("expected frontmatter category in RawMarkdown, got:\n%s", rec.RawMarkdown)
	}

	dn, err := svc.CompileDailyNote(ctx, fs, "2026-12-09")
	if err != nil {
		t.Fatalf("CompileDailyNote failed: %v", err)
	}
	if len(dn.Cards) != 1 || dn.Cards[0].Category != "doctor-medical" {
		t.Fatalf("expected DailyNoteCard Category 'doctor-medical', got %+v", dn.Cards)
	}
}
