package todos_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/todos"
)

func fixedClock() *testkit.FixedClock {
	return testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 15, 0, 0, time.UTC))
}

func TestNewService_FailFast(t *testing.T) {
	t.Parallel()
	fs := testkit.NewInMemoryMindFS()
	clk := fixedClock()
	bus := testkit.NewInMemoryEventBus()

	if _, err := todos.NewService(nil, clk, bus); err == nil {
		t.Fatal("expected error for nil mindFS")
	}
	if _, err := todos.NewService(fs, nil, bus); err == nil {
		t.Fatal("expected error for nil clock")
	}
	if _, err := todos.NewService(fs, clk, nil); err == nil {
		t.Fatal("expected error for nil event bus")
	}
}

func TestParseDocument_NotesAndEventsSkipFencesAndInlineCode(t *testing.T) {
	t.Parallel()
	raw := []byte(`---
title: Security Review
tags: [security]
---
# Security Review

- [ ] Finalize key derivation ` + "`[category:: Ghost]`" + ` [category:: Security] [due:: 2026-12-05] [priority:: High] [owner:: Sara]
> - [x] Verify [[AuthSpec]] rollout [category:: Engineering] [completed:: 2026-11-28]

` + "```markdown\n- [ ] Fake fenced backtick todo [category:: Ghost]\n```" + `

~~~text
- [ ] Fake fenced tilde todo [category:: Ghost]
~~~
`)

	got, err := todos.ParseDocument("notes/security.md", raw)
	if err != nil {
		t.Fatalf("ParseDocument failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2: %+v", len(got), got)
	}

	t0 := got[0]
	if t0.SourcePath != "notes/security.md" || t0.SourceKind != todos.SourceKindNote {
		t.Errorf("unexpected source info: %+v", t0)
	}
	if t0.Completed || t0.LineNumber != 7 {
		t.Errorf("unexpected completed/lineNumber: %+v", t0)
	}
	if t0.Category != "Security" || t0.DueDate != "2026-12-05" || t0.Priority != "High" {
		t.Errorf("unexpected extracted fields: %+v", t0)
	}
	if t0.Properties["owner"] != "Sara" {
		t.Errorf("owner = %q, want Sara", t0.Properties["owner"])
	}
	if t0.Body != "Finalize key derivation `[category:: Ghost]`" {
		t.Errorf("Body = %q", t0.Body)
	}
	if t0.TodoID == "" || t0.LineFingerprint == "" {
		t.Errorf("missing TodoID or LineFingerprint: %+v", t0)
	}

	t1 := got[1]
	if !t1.Completed || t1.LineNumber != 8 || t1.CompletedDate != "2026-11-28" {
		t.Errorf("unexpected t1: %+v", t1)
	}
	if t1.Body != "Verify [[AuthSpec]] rollout" {
		t.Errorf("t1.Body = %q", t1.Body)
	}

	evTodos, err := todos.ParseDocument("events/2026-11-29T10-00-00.md", []byte("- [ ] Follow up [category:: Ops]\n"))
	if err != nil {
		t.Fatalf("ParseDocument event failed: %v", err)
	}
	if len(evTodos) != 1 || evTodos[0].SourceKind != todos.SourceKindEvent {
		t.Fatalf("expected event sourceKind, got %+v", evTodos)
	}
}

