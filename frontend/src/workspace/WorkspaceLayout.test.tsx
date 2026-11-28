import { act, fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import {
  WorkspaceLayout,
  type RefactorMovedPayload,
  type WorkspaceSessionGateway,
} from "./WorkspaceLayout";

describe("WorkspaceLayout — Dockview Multi-Pane Shell, Pinning, Tear-Out, Re-Dock & Live Rename", () => {
  it("supports strict new-tab navigation, pinning (hiding close ×), splitting, undocking, and live refactor.moved updates", async () => {
    let moveListener: ((ev: RefactorMovedPayload) => void) | null = null;
    const gateway: WorkspaceSessionGateway = {
      undockPaneToNewWindow: vi.fn().mockResolvedValue({ windowId: "undock-1" }),
      redockWindowToMain: vi.fn().mockResolvedValue(undefined),
      saveWorkspaceSession: vi.fn().mockResolvedValue(undefined),
      subscribeRefactorMoved: vi.fn((cb) => {
        moveListener = cb;
        return () => {
          moveListener = null;
        };
      }),
    };

    render(
      <WorkspaceLayout
        mindName="Work Mind"
        mindPath="/minds/work"
        files={[
          { path: "Projects/Project-Alpha.md", name: "Project-Alpha.md" },
          { path: "People/Sara.md", name: "Sara.md" },
        ]}
        statusBar={{
          saveState: "saved",
          walActive: true,
          syncStatus: { state: "synced", label: "Synced 1m ago" },
          openTodoCount: 2,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
        gateway={gateway}
      />,
    );

    // Open two files from Explorer -> both tabs remain open (strict new-tab rule)
    fireEvent.click(screen.getByText("Project-Alpha.md"));
    fireEvent.click(screen.getByText("Sara.md"));

    expect(screen.getByTestId("workspace-tab-Projects/Project-Alpha.md")).toBeInTheDocument();
    expect(screen.getByTestId("workspace-tab-People/Sara.md")).toBeInTheDocument();

    // Pin Sara.md -> moves left of unpinned Project-Alpha.md and hides its close × button
    fireEvent.click(screen.getByRole("button", { name: /Pin Sara\.md/i }));
    expect(screen.queryByRole("button", { name: /Close Sara\.md/i })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Close Project-Alpha\.md/i })).toBeInTheDocument();

    // Emit live refactor.moved event -> Sara.md tab updates to Coworkers/Sara-Chen.md while staying pinned
    act(() => {
      moveListener?.({ oldPath: "People/Sara.md", newPath: "Coworkers/Sara-Chen.md" });
    });
    expect(screen.getByTestId("workspace-tab-Coworkers/Sara-Chen.md")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Close Sara-Chen\.md/i })).not.toBeInTheDocument();

    // Close Unpinned Tabs removes Project-Alpha.md while preserving pinned Sara-Chen.md
    fireEvent.click(screen.getByRole("button", { name: /Close Unpinned Tabs/i }));
    expect(screen.queryByTestId("workspace-tab-Projects/Project-Alpha.md")).not.toBeInTheDocument();
    expect(screen.getByTestId("workspace-tab-Coworkers/Sara-Chen.md")).toBeInTheDocument();

    // Split Pane creates a second pane in the multi-pane workspace grid
    fireEvent.click(screen.getByRole("button", { name: /Split Pane pane-main/i }));
    expect(screen.getByTestId("workspace-pane-pane-split-1")).toBeInTheDocument();

    // Undock active pane to new window
    fireEvent.click(screen.getAllByRole("button", { name: /Undock to New Window/i })[0]);
    expect(gateway.undockPaneToNewWindow).toHaveBeenCalledTimes(1);
  });

  it("renders Dock Back to Main Window banner on detached windows and triggers redock", () => {
    const gateway: WorkspaceSessionGateway = {
      undockPaneToNewWindow: vi.fn().mockResolvedValue({ windowId: "undock-2" }),
      redockWindowToMain: vi.fn().mockResolvedValue(undefined),
    };

    render(
      <WorkspaceLayout
        windowId="undock-notes"
        isDetachedWindow={true}
        mindName="Work Mind"
        mindPath="/minds/work"
        initialPanes={[
          {
            paneId: "pane-detached",
            tabs: [
              {
                tabId: "t-det",
                uri: "Projects/Detached.md",
                title: "Detached.md",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
        statusBar={{
          saveState: "saved",
          syncStatus: { state: "disabled", label: "Local Only" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
        gateway={gateway}
      />,
    );

    const redockBtn = screen.getByRole("button", { name: /Dock Back to Main Window/i });
    expect(redockBtn).toBeInTheDocument();
    fireEvent.click(redockBtn);
    expect(gateway.redockWindowToMain).toHaveBeenCalledWith("undock-notes");
  });
});
