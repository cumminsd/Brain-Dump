package bootstrap_test

import (
	"context"
	"testing"

	"github.com/darin/braindump/internal/bootstrap"
)

func TestParseQueryBlockSpec(t *testing.T) {
	t.Parallel()

	tasksDefault := bootstrap.ParseQueryBlockSpec("", "tasks")
	if tasksDefault.From != "todos" || tasksDefault.Status != "open" || tasksDefault.Limit != 25 {
		t.Fatalf("unexpected tasks default spec: %+v", tasksDefault)
	}

	queryDefault := bootstrap.ParseQueryBlockSpec("", "query")
	if queryDefault.From != "all" || queryDefault.Status != "all" || queryDefault.Limit != 25 {
		t.Fatalf("unexpected query default spec: %+v", queryDefault)
	}

	parsed := bootstrap.ParseQueryBlockSpec("# comment\n// ignore\nfrom: todos\ncategory: Security\npriority: High\nfolder: Projects/\nsearch: key\ntitle: Sec\nlimit: 500\n", "query")
	if parsed.From != "todos" || parsed.Status != "open" || parsed.Category != "Security" || parsed.Priority != "High" || parsed.Folder != "Projects/" || parsed.Search != "key" || parsed.Title != "Sec" || parsed.Limit != 200 {
		t.Fatalf("unexpected parsed spec: %+v", parsed)
	}

	explicitStatus := bootstrap.ParseQueryBlockSpec("status: completed\nfrom: todos\n", "query")
	if explicitStatus.Status != "completed" {
		t.Fatalf("expected explicit status=completed to win over from:todos default, got %+v", explicitStatus)
	}
}

func TestWorkspaceService_ExecuteQueryBlock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	defer func() { _ = c.Close(ctx) }()

	ws := c.WorkspaceService

	// No active Mind fails fast.
	if _, err := ws.ExecuteQueryBlock(ctx, "from: notes", "query"); err == nil {
		t.Fatal("expected error when no Mind is active")
	}

	if _, err := ws.CreateMind(ctx, "Query Mind"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}

	notes := map[string]string{
		"Projects/Auth.md":        "# Auth\n\n- [ ] Rotate API keys [category:: Security] [priority:: High] [due:: 2026-12-10]\n",
		"Notes/Home.md":           "# Home\n\n- [ ] Buy coffee [category:: Personal]\n- [x] Water plants [category:: Personal]\n",
		"People/Jarad Duersch.md": "---\naliases: [J-Lead]\n---\n# Jarad Duersch\n\nEngineering lead.\n",
		"Notes/Needle.md":         "# Needle Note\n\nContains needle keyword.\n",
	}
	for rel, content := range notes {
		if err := ws.SaveNote(ctx, rel, content); err != nil {
			t.Fatalf("SaveNote(%s): %v", rel, err)
		}
	}
	ev, err := ws.CreateEvent(ctx, "1:1 with Jarad", "2026-12-01T10:00:00Z", nil, "Discussed [[Jarad Duersch#Bio|JD]] and [[J-Lead]] and needle.")
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}

	t.Run("todos filtering, search, and limit", func(t *testing.T) {
		todoRes, err := ws.ExecuteQueryBlock(ctx, "status: open\ncategory: Security\npriority: High\nfolder: Projects/\nsearch: rotate\ntitle: Security Todos", "tasks")
		if err != nil {
			t.Fatalf("ExecuteQueryBlock(todos): %v", err)
		}
		if todoRes.Spec.Title != "Security Todos" || len(todoRes.Todos) != 1 || todoRes.Todos[0].Body != "Rotate API keys" {
			t.Fatalf("unexpected open todo result: %+v", todoRes)
		}

		completedRes, err := ws.ExecuteQueryBlock(ctx, "from: todos\nstatus: completed", "query")
		if err != nil {
			t.Fatalf("ExecuteQueryBlock(completed): %v", err)
		}
		if len(completedRes.Todos) != 1 || completedRes.Todos[0].Body != "Water plants" {
			t.Fatalf("expected 1 completed todo 'Water plants', got %+v", completedRes.Todos)
		}

		limitedRes, err := ws.ExecuteQueryBlock(ctx, "from: todos\nstatus: all\nlimit: 1", "query")
		if err != nil {
			t.Fatalf("ExecuteQueryBlock(limit): %v", err)
		}
		if len(limitedRes.Todos) != 1 {
			t.Fatalf("expected limit=1 todo, got %d", len(limitedRes.Todos))
		}
	})

	t.Run("notes by folder and all without search", func(t *testing.T) {
		folderRes, err := ws.ExecuteQueryBlock(ctx, "from: notes\nfolder: Projects/", "query")
		if err != nil {
			t.Fatalf("ExecuteQueryBlock(folder): %v", err)
		}
		if len(folderRes.Notes) != 1 || folderRes.Notes[0].Path != "Projects/Auth.md" {
			t.Fatalf("expected Projects/Auth.md, got %+v", folderRes.Notes)
		}

		allNoSearch, err := ws.ExecuteQueryBlock(ctx, "from: all", "query")
		if err != nil {
			t.Fatalf("ExecuteQueryBlock(all without search): %v", err)
		}
		if len(allNoSearch.Notes) != 4 {
			t.Fatalf("expected 4 notes (excluding events), got %+v", allNoSearch.Notes)
		}
	})

	t.Run("from: all + search resolves stem and alias links from events", func(t *testing.T) {
		allSearchRes, err := ws.ExecuteQueryBlock(ctx, "from: all\nsearch: needle", "query")
		if err != nil {
			t.Fatalf("ExecuteQueryBlock(all+search): %v", err)
		}
		paths := make(map[string]bool, len(allSearchRes.Notes))
		for _, n := range allSearchRes.Notes {
			paths[n.Path] = true
		}
		if !paths["Notes/Needle.md"] || !paths["People/Jarad Duersch.md"] {
			t.Fatalf("expected Notes/Needle.md and linked People/Jarad Duersch.md, got %+v", allSearchRes.Notes)
		}
		if paths[ev.RelPath] {
			t.Fatalf("expected from:all to exclude events from note list, got %+v", allSearchRes.Notes)
		}
	})

	t.Run("from: events returns only events", func(t *testing.T) {
		evRes, err := ws.ExecuteQueryBlock(ctx, "from: events\nsearch: needle", "query")
		if err != nil {
			t.Fatalf("ExecuteQueryBlock(events): %v", err)
		}
		if len(evRes.Notes) != 1 || evRes.Notes[0].Path != ev.RelPath {
			t.Fatalf("expected only matching event %s, got %+v", ev.RelPath, evRes.Notes)
		}
	})
}
