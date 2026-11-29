package templates

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func newSvc(t *testing.T) (*Service, *testkit.InMemoryMindFS) {
	t.Helper()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 5, 0, time.UTC))
	svc, err := NewService(clock)
	if err != nil {
		t.Fatal(err)
	}
	return svc, testkit.NewInMemoryMindFS()
}

func put(t *testing.T, fs ports.MindFS, p, body string) {
	t.Helper()
	if err := fs.WriteFileAtomic(context.Background(), p, []byte(body), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
}

func TestNewServiceRequiresClock(t *testing.T) {
	if _, err := NewService(nil); !errors.Is(err, ErrNilClock) {
		t.Fatalf("got %v", err)
	}
}

func TestRenderPlaceholders(t *testing.T) {
	svc, _ := newSvc(t)
	got := svc.Render("# {{title}}\n{{date}} {{time}} {{datetime}} {{ date }} {{unknown}}", "Sara Chen")
	want := "# Sara Chen\n2026-11-28 14:30 2026-11-28T14:30 2026-11-28 {{unknown}}"
	if got != want {
		t.Fatalf("Render =\n%q\nwant\n%q", got, want)
	}
}

func TestListTemplates(t *testing.T) {
	svc, fs := newSvc(t)
	put(t, fs, "templates/Meeting.md", "m")
	put(t, fs, "templates/Person.md", "p")
	put(t, fs, "templates/nested/Deep.md", "d")
	put(t, fs, "templates/readme.txt", "x")
	put(t, fs, "Notes/Other.md", "x")
	got, err := svc.List(context.Background(), fs)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "Meeting,Person" {
		t.Fatalf("List = %v", got)
	}
}

func TestLoadTemplateValidatesName(t *testing.T) {
	svc, fs := newSvc(t)
	put(t, fs, "templates/Meeting.md", "body")
	got, err := svc.Load(context.Background(), fs, "Meeting")
	if err != nil || got != "body" {
		t.Fatalf("Load = %q, %v", got, err)
	}
	for _, bad := range []string{"../x", "a/b", "", "..", `a\b`} {
		if _, err := svc.Load(context.Background(), fs, bad); !errors.Is(err, ErrInvalidTemplateName) {
			t.Errorf("Load(%q) = %v", bad, err)
		}
	}
	if _, err := svc.Load(context.Background(), fs, "Nope"); !errors.Is(err, ErrTemplateNotFound) {
		t.Errorf("missing: %v", err)
	}
}

func TestMaterializeCreatesDefaultNote(t *testing.T) {
	svc, fs := newSvc(t)
	ctx := context.Background()
	note, err := svc.MaterializeUnresolvedLink(ctx, fs, "[[People/Sara Chen]]", "")
	if err != nil {
		t.Fatal(err)
	}
	if note.RelPath != "People/Sara Chen.md" || !note.Created || note.Content != "# Sara Chen\n" {
		t.Fatalf("note = %+v", note)
	}
	data, _ := fs.ReadFile(ctx, "People/Sara Chen.md")
	if string(data) != "# Sara Chen\n" {
		t.Fatalf("disk = %q", data)
	}
}

func TestMaterializeUsesTemplate(t *testing.T) {
	svc, fs := newSvc(t)
	put(t, fs, "templates/Person.md", "# {{title}}\nCreated {{date}}\n")
	note, err := svc.MaterializeUnresolvedLink(context.Background(), fs, "People/Sara#Intro|alias", "Person")
	if err != nil {
		t.Fatal(err)
	}
	if note.RelPath != "People/Sara.md" || note.Content != "# Sara\nCreated 2026-11-28\n" {
		t.Fatalf("note = %+v", note)
	}
}

func TestMaterializeNeverClobbersExistingNote(t *testing.T) {
	svc, fs := newSvc(t)
	put(t, fs, "Projects/Alpha.md", "# Alpha\nhand written")
	put(t, fs, "templates/Person.md", "template")
	note, err := svc.MaterializeUnresolvedLink(context.Background(), fs, "Projects/Alpha.md", "Person")
	if err != nil {
		t.Fatal(err)
	}
	if note.Created || note.Content != "# Alpha\nhand written" {
		t.Fatalf("note = %+v", note)
	}
}

func TestMaterializeBlocksEventsAndTraversal(t *testing.T) {
	svc, fs := newSvc(t)
	ctx := context.Background()
	if _, err := svc.MaterializeUnresolvedLink(ctx, fs, "events/2026-11-28T10-00-00", ""); !errors.Is(err, ports.ErrProtectedEventsDir) {
		t.Errorf("events: %v", err)
	}
	if _, err := svc.MaterializeUnresolvedLink(ctx, fs, "[[../outside]]", ""); !errors.Is(err, ports.ErrPathOutsideMind) {
		t.Errorf("traversal: %v", err)
	}
	if _, err := svc.MaterializeUnresolvedLink(ctx, fs, "[[ ]]", ""); !errors.Is(err, ErrEmptyTarget) {
		t.Errorf("empty: %v", err)
	}
	files, _ := fs.ListFiles(ctx)
	if len(files) != 0 {
		t.Fatalf("files created despite errors: %v", files)
	}
}

func TestMaterializeMissingTemplateCreatesNothing(t *testing.T) {
	svc, fs := newSvc(t)
	ctx := context.Background()
	if _, err := svc.MaterializeUnresolvedLink(ctx, fs, "New", "Ghost"); !errors.Is(err, ErrTemplateNotFound) {
		t.Fatalf("got %v", err)
	}
	if files, _ := fs.ListFiles(ctx); len(files) != 0 {
		t.Fatalf("files created: %v", files)
	}
}

func TestNormalizeTarget(t *testing.T) {
	cases := map[string]string{
		"[[Foo]]":         "Foo",
		"[[Foo|Alias]]":   "Foo",
		"Foo#Heading":     "Foo",
		"Folder/Foo.md":   "Folder/Foo",
		"  Folder//Foo  ": "Folder/Foo",
		`Folder\Foo`:      "Folder/Foo",
	}
	for in, want := range cases {
		got, err := NormalizeTarget(in)
		if err != nil || got != want {
			t.Errorf("NormalizeTarget(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}
