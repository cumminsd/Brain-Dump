import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { BacklinksHistoryDrawer } from "./BacklinksHistoryDrawer";

describe("BacklinksHistoryDrawer — Dynamic Note Backlinks & 30-Day Version History", () => {
  it("renders dynamic Note-to-Note backlinks and 30-day snapshots with restore actions", () => {
    const onOpenBacklink = vi.fn();
    const onRestoreSnapshot = vi.fn();

    render(
      <BacklinksHistoryDrawer
        activeUri="Projects/Project-Alpha.md"
        backlinksOpen={true}
        historyOpen={true}
        backlinks={[
          {
            sourcePath: "People/Sarah-Chen.md",
            sourceTitle: "Sarah-Chen.md",
            lineNumber: 14,
            snippet: "Leading encryption review for [[Projects/Project-Alpha]].",
          },
        ]}
        snapshots={[
          {
            snapshotId: "snap-01",
            createdAt: "2026-11-28 10:30",
            sha256: "9ab31f0c",
            summary: "Auto-save snapshot before refactor",
            diffPreview: "+ Added Go CDK storage notes",
          },
        ]}
        onOpenBacklink={onOpenBacklink}
        onRestoreSnapshot={onRestoreSnapshot}
      />,
    );

    expect(screen.getByText("Sarah-Chen.md")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Sarah-Chen\.md/i }));
    expect(onOpenBacklink).toHaveBeenCalledWith("People/Sarah-Chen.md", 14);

    expect(screen.getByText(/Auto-save snapshot before refactor/i)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Restore/i }));
    expect(onRestoreSnapshot).toHaveBeenCalledWith("snap-01");
  });
});
