package health

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
)

// Severity classifies the importance of a Mind health finding.
type Severity string

const (
	SeverityWarning Severity = "warning"
	SeverityInfo    Severity = "info"
)

// FixKind identifies an automated remediation action for a HealthIssue.
type FixKind string

const (
	FixMergeNote          FixKind = "merge_note"
	FixRewriteLinkTarget  FixKind = "rewrite_link_target"
)

// UnresolvedLinkRef summarizes links pointing to a target path that does not exist on disk.
type UnresolvedLinkRef struct {
	TargetPath  string
	Count       int
	SamplePaths []string
}

// IndexReader provides read-only access to indexed Mind metadata needed by health checkers.
type IndexReader interface {
	ListNotePaths(ctx context.Context) ([]string, error)
	ListUnresolvedLinkRefs(ctx context.Context) ([]UnresolvedLinkRef, error)
}

// HealthFix describes a one-click remediation option for a HealthIssue.
type HealthFix struct {
	Kind       FixKind `json:"kind"`
	Label      string  `json:"label"`
	SourcePath string  `json:"sourcePath"`
	TargetPath string  `json:"targetPath"`
}

// HealthIssue describes a single finding reported by a Checker.
type HealthIssue struct {
	ID         string      `json:"id"`
	CheckID    string      `json:"checkId"`
	CheckTitle string      `json:"checkTitle"`
	Severity   Severity    `json:"severity"`
	Summary    string      `json:"summary"`
	Details    string      `json:"details"`
	Paths      []string    `json:"paths"`
	Fixes      []HealthFix `json:"fixes"`
}

// CheckSummary describes a registered health check included in a Report.
type CheckSummary struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	IssueCount  int    `json:"issueCount"`
}

// Report contains the executed check metadata and all discovered issues.
type Report struct {
	Checks []CheckSummary `json:"checks"`
	Issues []HealthIssue  `json:"issues"`
}

// Checker inspects a Mind index and returns zero or more HealthIssues.
type Checker interface {
	ID() string
	Title() string
	Description() string
	Check(ctx context.Context, reader IndexReader) ([]HealthIssue, error)
}

// Runner executes a set of registered Checkers and aggregates their findings.
type Runner struct {
	checkers []Checker
}

// NewRunner creates a Runner with the provided checkers.
func NewRunner(checkers ...Checker) *Runner {
	list := make([]Checker, 0, len(checkers))
	for _, c := range checkers {
		if c != nil {
			list = append(list, c)
		}
	}
	return &Runner{checkers: list}
}

// NewDefaultRunner creates a Runner preconfigured with all built-in Mind health checks.
func NewDefaultRunner() *Runner {
	return NewRunner(
		DuplicateNoteNamesChecker{},
		UnresolvedMatchingLinksChecker{},
	)
}

// Run executes all registered checkers in order and returns a deterministic Report.
func (r *Runner) Run(ctx context.Context, reader IndexReader) (Report, error) {
	report := Report{
		Checks: make([]CheckSummary, 0, len(r.checkers)),
		Issues: make([]HealthIssue, 0),
	}
	if reader == nil {
		return report, nil
	}

	for _, checker := range r.checkers {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		found, err := checker.Check(ctx, reader)
		if err != nil {
			return Report{}, fmt.Errorf("health check %s: %w", checker.ID(), err)
		}
		report.Checks = append(report.Checks, CheckSummary{
			ID:          checker.ID(),
			Title:       checker.Title(),
			Description: checker.Description(),
			IssueCount:  len(found),
		})
		report.Issues = append(report.Issues, found...)
	}
	return report, nil
}

// DuplicateNoteNamesChecker finds notes in different folders that share the same filename stem.
type DuplicateNoteNamesChecker struct{}

func (DuplicateNoteNamesChecker) ID() string    { return "duplicate_note_names" }
func (DuplicateNoteNamesChecker) Title() string { return "Duplicate Note Names" }
func (DuplicateNoteNamesChecker) Description() string {
	return "Finds notes sharing the same filename across folders (e.g. Keith.md and people/Keith.md)."
}

