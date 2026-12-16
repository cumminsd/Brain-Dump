package health_test

import (
	"context"
	"testing"

	"github.com/darin/braindump/internal/health"
)

type fakeIndexReader struct {
	notePaths       []string
	unresolvedLinks []health.UnresolvedLinkRef
}

func (f *fakeIndexReader) ListNotePaths(_ context.Context) ([]string, error) {
	return f.notePaths, nil
}

func (f *fakeIndexReader) ListUnresolvedLinkRefs(_ context.Context) ([]health.UnresolvedLinkRef, error) {
	return f.unresolvedLinks, nil
}

type customStubChecker struct{}

func (c customStubChecker) ID() string          { return "custom_stub" }
func (c customStubChecker) Title() string       { return "Custom Stub" }
func (c customStubChecker) Description() string { return "Verifies extensibility." }
func (c customStubChecker) Check(_ context.Context, _ health.IndexReader) ([]health.HealthIssue, error) {
	return []health.HealthIssue{
		{
			ID:         "custom:1",
			CheckID:    c.ID(),
			CheckTitle: c.Title(),
			Severity:   health.SeverityInfo,
			Summary:    "Custom finding",
		},
	}, nil
}

func TestRunner_DetectsDuplicateNoteNamesAcrossFolders(t *testing.T) {
	reader := &fakeIndexReader{
		notePaths: []string{
			"Keith.md",
			"people/Keith.md",
			"projects/Roadmap.md",
		},
	}

	runner := health.NewDefaultRunner()
	report, err := runner.Run(context.Background(), reader)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if len(report.Checks) < 2 {
		t.Fatalf("expected at least 2 registered checks, got %d", len(report.Checks))
	}
	if len(report.Issues) != 1 {
		t.Fatalf("expected 1 duplicate note issue, got %+v", report.Issues)
	}

	issue := report.Issues[0]
	if issue.CheckID != "duplicate_note_names" {
		t.Fatalf("expected checkId duplicate_note_names, got %q", issue.CheckID)
	}
	if len(issue.Paths) != 2 || issue.Paths[0] != "Keith.md" || issue.Paths[1] != "people/Keith.md" {
		t.Fatalf("unexpected issue paths: %+v", issue.Paths)
	}
	if len(issue.Fixes) != 2 {
		t.Fatalf("expected 2 merge fix options, got %+v", issue.Fixes)
	}
	// Folder-organized destination (people/Keith.md) should be prioritized first.
	if issue.Fixes[0].Kind != health.FixMergeNote || issue.Fixes[0].SourcePath != "Keith.md" || issue.Fixes[0].TargetPath != "people/Keith.md" {
		t.Fatalf("unexpected primary fix: %+v", issue.Fixes[0])
	}
}

func TestRunner_DetectsUnresolvedShortLinksMatchingExistingNotes(t *testing.T) {
	reader := &fakeIndexReader{
		notePaths: []string{
			"people/Keith.md",
			"projects/Alpha.md",
		},
		unresolvedLinks: []health.UnresolvedLinkRef{
			{
				TargetPath:  "Keith.md",
				Count:       3,
				SamplePaths: []string{"events/2026-12-16T09-00-00.md", "projects/Alpha.md"},
			},
			{
				TargetPath:  "TrulyMissing.md",
				Count:       1,
				SamplePaths: []string{"projects/Alpha.md"},
			},
		},
	}

	runner := health.NewDefaultRunner()
	report, err := runner.Run(context.Background(), reader)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if len(report.Issues) != 1 {
		t.Fatalf("expected 1 unresolved matching link issue, got %+v", report.Issues)
	}

	issue := report.Issues[0]
	if issue.CheckID != "unresolved_matching_links" {
		t.Fatalf("expected checkId unresolved_matching_links, got %q", issue.CheckID)
	}
	if len(issue.Fixes) != 1 {
		t.Fatalf("expected 1 rewrite fix, got %+v", issue.Fixes)
	}
	fix := issue.Fixes[0]
	if fix.Kind != health.FixRewriteLinkTarget || fix.SourcePath != "Keith.md" || fix.TargetPath != "people/Keith.md" {
		t.Fatalf("unexpected rewrite fix: %+v", fix)
	}
}

func TestRunner_SupportsRegisteringAdditionalCheckers(t *testing.T) {
	runner := health.NewRunner(customStubChecker{})
	report, err := runner.Run(context.Background(), &fakeIndexReader{})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if len(report.Checks) != 1 || report.Checks[0].ID != "custom_stub" {
		t.Fatalf("unexpected checks: %+v", report.Checks)
	}
	if len(report.Issues) != 1 || report.Issues[0].ID != "custom:1" {
		t.Fatalf("unexpected issues: %+v", report.Issues)
	}
}
