import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { MindHealthModal, type MindHealthReport } from "./MindHealthModal";

const SAMPLE_REPORT: MindHealthReport = {
  checks: [
    {
      id: "duplicate_note_names",
      title: "Duplicate Note Names",
      description: "Finds notes sharing the same filename across folders.",
      issueCount: 1,
    },
    {
      id: "unresolved_matching_links",
      title: "Ambiguous or Unresolved Short Links",
      description: "Finds unresolved links matching existing notes.",
      issueCount: 1,
    },
  ],
  issues: [
    {
      id: "duplicate_note_names:keith",
      checkId: "duplicate_note_names",
      checkTitle: "Duplicate Note Names",
      severity: "warning",
      summary: '2 notes share the name "Keith"',
      details: "Matching files: Keith.md, people/Keith.md",
      paths: ["Keith.md", "people/Keith.md"],
      fixes: [
        {
          kind: "merge_note",
          label: "Merge Keith.md into people/Keith.md",
          sourcePath: "Keith.md",
          targetPath: "people/Keith.md",
        },
      ],
    },
    {
      id: "unresolved_matching_links:Alice.md",
      checkId: "unresolved_matching_links",
      checkTitle: "Ambiguous or Unresolved Short Links",
      severity: "warning",
      summary: "Link [[Alice]] (2 refs) matches existing note",
      details: 'Target "Alice.md" does not exist, but matches people/Alice.md',
      paths: ["Alice.md", "people/Alice.md"],
      fixes: [
        {
          kind: "rewrite_link_target",
          label: "Rewrite links to people/Alice",
          sourcePath: "Alice.md",
          targetPath: "people/Alice.md",
        },
      ],
    },
  ],
};

describe("MindHealthModal", () => {
  it("renders checks and issues, filters by check, and triggers one-click fixes", async () => {
    const onApplyFix = vi.fn().mockResolvedValue(undefined);
    const onRefresh = vi.fn().mockResolvedValue(undefined);
    render(
      <MindHealthModal
        open={true}
        report={SAMPLE_REPORT}
        loading={false}
        onRefresh={onRefresh}
        onApplyFix={onApplyFix}
        onOpenNote={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByRole("dialog", { name: "Mind Health" })).toBeInTheDocument();
    expect(screen.getByText(/2 notes share the name "Keith"/i)).toBeInTheDocument();
    expect(screen.getByText(/Link \[\[Alice\]\] \(2 refs\) matches existing note/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Duplicate Note Names \(1\)/i }));
    expect(screen.getByText(/2 notes share the name "Keith"/i)).toBeInTheDocument();
    expect(screen.queryByText(/Link \[\[Alice\]\]/i)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Merge Keith.md into people/Keith.md" }));
    await waitFor(() => {
      expect(onApplyFix).toHaveBeenCalledWith(SAMPLE_REPORT.issues[0].fixes[0]);
    });
  });

  it("shows empty success state when all checks pass", () => {
    render(
      <MindHealthModal
        open={true}
        report={{
          checks: [
            {
              id: "duplicate_note_names",
              title: "Duplicate Note Names",
              description: "Finds duplicate note names.",
              issueCount: 0,
            },
          ],
          issues: [],
        }}
        loading={false}
        onRefresh={vi.fn()}
        onApplyFix={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByText(/All checks passed\. No issues found\./i)).toBeInTheDocument();
  });
});