func (c DuplicateNoteNamesChecker) Check(ctx context.Context, reader IndexReader) ([]HealthIssue, error) {
	paths, err := reader.ListNotePaths(ctx)
	if err != nil {
		return nil, err
	}

	groups := make(map[string][]string)
	for _, p := range paths {
		stem := noteStemKey(p)
		if stem == "" {
			continue
		}
		groups[stem] = append(groups[stem], p)
	}

	keys := make([]string, 0, len(groups))
	for k, group := range groups {
		if len(group) > 1 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	issues := make([]HealthIssue, 0, len(keys))
	for _, key := range keys {
		group := append([]string(nil), groups[key]...)
		sort.Strings(group)

		// Order preferred merge targets first (nested folder paths before root-level files).
		targets := append([]string(nil), group...)
		sort.SliceStable(targets, func(i, j int) bool {
			di := strings.Contains(targets[i], "/")
			dj := strings.Contains(targets[j], "/")
			if di != dj {
				return di
			}
			return targets[i] < targets[j]
		})

		fixes := make([]HealthFix, 0, len(group)*(len(group)-1))
		for _, dst := range targets {
			for _, src := range group {
				if src == dst {
					continue
				}
				fixes = append(fixes, HealthFix{
					Kind:       FixMergeNote,
					Label:      fmt.Sprintf("Merge %s into %s", src, dst),
					SourcePath: src,
					TargetPath: dst,
				})
			}
		}

		issues = append(issues, HealthIssue{
			ID:         fmt.Sprintf("%s:%s", c.ID(), key),
			CheckID:    c.ID(),
			CheckTitle: c.Title(),
			Severity:   SeverityWarning,
			Summary:    fmt.Sprintf("%d notes share the name %q", len(group), strings.TrimSuffix(path.Base(group[0]), ".md")),
			Details:    fmt.Sprintf("Matching files: %s", strings.Join(group, ", ")),
			Paths:      group,
			Fixes:      fixes,
		})
	}
	return issues, nil
}

// UnresolvedMatchingLinksChecker finds links to non-existent paths that match existing notes by stem or case.
type UnresolvedMatchingLinksChecker struct{}

func (UnresolvedMatchingLinksChecker) ID() string    { return "unresolved_matching_links" }
func (UnresolvedMatchingLinksChecker) Title() string { return "Ambiguous or Unresolved Short Links" }
func (UnresolvedMatchingLinksChecker) Description() string {
	return "Finds unresolved links (e.g. [[Keith]]) that match an existing note in another folder or case (e.g. people/Keith.md)."
}

func (c UnresolvedMatchingLinksChecker) Check(ctx context.Context, reader IndexReader) ([]HealthIssue, error) {
	paths, err := reader.ListNotePaths(ctx)
	if err != nil {
		return nil, err
	}
	unresolved, err := reader.ListUnresolvedLinkRefs(ctx)
	if err != nil {
		return nil, err
	}

	byStem := make(map[string][]string)
	byLowerPath := make(map[string]string, len(paths))
	for _, p := range paths {
		byLowerPath[strings.ToLower(p)] = p
		if stem := noteStemKey(p); stem != "" {
			byStem[stem] = append(byStem[stem], p)
		}
	}

	sort.Slice(unresolved, func(i, j int) bool {
		return unresolved[i].TargetPath < unresolved[j].TargetPath
	})

	issues := make([]HealthIssue, 0)
	for _, ref := range unresolved {
		candidates := make([]string, 0, 2)
		seen := make(map[string]struct{})

		if exactCase, ok := byLowerPath[strings.ToLower(ref.TargetPath)]; ok {
			seen[exactCase] = struct{}{}
			candidates = append(candidates, exactCase)
		}
		if stem := noteStemKey(ref.TargetPath); stem != "" {
			for _, match := range byStem[stem] {
				if _, ok := seen[match]; ok {
					continue
				}
				seen[match] = struct{}{}
				candidates = append(candidates, match)
			}
		}
		if len(candidates) == 0 {
			continue
		}
		sort.Strings(candidates)

		fixes := make([]HealthFix, 0, len(candidates))
		for _, target := range candidates {
			fixes = append(fixes, HealthFix{
				Kind:       FixRewriteLinkTarget,
				Label:      fmt.Sprintf("Rewrite links to %s", strings.TrimSuffix(target, ".md")),
				SourcePath: ref.TargetPath,
				TargetPath: target,
			})
		}

		sampleText := ""
		if len(ref.SamplePaths) > 0 {
			sampleText = fmt.Sprintf(" (in %s)", strings.Join(ref.SamplePaths, ", "))
		}
		issues = append(issues, HealthIssue{
			ID:         fmt.Sprintf("%s:%s", c.ID(), ref.TargetPath),
			CheckID:    c.ID(),
			CheckTitle: c.Title(),
			Severity:   SeverityWarning,
			Summary:    fmt.Sprintf("Link [[%s]] (%d ref%s) matches existing note%s", strings.TrimSuffix(ref.TargetPath, ".md"), ref.Count, pluralSuffix(ref.Count), pluralSuffix(len(candidates))),
			Details:    fmt.Sprintf("Target %q does not exist, but matches %s%s", ref.TargetPath, strings.Join(candidates, ", "), sampleText),
			Paths:      append([]string{ref.TargetPath}, candidates...),
			Fixes:      fixes,
		})
	}
	return issues, nil
}

func noteStemKey(relPath string) string {
	base := path.Base(strings.TrimSpace(relPath))
	if !strings.HasSuffix(strings.ToLower(base), ".md") {
		return ""
	}
	return strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))
}

func pluralSuffix(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
