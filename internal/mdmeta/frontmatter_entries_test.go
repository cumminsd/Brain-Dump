package mdmeta_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/darin/braindump/internal/mdmeta"
)

func TestFrontmatterEntries_ParseAndApply(t *testing.T) {
	t.Parallel()

	t.Run("parse and apply round trip", func(t *testing.T) {
		md := "---\ntitle: Project Plan\ntags:\n  - work\n  - planning\n---\n\n# Body\n"
		parsed := mdmeta.ParseFrontmatterEntries(md)
		if !parsed.HasFrontmatter {
			t.Fatal("expected HasFrontmatter=true")
		}
		want := []mdmeta.FrontmatterEntry{
			{Key: "title", Value: "Project Plan"},
			{Key: "tags", Value: "work, planning"},
		}
		if !reflect.DeepEqual(parsed.Entries, want) {
			t.Fatalf("entries mismatch: got %+v, want %+v", parsed.Entries, want)
		}

		updated := mdmeta.ApplyFrontmatterEntries(md, []mdmeta.FrontmatterEntry{
			{Key: "title", Value: "Updated Plan"},
			{Key: "aliases", Value: "Alpha, Beta"},
		})
		if updated != "---\ntitle: Updated Plan\naliases: [Alpha, Beta]\n---\n\n# Body\n" {
			t.Fatalf("unexpected ApplyFrontmatterEntries output:\n%s", updated)
		}
	})

	t.Run("parse edge cases", func(t *testing.T) {
		noFM := mdmeta.ParseFrontmatterEntries("# Plain Note\n")
		if noFM.HasFrontmatter || len(noFM.Entries) != 0 || noFM.Body != "# Plain Note\n" {
			t.Fatalf("unexpected noFM parse: %+v", noFM)
		}

		excluded := mdmeta.ParseFrontmatterEntries("---\n# comment\n\nurl: https://example.com:8443/a\ntodos: false\n---\nBody\n")
		if !excluded.TodosExcluded {
			t.Fatal("expected TodosExcluded=true for todos: false")
		}
		if len(excluded.Entries) != 2 || excluded.Entries[0].Value != "https://example.com:8443/a" {
			t.Fatalf("expected colon in value preserved, got %+v", excluded.Entries)
		}
	})

	t.Run("apply edge cases and injection prevention", func(t *testing.T) {
		md := "---\ntitle: A\n---\n\n# Body\n"

		singleAlias := mdmeta.ApplyFrontmatterEntries(md, []mdmeta.FrontmatterEntry{
			{Key: "aliases", Value: "Alice"},
			{Key: "tags", Value: "[one, two]"},
			{Key: "", Value: "ignored"},
			{Key: "empty", Value: ""},
		})
		if singleAlias != "---\naliases: Alice\ntags: [one, two]\nempty:\n---\n\n# Body\n" {
			t.Fatalf("unexpected ApplyFrontmatterEntries edge output:\n%s", singleAlias)
		}

		// Newlines and colons in keys/values must not inject extra YAML keys or break out of frontmatter.
		injected := mdmeta.ApplyFrontmatterEntries("# Only Body\n", []mdmeta.FrontmatterEntry{
			{Key: "ti:tle\ninjected", Value: "ok\n---\n# Malicious"},
		})
		if strings.Count(injected, "\n---") != 1 {
			t.Fatalf("expected exactly 1 closing frontmatter delimiter line, got:\n%s", injected)
		}

		cleared := mdmeta.ApplyFrontmatterEntries(md, nil)
		if cleared != "# Body\n" {
			t.Fatalf("expected stripped frontmatter body, got %q", cleared)
		}

		emptyBody := mdmeta.ApplyFrontmatterEntries("---\na: 1\n---\n", []mdmeta.FrontmatterEntry{{Key: "a", Value: "2"}})
		if emptyBody != "---\na: 2\n---" {
			t.Fatalf("unexpected emptyBody output: %q", emptyBody)
		}
	})

	t.Run("apply raw YAML with delimiter stripping", func(t *testing.T) {
		md := "---\ntitle: Old\n---\n\n# Body\n"
		rawApplied := mdmeta.ApplyRawFrontmatterYAML(md, "---\ncategory: research\n---\n")
		if rawApplied != "---\ncategory: research\n---\n\n# Body\n" {
			t.Fatalf("unexpected ApplyRawFrontmatterYAML output:\n%s", rawApplied)
		}

		// Embedded --- inside raw YAML must be stripped so it cannot break out of frontmatter.
		withEmbeddedDelim := mdmeta.ApplyRawFrontmatterYAML(md, "category: idea\n---\n# Injected")
		if strings.Count(withEmbeddedDelim, "---") != 2 {
			t.Fatalf("expected embedded delimiter stripped, got:\n%s", withEmbeddedDelim)
		}

		cleared := mdmeta.ApplyRawFrontmatterYAML(md, "  \n ")
		if cleared != "# Body\n" {
			t.Fatalf("expected empty raw YAML to strip frontmatter, got %q", cleared)
		}
	})
}