func TestToggleTodo_BiDirectionalAndEventBus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := fixedClock()
	bus := testkit.NewInMemoryEventBus()

	notePath := "notes/roadmap.md"
	initial := "# Roadmap\n\n- [ ] Ship todo engine [category:: Core] [due:: 2026-12-01]\n"
	if err := fs.WriteFileAtomic(ctx, notePath, []byte(initial), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	svc, err := todos.NewService(fs, clk, bus)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var events []todos.TodoUpdatedEvent
	unsub := bus.Subscribe(todos.TopicTodoUpdated, func(payload any) {
		mu.Lock()
		defer mu.Unlock()
		if ev, ok := payload.(todos.TodoUpdatedEvent); ok {
			events = append(events, ev)
		}
	})
	defer unsub()

	parsed, err := todos.ParseDocument(notePath, []byte(initial))
	if err != nil || len(parsed) != 1 {
		t.Fatalf("ParseDocument: %v, len=%d", err, len(parsed))
	}

	// Check off todo
	updated, err := svc.ToggleTodo(ctx, todos.ToggleRequest{
		SourcePath:      notePath,
		TodoID:          parsed[0].TodoID,
		LineNumber:      parsed[0].LineNumber,
		LineFingerprint: parsed[0].LineFingerprint,
		Completed:       true,
	})
	if err != nil {
		t.Fatalf("ToggleTodo(true) failed: %v", err)
	}
	if !updated.Completed || updated.CompletedDate != "2026-11-29" {
		t.Fatalf("expected completed on 2026-11-29, got %+v", updated)
	}

	rawAfterCheck, _ := fs.ReadFile(ctx, notePath)
	wantChecked := "# Roadmap\n\n- [x] Ship todo engine [category:: Core] [due:: 2026-12-01] [completed:: 2026-11-29]\n"
	if string(rawAfterCheck) != wantChecked {
		t.Fatalf("file after check:\ngot:  %q\nwant: %q", string(rawAfterCheck), wantChecked)
	}

	// Uncheck todo
	unchecked, err := svc.ToggleTodo(ctx, todos.ToggleRequest{
		SourcePath:      notePath,
		TodoID:          updated.TodoID,
		LineNumber:      updated.LineNumber,
		LineFingerprint: updated.LineFingerprint,
		Completed:       false,
	})
	if err != nil {
		t.Fatalf("ToggleTodo(false) failed: %v", err)
	}
	if unchecked.Completed || unchecked.CompletedDate != "" {
		t.Fatalf("expected unchecked without completedDate, got %+v", unchecked)
	}
	rawAfterUncheck, _ := fs.ReadFile(ctx, notePath)
	if string(rawAfterUncheck) != initial {
		t.Fatalf("file after uncheck:\ngot:  %q\nwant: %q", string(rawAfterUncheck), initial)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 || !events[0].Completed || events[1].Completed {
		t.Fatalf("unexpected WindowEventBus events: %+v", events)
	}
}

func TestToggleTodo_EventFileUsesEventEngineScope(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := fixedClock()
	bus := testkit.NewInMemoryEventBus()

	evPath := "events/2026-11-29T09-00-00.md"
	initial := "---\nevent_id: evt_1\n---\n- [ ] Send summary [category:: Meeting]\n"
	if err := fs.WriteFileAtomic(ctx, evPath, []byte(initial), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}

	svc, _ := todos.NewService(fs, clk, bus)
	parsed, _ := todos.ParseDocument(evPath, []byte(initial))

	updated, err := svc.ToggleTodo(ctx, todos.ToggleRequest{
		SourcePath:      evPath,
		TodoID:          parsed[0].TodoID,
		LineNumber:      parsed[0].LineNumber,
		LineFingerprint: parsed[0].LineFingerprint,
		Completed:       true,
	})
	if err != nil {
		t.Fatalf("ToggleTodo on event failed: %v", err)
	}
	if !updated.Completed || updated.SourceKind != todos.SourceKindEvent {
		t.Fatalf("unexpected updated event todo: %+v", updated)
	}
}

func TestToggleTodo_ShiftedLineAndConflictGuards(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := fixedClock()
	bus := testkit.NewInMemoryEventBus()
	svc, _ := todos.NewService(fs, clk, bus)

	notePath := "notes/shift.md"
	v1 := "- [ ] Unique task [category:: Ops]\n"
	if err := fs.WriteFileAtomic(ctx, notePath, []byte(v1), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	parsedV1, _ := todos.ParseDocument(notePath, []byte(v1))

	// Lines inserted above the todo
	v2 := "# Added header\n\nParagraph\n\n- [ ] Unique task [category:: Ops]\n"
	if err := fs.WriteFileAtomic(ctx, notePath, []byte(v2), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	updated, err := svc.ToggleTodo(ctx, todos.ToggleRequest{
		SourcePath:      notePath,
		TodoID:          parsedV1[0].TodoID,
		LineNumber:      parsedV1[0].LineNumber, // stale line 1, now at line 5
		LineFingerprint: parsedV1[0].LineFingerprint,
		Completed:       true,
	})
	if err != nil {
		t.Fatalf("expected shifted line toggle to succeed, got: %v", err)
	}
	if updated.LineNumber != 5 || !updated.Completed {
		t.Fatalf("unexpected updated shifted todo: %+v", updated)
	}

	// Missing fingerprint -> ErrTodoConflict, file untouched
	beforeConflict, _ := fs.ReadFile(ctx, notePath)
	_, err = svc.ToggleTodo(ctx, todos.ToggleRequest{
		SourcePath:      notePath,
		LineNumber:      5,
		LineFingerprint: "0000000000000000000000000000000000000000000000000000000000000000",
		Completed:       false,
	})
	if !errors.Is(err, todos.ErrTodoConflict) {
		t.Fatalf("expected ErrTodoConflict, got %v", err)
	}
	afterConflict, _ := fs.ReadFile(ctx, notePath)
	if string(beforeConflict) != string(afterConflict) {
		t.Fatal("file was mutated despite fingerprint conflict")
	}

	// Ambiguous fingerprint (two identical lines, stale line number) -> ErrTodoConflict
	dupPath := "notes/dup.md"
	dupContent := "# Top\n- [ ] Repeat task [category:: Ops]\n- [ ] Repeat task [category:: Ops]\n"
	_ = fs.WriteFileAtomic(ctx, dupPath, []byte(dupContent), ports.WriteScopeUser)
	parsedDup, _ := todos.ParseDocument(dupPath, []byte(dupContent))
	_, err = svc.ToggleTodo(ctx, todos.ToggleRequest{
		SourcePath:      dupPath,
		LineNumber:      99, // does not match either line 2 or 3
		LineFingerprint: parsedDup[0].LineFingerprint,
		Completed:       true,
	})
	if !errors.Is(err, todos.ErrTodoConflict) {
		t.Fatalf("expected ErrTodoConflict on ambiguous fingerprint, got %v", err)
	}
}

func TestUpdateTodoProperties(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := fixedClock()
	bus := testkit.NewInMemoryEventBus()
	svc, _ := todos.NewService(fs, clk, bus)

	notePath := "notes/props.md"
	initial := "- [ ] Draft contract [category:: Legal] [priority:: Low] [owner:: Alice]\n"
	_ = fs.WriteFileAtomic(ctx, notePath, []byte(initial), ports.WriteScopeUser)
	parsed, _ := todos.ParseDocument(notePath, []byte(initial))

	updated, err := svc.UpdateTodoProperties(ctx, todos.UpdatePropertiesRequest{
		SourcePath:      notePath,
		TodoID:          parsed[0].TodoID,
		LineNumber:      parsed[0].LineNumber,
		LineFingerprint: parsed[0].LineFingerprint,
		Set: map[string]string{
			"priority": "High",
			"due":      "2026-12-10",
		},
		Remove: []string{"owner"},
	})
	if err != nil {
		t.Fatalf("UpdateTodoProperties failed: %v", err)
	}
	if updated.Priority != "High" || updated.DueDate != "2026-12-10" || updated.Category != "Legal" {
		t.Fatalf("unexpected properties after update: %+v", updated)
	}
	if _, hasOwner := updated.Properties["owner"]; hasOwner {
		t.Fatalf("expected owner to be removed, got %+v", updated.Properties)
	}
	raw, _ := fs.ReadFile(ctx, notePath)
	if strings.Contains(string(raw), "[owner::") {
		t.Fatalf("raw file still contains removed owner property: %s", string(raw))
	}
}

func TestQueryTodosAndGrouping(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()

	_ = fs.WriteFileAtomic(ctx, "notes/alpha.md", []byte(
		"- [ ] Review NDA [category:: Legal] [due:: 2026-12-01]\n"+
			"- [x] Sign NDA [category:: Legal] [due:: 2026-11-20] [completed:: 2026-11-20]\n",
	), ports.WriteScopeUser)
	_ = fs.WriteFileAtomic(ctx, "events/2026-11-29T11-00-00.md", []byte(
		"- [ ] Rotate keys [category:: Security] [due:: 2026-12-03]\n"+
			"- [ ] Uncategorized ping\n",
	), ports.WriteScopeEventEngine)
	// Non-note/event files under .braindump/ or templates/ must be ignored
	_ = fs.WriteFileAtomic(ctx, "templates/meeting.md", []byte("- [ ] Template task [category:: Template]\n"), ports.WriteScopeUser)
	_ = fs.WriteFileAtomic(ctx, ".braindump/scratch.md", []byte("- [ ] Internal task\n"), ports.WriteScopeSystem)

	all, err := todos.QueryTodos(ctx, fs, todos.QueryFilter{})
	if err != nil {
		t.Fatalf("QueryTodos(all) failed: %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("len(all) = %d, want 4: %+v", len(all), all)
	}

	openLegal, err := todos.QueryTodos(ctx, fs, todos.QueryFilter{
		Completed: todos.FilterOpen,
		Category:  "Legal",
	})
	if err != nil || len(openLegal) != 1 || openLegal[0].Body != "Review NDA" {
		t.Fatalf("unexpected openLegal: %v %+v", err, openLegal)
	}

	dueBefore, err := todos.QueryTodos(ctx, fs, todos.QueryFilter{
		DueBefore: "2026-12-02",
	})
	if err != nil || len(dueBefore) != 2 {
		t.Fatalf("unexpected dueBefore: %v %+v", err, dueBefore)
	}

	eventOnly, err := todos.QueryTodos(ctx, fs, todos.QueryFilter{
		SourceKind: todos.SourceKindEvent,
		SearchText: "rotate",
	})
	if err != nil || len(eventOnly) != 1 || eventOnly[0].Category != "Security" {
		t.Fatalf("unexpected eventOnly: %v %+v", err, eventOnly)
	}

	byCat := todos.GroupTodos(all, todos.GroupByCategory)
	if len(byCat) != 3 { // "", "Legal", "Security"
		t.Fatalf("len(byCat) = %d, want 3: %+v", len(byCat), byCat)
	}
	byDue := todos.GroupTodos(all, todos.GroupByDue)
	if len(byDue) != 4 { // "", "2026-11-20", "2026-12-01", "2026-12-03"
		t.Fatalf("len(byDue) = %d, want 4: %+v", len(byDue), byDue)
	}
	bySrc := todos.GroupTodos(all, todos.GroupBySource)
	if len(bySrc) != 2 {
		t.Fatalf("len(bySrc) = %d, want 2: %+v", len(bySrc), bySrc)
	}
	byPri := todos.GroupTodos(all, todos.GroupByPriority)
	if len(byPri) != 1 {
		t.Fatalf("len(byPri) = %d, want 1: %+v", len(byPri), byPri)
	}
}

func TestService_UpdateTodoProperties_ErrorPathsAndProtectedDirs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	fs := testkit.NewInMemoryMindFSWithClock(clk)
	svc, err := todos.NewService(fs, clk, bus)
	if err != nil {
		t.Fatal(err)
	}

	_ = fs.WriteFileAtomic(ctx, "templates/Standup.md", []byte("- [ ] Template task\n"), ports.WriteScopeUser)

	// Rejects non-eligible protected directories (.braindump, templates, assets).
	if _, err := svc.ToggleTodo(ctx, todos.ToggleRequest{
		SourcePath:      "templates/Standup.md",
		LineNumber:      1,
		LineFingerprint: "fp",
		Completed:       true,
	}); !errors.Is(err, todos.ErrInvalidTodoInput) {
		t.Fatalf("expected ErrInvalidTodoInput for templates/ path, got %v", err)
	}

	// Rejects embedded newline in property key and missing fingerprint.
	if _, err := svc.UpdateTodoProperties(ctx, todos.UpdatePropertiesRequest{
		SourcePath:      "Notes/Work.md",
		LineNumber:      1,
		LineFingerprint: "",
		Set:             map[string]string{"category": "Eng"},
	}); !errors.Is(err, todos.ErrInvalidTodoInput) {
		t.Fatalf("expected ErrInvalidTodoInput for empty fingerprint, got %v", err)
	}

	if _, err := svc.UpdateTodoProperties(ctx, todos.UpdatePropertiesRequest{
		SourcePath:      "Notes/Work.md",
		LineNumber:      1,
		LineFingerprint: "somefp",
		Set:             map[string]string{"cat\n- [ ] injected": "Eng"},
	}); !errors.Is(err, todos.ErrInvalidTodoInput) {
		t.Fatalf("expected ErrInvalidTodoInput for newline in property key, got %v", err)
	}
}

func TestParseDocument_SkipsTodosWhenFrontmatterExcludesTodos(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
		want int
	}{
		{
			name: "exclude_todos true",
			raw:  "---\nexclude_todos: true\n---\n\n# Example\n- [ ] Sample checkbox\n",
			want: 0,
		},
		{
			name: "ignore_todos true",
			raw:  "---\nignore_todos: true\n---\n\n# Example\n- [ ] Sample checkbox\n",
			want: 0,
		},
		{
			name: "todos false",
			raw:  "---\ntodos: false\n---\n\n# Example\n- [ ] Sample checkbox\n",
			want: 0,
		},
		{
			name: "exclude_todos false",
			raw:  "---\nexclude_todos: false\n---\n\n# Real\n- [ ] Real task\n",
			want: 1,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := todos.ParseDocument("notes/example.md", []byte(tc.raw))
			if err != nil {
				t.Fatalf("ParseDocument failed: %v", err)
			}
			if len(got) != tc.want {
				t.Fatalf("len(got) = %d, want %d: %+v", len(got), tc.want, got)
			}
		})
	}
}

type fakeTodoIndexQuerier struct {
	records    []index.TodoRecord
	err        error
	calls      int
	lastFilter index.TodoFilter
}

func (f *fakeTodoIndexQuerier) QueryTodos(_ context.Context, filter index.TodoFilter) ([]index.TodoRecord, error) {
	f.calls++
	f.lastFilter = filter
	if f.err != nil {
		return nil, f.err
	}
	return f.records, nil
}

type forbidScanMindFS struct {
	ports.MindFS
}

func (f *forbidScanMindFS) ListFiles(_ context.Context) ([]ports.FileEntry, error) {
	return nil, errors.New("unexpected ListFiles call when TodoIndexQuerier is injected")
}

func (f *forbidScanMindFS) ReadFile(_ context.Context, relPath string) ([]byte, error) {
	return nil, errors.New("unexpected ReadFile call when TodoIndexQuerier is injected: " + relPath)
}

func TestService_QueryTodos_UsesSQLiteIndexQuerier(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := &forbidScanMindFS{MindFS: testkit.NewInMemoryMindFS()}
	svc, err := todos.NewService(fs, fixedClock(), testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	querier := &fakeTodoIndexQuerier{
		records: []index.TodoRecord{
			{
				TodoID:          "td_1",
				SourcePath:      "notes/alpha.md",
				SourceKind:      index.KindNote,
				LineNumber:      3,
				LineFingerprint: "fp1",
				Completed:       false,
				Body:            "Ship release",
				Category:        "Work",
				DueDate:         "2026-12-01",
				Properties:      map[string]string{"category": "Work", "due": "2026-12-01", "priority": "high"},
			},
			{
				TodoID:          "td_2",
				SourcePath:      "events/2026-11-29T10-00.md",
				SourceKind:      index.KindEvent,
				LineNumber:      5,
				LineFingerprint: "fp2",
				Completed:       true,
				Body:            "Done task",
				Category:        "Personal",
				Properties:      map[string]string{"category": "Personal", "completed": "2026-11-29"},
			},
		},
	}
	svc.SetIndexQuerier(querier)

	got, err := svc.QueryTodos(ctx, todos.QueryFilter{
		Completed: todos.FilterOpen,
		Category:  "work",
	})
	if err != nil {
		t.Fatalf("QueryTodos: %v", err)
	}
	if querier.calls != 1 {
		t.Fatalf("expected index QueryTodos called once, got %d", querier.calls)
	}
	if len(got) != 1 || got[0].TodoID != "td_1" || got[0].Priority != "high" {
		t.Fatalf("unexpected QueryTodos result: %+v", got)
	}
}
