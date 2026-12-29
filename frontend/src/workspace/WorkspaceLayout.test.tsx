import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  WorkspaceLayout,
  type RefactorMovedPayload,
  type WorkspaceSessionGateway,
} from "./WorkspaceLayout";

describe("WorkspaceLayout — Dockview Multi-Pane Shell, Pinning, Tear-Out, Re-Dock & Live Rename", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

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

    // Switch to Explorer, expand folders, and open two files -> both tabs remain open (strict new-tab rule)
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(screen.getByRole("button", { name: /Projects/i }));
    fireEvent.click(screen.getByRole("button", { name: /People/i }));
    fireEvent.click(screen.getByText("Project-Alpha.md"));
    fireEvent.click(screen.getByText("Sara.md"));

    expect(screen.getByTestId("workspace-tab-Projects/Project-Alpha.md")).toBeInTheDocument();
    expect(screen.getByTestId("workspace-tab-People/Sara.md")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Pin Sara$/i })).not.toBeInTheDocument();

    // Right-click Sara tab -> click Pin -> moves left of unpinned Project-Alpha and pin icon replaces close button
    fireEvent.contextMenu(screen.getByTestId("workspace-tab-People/Sara.md"));
    expect(screen.getByRole("menu", { name: /Tab actions/i })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("menuitem", { name: /^Pin$/i }));
    expect(screen.queryByRole("button", { name: /^Close Sara$/i })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^Unpin Sara$/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^Close Project-Alpha$/i })).toBeInTheDocument();

    // Emit live refactor.moved event -> Sara tab updates to Coworkers/Sara-Chen.md while staying pinned
    act(() => {
      moveListener?.({ oldPath: "People/Sara.md", newPath: "Coworkers/Sara-Chen.md" });
    });
    expect(screen.getByTestId("workspace-tab-Coworkers/Sara-Chen.md")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Close Sara-Chen$/i })).not.toBeInTheDocument();

    // Close Unpinned Tabs removes Project-Alpha.md while preserving pinned Sara-Chen.md
    fireEvent.contextMenu(screen.getByTestId("workspace-tab-Coworkers/Sara-Chen.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /Close Unpinned Tabs/i }));
    expect(screen.queryByTestId("workspace-tab-Projects/Project-Alpha.md")).not.toBeInTheDocument();
    expect(screen.getByTestId("workspace-tab-Coworkers/Sara-Chen.md")).toBeInTheDocument();

    // Split Right creates a second pane in the multi-pane workspace grid
    fireEvent.contextMenu(screen.getByTestId("workspace-tab-Coworkers/Sara-Chen.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /Split Right/i }));
    expect(screen.getByTestId("workspace-pane-pane-split-1")).toBeInTheDocument();

    // Undock active pane to new window
    fireEvent.contextMenu(screen.getByTestId("workspace-tab-Coworkers/Sara-Chen.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /Undock to New Window/i }));
    await waitFor(() => {
      expect(gateway.undockPaneToNewWindow).toHaveBeenCalledTimes(1);
    });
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

    const redockBtn = screen.getByRole("button", { name: /Move to Main Window/i });
    expect(redockBtn).toBeInTheDocument();
    expect(redockBtn.textContent?.trim()).toBe("");
    expect(screen.getByTestId("secondary-window-banner")).toHaveTextContent(/Secondary Window/i);
    fireEvent.click(redockBtn);
    expect(gateway.redockWindowToMain).toHaveBeenCalledWith("undock-notes");
  });

  it("supports merging into another secondary window, moving a single tab, hiding Undock on a lone detached tab, and rendering menu separators", async () => {
    let redockListener: Parameters<NonNullable<WorkspaceSessionGateway["subscribeWindowRedocked"]>>[0] | null =
      null;

    const gateway: WorkspaceSessionGateway = {
      undockPaneToNewWindow: vi.fn().mockResolvedValue({ windowId: "undock-3" }),
      redockWindowToMain: vi.fn().mockResolvedValue(undefined),
      mergeWindows: vi.fn().mockResolvedValue(undefined),
      moveTabToWindow: vi.fn().mockResolvedValue(undefined),
      listOpenWindows: vi.fn().mockResolvedValue([
        { windowId: "main", isPrimary: true, activeTabTitle: "Main Note", tabCount: 1 },
        { windowId: "undock-1", isPrimary: false, activeTabTitle: "Alpha", tabCount: 1 },
        { windowId: "undock-2", isPrimary: false, activeTabTitle: "Beta", tabCount: 1 },
      ]),
      subscribeWindowRedocked: (cb) => {
        redockListener = cb;
        return () => {
          redockListener = null;
        };
      },
    };

    render(
      <WorkspaceLayout
        windowId="undock-1"
        mindName="Brain Dump"
        mindPath="/minds/demo"
        files={[
          { path: "Alpha.md", name: "Alpha.md" },
          { path: "Beta.md", name: "Beta.md" },
        ]}
        initialPanes={[
          {
            paneId: "pane-left",
            tabs: [
              {
                tabId: "tab-alpha",
                uri: "Alpha.md",
                title: "Alpha",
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

    // 1. Merge into Window button appears in detached banner and lists undock-2 ("Beta")
    const mergeBtn = await screen.findByRole("button", { name: /Merge into Window/i });
    fireEvent.click(mergeBtn);
    const mergeTarget = await screen.findByRole("menuitem", { name: /Beta/i });
    fireEvent.click(mergeTarget);
    expect(gateway.mergeWindows).toHaveBeenCalledWith("undock-1", "undock-2");

    // 2. Lone detached tab hides "Undock to New Window" and renders menu separators + Move to Window items
    fireEvent.contextMenu(screen.getByTestId("workspace-tab-Alpha.md"));
    expect(screen.queryByRole("menuitem", { name: /Undock to New Window/i })).not.toBeInTheDocument();
    expect(screen.getAllByRole("separator").length).toBeGreaterThanOrEqual(2);
    const moveToBeta = screen.getByRole("menuitem", { name: /Move to Beta/i });
    fireEvent.click(moveToBeta);
    expect(gateway.moveTabToWindow).toHaveBeenCalledWith("undock-1", "pane-left", "tab-alpha", "undock-2");
    await waitFor(() => {
      expect(screen.queryByTestId("workspace-tab-Alpha.md")).not.toBeInTheDocument();
    });

    // 3. Secondary window receives live workspace.window.redocked targeted at undock-1
    act(() => {
      redockListener?.({
        closedWindowId: "undock-2",
        targetWindowId: "undock-1",
        mainLayout: {
          windowId: "undock-1",
          panes: [
            {
              paneId: "pane-left",
              tabs: [
                {
                  tabId: "tab-alpha",
                  uri: "Alpha.md",
                  title: "Alpha",
                  pinned: false,
                  isActive: false,
                  cursor: { line: 1, column: 1 },
                  scrollTop: 0,
                  foldedRanges: [],
                  viewer: {},
                },
                {
                  tabId: "tab-beta",
                  uri: "Beta.md",
                  title: "Beta",
                  pinned: false,
                  isActive: true,
                  cursor: { line: 1, column: 1 },
                  scrollTop: 0,
                  foldedRanges: [],
                  viewer: {},
                },
              ],
            },
          ],
        },
      });
    });

    expect(await screen.findByTestId("workspace-tab-Beta.md")).toBeInTheDocument();

    // 4. Now with 2 tabs in the detached window, "Undock to New Window" IS shown in the tab menu
    fireEvent.contextMenu(screen.getByTestId("workspace-tab-Beta.md"));
    expect(screen.getByRole("menuitem", { name: /Undock to New Window/i })).toBeInTheDocument();
  });

  it("supports global daily-driver keyboard shortcuts (Ctrl+P, Ctrl+Tab, Ctrl+W, Ctrl+\\, Ctrl+B, Ctrl+N, Ctrl+,)", () => {
    const onOpenPreferences = vi.fn();
    render(
      <WorkspaceLayout
        mindName="Brain Dump"
        mindPath="/minds/shortcuts"
        files={[
          { path: "Alpha.md", name: "Alpha.md" },
          { path: "Beta.md", name: "Beta.md" },
        ]}
        initialPanes={[
          {
            paneId: "pane-left",
            tabs: [
              {
                tabId: "tab-alpha",
                uri: "Alpha.md",
                title: "Alpha",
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
        onCreateNote={vi.fn()}
        onOpenPreferences={onOpenPreferences}
        statusBar={{
          saveState: "saved",
          syncStatus: { state: "disabled", label: "Local Only" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    // Ctrl+P opens Quick Switcher and opens Beta.md
    fireEvent.keyDown(window, { key: "p", ctrlKey: true });
    const input = screen.getByLabelText("Quick Switcher Query");
    fireEvent.change(input, { target: { value: "Beta" } });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(screen.getByTestId("workspace-tab-Beta.md")).toBeInTheDocument();

    // Ctrl+Tab cycles back to Alpha.md and again to Beta.md even if child editor stops bubble propagation
    const paneBody = screen.getByTestId("workspace-pane-body-pane-left");
    const editorHost = document.createElement("div");
    editorHost.tabIndex = 0;
    editorHost.addEventListener("keydown", (ev) => ev.stopPropagation());
    paneBody.appendChild(editorHost);
    editorHost.focus();

    fireEvent.keyDown(editorHost, { key: "Tab", ctrlKey: true });
    expect(screen.getByTestId("workspace-tab-Alpha.md")).toHaveAttribute("aria-selected", "true");
    fireEvent.keyDown(editorHost, { key: "Tab", ctrlKey: true });
    expect(screen.getByTestId("workspace-tab-Beta.md")).toHaveAttribute("aria-selected", "true");
    fireEvent.keyDown(editorHost, { key: "Tab", ctrlKey: true, shiftKey: true });
    expect(screen.getByTestId("workspace-tab-Alpha.md")).toHaveAttribute("aria-selected", "true");
    // Linux X11/GTK emits ISO_Left_Tab for Ctrl+Shift+Tab
    fireEvent.keyDown(editorHost, { key: "ISO_Left_Tab", code: "Tab", ctrlKey: true, shiftKey: true });
    expect(screen.getByTestId("workspace-tab-Beta.md")).toHaveAttribute("aria-selected", "true");
    // Ctrl+PageUp / Ctrl+PageDown also cycle tabs without GTK focus conflicts
    fireEvent.keyDown(editorHost, { key: "PageUp", ctrlKey: true });
    expect(screen.getByTestId("workspace-tab-Alpha.md")).toHaveAttribute("aria-selected", "true");

    // Clicking anywhere on the outer tab element (e.g. upper padding area) activates it
    fireEvent.click(screen.getByTestId("workspace-tab-Beta.md"));
    expect(screen.getByTestId("workspace-tab-Beta.md")).toHaveAttribute("aria-selected", "true");
    fireEvent.click(screen.getByTestId("workspace-tab-Alpha.md"));
    expect(screen.getByTestId("workspace-tab-Alpha.md")).toHaveAttribute("aria-selected", "true");
    fireEvent.keyDown(editorHost, { key: "PageDown", ctrlKey: true });
    expect(screen.getByTestId("workspace-tab-Beta.md")).toHaveAttribute("aria-selected", "true");
    fireEvent.keyDown(editorHost, { key: "PageUp", ctrlKey: true });
    expect(screen.getByTestId("workspace-tab-Alpha.md")).toHaveAttribute("aria-selected", "true");

    // Clicking anywhere on the outer tab element (e.g. upper padding area) activates it
    fireEvent.click(screen.getByTestId("workspace-tab-Beta.md"));
    expect(screen.getByTestId("workspace-tab-Beta.md")).toHaveAttribute("aria-selected", "true");
    fireEvent.click(screen.getByTestId("workspace-tab-Alpha.md"));
    expect(screen.getByTestId("workspace-tab-Alpha.md")).toHaveAttribute("aria-selected", "true");

    // Ctrl+\ splits pane horizontally (moves active tab Alpha.md into new split pane)
    fireEvent.keyDown(window, { key: "\\", ctrlKey: true });
    expect(screen.getAllByTestId(/^workspace-pane-pane-/).length).toBe(2);

    // Ctrl+W closes active unpinned tab
    fireEvent.keyDown(window, { key: "w", ctrlKey: true });
    expect(screen.queryByTestId("workspace-tab-Alpha.md")).not.toBeInTheDocument();

    // Ctrl+B toggles left tool panel drawer
    const calendarTab = screen.getByRole("button", { name: /^Calendar$/i });
    expect(calendarTab).toHaveAttribute("aria-pressed", "true");
    fireEvent.keyDown(window, { key: "b", ctrlKey: true });
    expect(calendarTab).toHaveAttribute("aria-pressed", "false");

    // Ctrl+, opens Preferences
    fireEvent.keyDown(window, { key: ",", ctrlKey: true });
    expect(onOpenPreferences).toHaveBeenCalledTimes(1);

    // Ctrl+N opens New Note modal
    fireEvent.keyDown(window, { key: "n", ctrlKey: true });
    expect(screen.getByLabelText("Note path")).toBeInTheDocument();
  });

  it("supports Ctrl+Shift+F (global search), Ctrl+Shift+N (Quick Capture), Ctrl+1..9, and Ctrl+/ (Shortcuts)", () => {
    const onOpenQuickCapture = vi.fn();
    render(
      <WorkspaceLayout
        mindName="Brain Dump"
        mindPath="/minds/more-shortcuts"
        files={[
          { path: "Alpha.md", name: "Alpha.md" },
          { path: "Beta.md", name: "Beta.md" },
        ]}
        initialPanes={[
          {
            paneId: "pane-left",
            tabs: [
              {
                tabId: "tab-alpha",
                uri: "Alpha.md",
                title: "Alpha",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
              {
                tabId: "tab-beta",
                uri: "Beta.md",
                title: "Beta",
                pinned: false,
                isActive: false,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
        onOpenQuickCapture={onOpenQuickCapture}
        statusBar={{
          saveState: "saved",
          syncStatus: { state: "disabled", label: "Local Only" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    // Ctrl+2 jumps to 2nd tab
    fireEvent.keyDown(window, { key: "2", ctrlKey: true });
    expect(screen.getByTestId("workspace-tab-Beta.md")).toHaveAttribute("aria-selected", "true");

    // Ctrl+1 jumps to 1st tab
    fireEvent.keyDown(window, { key: "1", ctrlKey: true });
    expect(screen.getByTestId("workspace-tab-Alpha.md")).toHaveAttribute("aria-selected", "true");

    // Ctrl+Shift+N triggers Quick Capture
    fireEvent.keyDown(window, { key: "N", ctrlKey: true, shiftKey: true });
    expect(onOpenQuickCapture).toHaveBeenCalledTimes(1);

    // Ctrl+Shift+F opens Search panel and focuses Search notes input
    fireEvent.keyDown(window, { key: "F", ctrlKey: true, shiftKey: true });
    const searchInput = screen.getByLabelText("Search notes");
    expect(searchInput).toBeInTheDocument();
    expect(document.activeElement).toBe(searchInput);

    // Ctrl+/ opens Keyboard Shortcuts modal
    fireEvent.keyDown(window, { key: "/", ctrlKey: true });
    expect(screen.getByRole("dialog", { name: /Keyboard Shortcuts/i })).toBeInTheDocument();
  });

  it("moves focus out of the background editor into modal dialogs immediately on open", async () => {
    render(
      <WorkspaceLayout
        mindName="Brain Dump"
        mindPath="/minds/focus"
        files={[{ path: "Alpha.md", name: "Alpha.md" }]}
        initialPanes={[
          {
            paneId: "pane-left",
            tabs: [
              {
                tabId: "tab-alpha",
                uri: "Alpha.md",
                title: "Alpha",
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
        onCreateNote={vi.fn()}
        onCreateFolder={vi.fn()}
        onDeleteFile={vi.fn()}
        statusBar={{
          saveState: "saved",
          syncStatus: { state: "disabled", label: "Local Only" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    const paneBody = screen.getByTestId("workspace-pane-body-pane-left");
    const editorHost = document.createElement("div");
    editorHost.tabIndex = 0;
    paneBody.appendChild(editorHost);

    // 1. New Note (Ctrl+N) steals focus from background editor immediately
    editorHost.focus();
    expect(document.activeElement).toBe(editorHost);
    fireEvent.keyDown(editorHost, { key: "n", ctrlKey: true });
    expect(document.activeElement).toBe(screen.getByLabelText("Note path"));
    fireEvent.click(screen.getByRole("button", { name: /Close New Note/i }));

    // 2. Quick Switcher (Ctrl+P) steals focus from background editor immediately
    editorHost.focus();
    fireEvent.keyDown(editorHost, { key: "p", ctrlKey: true });
    expect(document.activeElement).toBe(screen.getByLabelText("Quick Switcher Query"));
    fireEvent.keyDown(screen.getByLabelText("Quick Switcher Query"), { key: "Escape" });

    // 3. Delete File confirmation dialog (button-only dialog) blurs background editor immediately
    editorHost.focus();
    fireEvent.contextMenu(screen.getByTestId("workspace-tab-Alpha.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /^Delete$/i }));
    const deleteDialog = screen.getByRole("dialog", { name: /Delete/i });
    await waitFor(() => {
      expect(deleteDialog.contains(document.activeElement)).toBe(true);
    });
    expect(document.activeElement).not.toBe(editorHost);
  });

  describe("window operation failures", () => {
    const statusBar = {
      saveState: "saved" as const,
      syncStatus: { state: "synced" as const, label: "Synced" },
      openTodoCount: 0,
      assetTrashSummary: "Assets",
      formatStatus: { ok: true, message: "OK" },
    };
    const files = [{ path: "A.md", name: "A.md" }];

    it("shows an inline error and keeps the tabs when undocking rejects", async () => {
      const gateway: WorkspaceSessionGateway = {
        undockPaneToNewWindow: vi.fn().mockRejectedValue(new Error("window limit reached")),
        redockWindowToMain: vi.fn().mockResolvedValue(undefined),
      };
      render(<WorkspaceLayout mindName="M" mindPath="/m" files={files} statusBar={statusBar} gateway={gateway} />);
      fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
      fireEvent.click(screen.getByText("A.md"));
      fireEvent.contextMenu(screen.getByTestId("workspace-tab-A.md"));
      fireEvent.click(screen.getByRole("menuitem", { name: /Undock to New Window/i }));
      expect(await screen.findByRole("alertdialog")).toHaveTextContent(/undock.*window limit reached/i);
      expect(screen.getByTestId("workspace-tab-A.md")).toBeInTheDocument();
    });

    it("shows an inline error when redocking rejects, and can be dismissed", async () => {
      const gateway: WorkspaceSessionGateway = {
        undockPaneToNewWindow: vi.fn().mockResolvedValue({ windowId: "w" }),
        redockWindowToMain: vi.fn().mockRejectedValue(new Error("main window gone")),
      };
      render(<WorkspaceLayout isDetachedWindow windowId="w1" mindName="M" mindPath="/m" statusBar={statusBar} gateway={gateway} />);
      fireEvent.click(screen.getByRole("button", { name: /Move to Main Window/i }));
      expect(await screen.findByRole("alertdialog")).toHaveTextContent(/dock.*main window gone/i);
      fireEvent.click(screen.getByRole("button", { name: /Dismiss/i }));
      expect(screen.queryByRole("alertdialog")).toBeNull();
    });

    it("shows an inline error when saving the workspace session rejects", async () => {
      const gateway: WorkspaceSessionGateway = {
        undockPaneToNewWindow: vi.fn().mockResolvedValue({ windowId: "w" }),
        redockWindowToMain: vi.fn().mockResolvedValue(undefined),
        saveWorkspaceSession: vi.fn().mockRejectedValue(new Error("disk full")),
      };
      render(<WorkspaceLayout mindName="M" mindPath="/m" statusBar={statusBar} gateway={gateway} />);
      expect(await screen.findByRole("alertdialog", {}, { timeout: 2000 })).toHaveTextContent(/save.*disk full/i);
    });
  });

  it("supports drag-and-drop tab reordering, vertical/horizontal splitting, mouse resizing, empty pane closing, and layout persistence", async () => {
    const statusBar = {
      saveState: "saved" as const,
      syncStatus: { state: "disabled" as const, label: "Local Only" },
      openTodoCount: 0,
      assetTrashSummary: "Assets: Clean",
      formatStatus: { ok: true, message: "Format OK" },
    };
    let persistedPayload: import("./WorkspaceLayout").PersistedMindWorkspacePayload | null = null;
    const gateway: WorkspaceSessionGateway = {
      undockPaneToNewWindow: vi.fn().mockResolvedValue({ windowId: "undock-1" }),
      redockWindowToMain: vi.fn().mockResolvedValue(undefined),
      saveWorkspaceSession: vi.fn(async (payload) => {
        persistedPayload = payload;
      }),
    };

    const { unmount } = render(
      <WorkspaceLayout
        windowId="main"
        mindName="Test Mind"
        mindPath="/minds/persist-test"
        files={[
          { path: "a.md", name: "a.md", isDir: false },
          { path: "b.md", name: "b.md", isDir: false },
          { path: "c.md", name: "c.md", isDir: false },
        ]}
        statusBar={statusBar}
        gateway={gateway}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(screen.getByText("a.md"));
    fireEvent.click(screen.getByText("b.md"));
    fireEvent.click(screen.getByText("c.md"));

    // Drag c.md onto a.md tab to reorder
    const tabC = screen.getByTestId("workspace-tab-c.md");
    const tabA = screen.getByTestId("workspace-tab-a.md");
    fireEvent.dragStart(tabC, { dataTransfer: { effectAllowed: "move", setData: vi.fn() } });
    fireEvent.dragOver(tabA, { preventDefault: vi.fn() });
    fireEvent.drop(tabA);
    fireEvent.dragEnd(tabC);

    const tabsBeforeSplit = screen.getAllByRole("tab").map((el) => el.getAttribute("data-testid"));
    expect(tabsBeforeSplit).toEqual([
      "workspace-tab-c.md",
      "workspace-tab-a.md",
      "workspace-tab-b.md",
    ]);

    // Drag b.md to the bottom edge of the pane content to split vertically
    const contentArea = screen.getByTestId("pane-drop-target-pane-main");
    vi.spyOn(contentArea, "getBoundingClientRect").mockReturnValue({
      left: 0,
      top: 0,
      width: 400,
      height: 400,
      right: 400,
      bottom: 400,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    const fireDragAt = (el: Element, type: string, clientX: number, clientY: number) => {
      const ev = new Event(type, { bubbles: true, cancelable: true });
      Object.defineProperty(ev, "clientX", { value: clientX });
      Object.defineProperty(ev, "clientY", { value: clientY });
      fireEvent(el, ev);
    };

    const tabB = screen.getByTestId("workspace-tab-b.md");
    fireEvent.dragStart(tabB, { dataTransfer: { effectAllowed: "move", setData: vi.fn() } });
    fireDragAt(contentArea, "dragover", 200, 380);
    expect(screen.getByTestId("pane-drop-overlay")).toHaveAttribute("data-drop-zone", "bottom");
    fireDragAt(contentArea, "drop", 200, 380);
    fireEvent.dragEnd(tabB);

    // Split separator exists (horizontal separator for vertical split) and resizes via mouse
    const splitSep = screen.getByRole("separator", { name: /Resize split/i });
    expect(splitSep).toHaveAttribute("aria-orientation", "horizontal");
    const splitContainer = splitSep.parentElement!;
    vi.spyOn(splitContainer, "getBoundingClientRect").mockReturnValue({
      left: 0,
      top: 0,
      width: 400,
      height: 400,
      right: 400,
      bottom: 400,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    fireEvent.mouseDown(splitSep, { clientX: 200, clientY: 200 });
    fireEvent.mouseMove(window, { clientX: 200, clientY: 280 });
    fireEvent.mouseUp(window);

    expect(splitContainer.firstElementChild).toHaveStyle({ flex: "0.7 1 0%" });

    // Wait for debounced saveWorkspaceSession, then unmount and remount with restored panes!
    await waitFor(
      () => {
        expect(persistedPayload).not.toBeNull();
        expect(persistedPayload?.panes.length).toBeGreaterThanOrEqual(2);
      },
      { timeout: 2000 },
    );
    unmount();
    render(
      <WorkspaceLayout
        windowId="main"
        mindName="Test Mind"
        mindPath="/minds/persist-test"
        initialPanes={persistedPayload!.panes}
        initialLayout={persistedPayload!.dockviewLayout}
        initialToolPanel={persistedPayload!.toolPanel}
        files={[
          { path: "a.md", name: "a.md", isDir: false },
          { path: "b.md", name: "b.md", isDir: false },
          { path: "c.md", name: "c.md", isDir: false },
        ]}
        statusBar={statusBar}
        gateway={gateway}
      />,
    );

    expect(screen.getByTestId("workspace-tab-b.md")).toBeInTheDocument();
    const restoredSplit = screen.getByRole("separator", { name: /Resize split/i }).parentElement!;
    expect(restoredSplit.firstElementChild).toHaveStyle({ flex: "0.7 1 0%" });

    // Close the only tab in the split pane -> closes the split pane automatically
    fireEvent.click(screen.getByRole("button", { name: /^Close b$/i }));
    expect(screen.queryByRole("separator", { name: /Resize split/i })).not.toBeInTheDocument();
  });

  it("supports unpinning via the pin icon to restore close button, and Delete via tab context menu confirmation", async () => {
    const onDeleteFile = vi.fn().mockResolvedValue(undefined);
    render(
      <WorkspaceLayout
        mindName="Test Mind"
        mindPath="/minds/delete-test"
        files={[{ path: "notes/idea.md", name: "idea.md" }]}
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "t1",
                uri: "notes/idea.md",
                title: "idea",
                pinned: true,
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
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
        onDeleteFile={onDeleteFile}
      />,
    );

    // Pinned tab shows Unpin pin icon instead of Close button
    expect(screen.queryByRole("button", { name: /^Close idea$/i })).not.toBeInTheDocument();
    const unpinBtn = screen.getByRole("button", { name: /^Unpin idea$/i });
    fireEvent.click(unpinBtn);
    // Unpinning restores Close button
    expect(screen.getByRole("button", { name: /^Close idea$/i })).toBeInTheDocument();

    // Right-click -> Delete -> confirmation dialog -> Cancel keeps file & tab
    fireEvent.contextMenu(screen.getByTestId("workspace-tab-notes/idea.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /^Delete$/i }));
    expect(screen.getByRole("dialog", { name: /Confirm Delete/i })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /^Cancel$/i }));
    expect(screen.queryByRole("dialog", { name: /Confirm Delete/i })).not.toBeInTheDocument();
    expect(onDeleteFile).not.toHaveBeenCalled();
    expect(screen.getByTestId("workspace-tab-notes/idea.md")).toBeInTheDocument();

    // Right-click -> Delete -> confirm Delete calls onDeleteFile and closes tab
    fireEvent.contextMenu(screen.getByTestId("workspace-tab-notes/idea.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /^Delete$/i }));
    fireEvent.click(screen.getByRole("button", { name: /^Delete$/i }));
    await waitFor(() => {
      expect(onDeleteFile).toHaveBeenCalledWith("notes/idea.md");
    });
    expect(screen.queryByTestId("workspace-tab-notes/idea.md")).not.toBeInTheDocument();
  });

  it("closes a pinned tab when its file is deleted via confirmation", async () => {
    const onDeleteFile = vi.fn().mockResolvedValue(undefined);
    render(
      <WorkspaceLayout
        mindName="Test Mind"
        mindPath="/minds/delete-pinned"
        files={[{ path: "notes/pinned.md", name: "pinned.md" }]}
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "t1",
                uri: "notes/pinned.md",
                title: "pinned",
                pinned: true,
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
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
        onDeleteFile={onDeleteFile}
      />,
    );

    fireEvent.contextMenu(screen.getByTestId("workspace-tab-notes/pinned.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /^Delete$/i }));
    fireEvent.click(screen.getByRole("button", { name: /^Delete$/i }));
    await waitFor(() => {
      expect(onDeleteFile).toHaveBeenCalledWith("notes/pinned.md");
    });
    expect(screen.queryByTestId("workspace-tab-notes/pinned.md")).not.toBeInTheDocument();
  });

  it("allows deleting files from Explorer and events from Calendar via right-click confirmation", async () => {
    const onDeleteFile = vi.fn().mockResolvedValue(undefined);
    render(
      <WorkspaceLayout
        mindName="Test Mind"
        mindPath="/minds/sidebar-delete"
        files={[
          { path: "notes/alpha.md", name: "alpha.md" },
          { path: "events/2026-12-01T10-00-00.md", name: "2026-12-01T10-00-00.md", title: "Standup" },
        ]}
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "t1",
                uri: "notes/alpha.md",
                title: "alpha",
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
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
        onDeleteFile={onDeleteFile}
      />,
    );

    // Switch to Explorer, expand notes, right-click alpha.md -> Delete -> confirm
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(screen.getByRole("button", { name: /notes/i }));
    fireEvent.contextMenu(screen.getByText("alpha.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /^Delete$/i }));
    expect(screen.getByRole("dialog", { name: /Confirm Delete/i })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /^Delete$/i }));
    await waitFor(() => {
      expect(onDeleteFile).toHaveBeenCalledWith("notes/alpha.md");
    });
    expect(screen.queryByTestId("workspace-tab-notes/alpha.md")).not.toBeInTheDocument();
  });

  it("supports renaming a note from the tab right-click context menu", async () => {
    const onRenameFile = vi.fn().mockResolvedValue(undefined);
    render(
      <WorkspaceLayout
        mindName="Test Mind"
        mindPath="/minds/rename-test"
        files={[{ path: "notes/idea.md", name: "idea.md" }]}
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "t1",
                uri: "notes/idea.md",
                title: "idea",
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
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
        onRenameFile={onRenameFile}
      />,
    );

    fireEvent.contextMenu(screen.getByTestId("workspace-tab-notes/idea.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /^Rename$/i }));
    expect(screen.getByRole("dialog", { name: /Rename File/i })).toBeInTheDocument();

    const input = screen.getByLabelText(/New file path/i) as HTMLInputElement;
    expect(input).toHaveFocus();
    expect(input.selectionStart).toBe(input.value.length);
    expect(input.selectionEnd).toBe(input.value.length);
    fireEvent.change(input, { target: { value: "notes/renamed-idea.md" } });
    fireEvent.click(screen.getByRole("button", { name: /^Rename$/i }));

    await waitFor(() => {
      expect(onRenameFile).toHaveBeenCalledWith("notes/idea.md", "notes/renamed-idea.md");
    });
    expect(screen.getByTestId("workspace-tab-notes/renamed-idea.md")).toBeInTheDocument();
  });

  it("remembers which side pane is open or whether it is closed across reloads", async () => {
    const statusBar = {
      saveState: "saved" as const,
      walActive: true,
      syncStatus: { state: "synced" as const, label: "Synced" },
      openTodoCount: 0,
      assetTrashSummary: "Assets: Clean",
      formatStatus: { ok: true, message: "Format OK" },
    };
    let persistedPayload: import("./WorkspaceLayout").PersistedMindWorkspacePayload | null = null;
    const gateway: WorkspaceSessionGateway = {
      undockPaneToNewWindow: vi.fn().mockResolvedValue({ windowId: "undock-1" }),
      redockWindowToMain: vi.fn().mockResolvedValue(undefined),
      saveWorkspaceSession: vi.fn(async (payload) => {
        persistedPayload = payload;
      }),
    };
    const { unmount } = render(
      <WorkspaceLayout
        windowId="main"
        mindName="Work Mind"
        mindPath="/minds/persist-side"
        files={[{ path: "notes/a.md", name: "a.md" }]}
        statusBar={statusBar}
        gateway={gateway}
      />,
    );

    // Default activeTool is calendar; switch to explorer
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    expect(screen.getByLabelText("explorer panel")).toBeInTheDocument();
    await waitFor(
      () => {
        expect(persistedPayload?.toolPanel.activeTool).toBe("explorer");
      },
      { timeout: 2000 },
    );
    unmount();

    const second = render(
      <WorkspaceLayout
        windowId="main"
        mindName="Work Mind"
        mindPath="/minds/persist-side"
        files={[{ path: "notes/a.md", name: "a.md" }]}
        initialToolPanel={persistedPayload!.toolPanel}
        statusBar={statusBar}
        gateway={gateway}
      />,
    );
    expect(screen.getByLabelText("explorer panel")).toBeInTheDocument();

    // Click Explorer again to close the side pane, then verify closed state persists
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    expect(screen.queryByLabelText("explorer panel")).not.toBeInTheDocument();
    await waitFor(
      () => {
        expect(persistedPayload?.toolPanel.expanded).toBe(false);
      },
      { timeout: 2000 },
    );
    second.unmount();

    render(
      <WorkspaceLayout
        windowId="main"
        mindName="Work Mind"
        mindPath="/minds/persist-side"
        files={[{ path: "notes/a.md", name: "a.md" }]}
        initialToolPanel={persistedPayload!.toolPanel}
        statusBar={statusBar}
        gateway={gateway}
      />,
    );
    expect(screen.queryByLabelText("explorer panel")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("calendar panel")).not.toBeInTheDocument();
  });

  it("moves the active tab on Split Pane Right and Split Pane Down instead of duplicating it", () => {
    render(
      <WorkspaceLayout
        mindName="Work Mind"
        mindPath="/minds/split-move"
        statusBar={{
          saveState: "saved",
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "t1",
                uri: "notes/First.md",
                title: "First",
                pinned: false,
                isActive: false,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
              {
                tabId: "t2",
                uri: "notes/Second.md",
                title: "Second",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
              {
                tabId: "t3",
                uri: "notes/Third.md",
                title: "Third",
                pinned: false,
                isActive: false,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    // Split Right moves active tab (Second.md) into pane-split-1 without duplicating it
    fireEvent.contextMenu(screen.getByTestId("workspace-tab-notes/Second.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /Split Right/i }));
    const split1 = screen.getByTestId("workspace-pane-pane-split-1");
    expect(split1).toBeInTheDocument();
    expect(screen.getAllByTestId("workspace-tab-notes/Second.md")).toHaveLength(1);
    expect(split1.querySelector('[data-testid="workspace-tab-notes/Second.md"]')).not.toBeNull();

    // Split Down on pane-main moves its now-active tab (Third.md) into a vertical split below pane-main
    fireEvent.contextMenu(screen.getByTestId("workspace-tab-notes/Third.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /Split Down/i }));
    const split2 = screen.getByTestId("workspace-pane-pane-split-2");
    expect(split2).toBeInTheDocument();
    expect(screen.getAllByTestId("workspace-tab-notes/Third.md")).toHaveLength(1);
    expect(split2.querySelector('[data-testid="workspace-tab-notes/Third.md"]')).not.toBeNull();
    expect(split2.closest('[data-split-direction="vertical"]')).not.toBeNull();
  });

  it("renames/reschedules an event from the tab right-click context menu via a popup dialog", async () => {
    const onRescheduleEvent = vi.fn().mockResolvedValue(undefined);
    render(
      <WorkspaceLayout
        mindName="Work Mind"
        mindPath="/minds/rename-event"
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "ev-1",
                uri: "events/2026-12-01T10-45-00.md",
                title: "2026-12-01 10:45",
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
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
        onRescheduleEvent={onRescheduleEvent}
      />,
    );

    fireEvent.contextMenu(screen.getByTestId("workspace-tab-events/2026-12-01T10-45-00.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /^Rename$/i }));
    expect(screen.getByRole("dialog", { name: /Rename Event/i })).toBeInTheDocument();

    const dateInput = screen.getByLabelText(/New event date/i) as HTMLInputElement;
    const timeInput = screen.getByLabelText(/New event time/i) as HTMLInputElement;
    expect(dateInput.value).toBe("2026-12-01");
    expect(timeInput.value).toBe("10:45");

    fireEvent.change(dateInput, { target: { value: "2026-12-02" } });
    fireEvent.change(timeInput, { target: { value: "14:15" } });
    fireEvent.click(screen.getByRole("button", { name: /^Rename$/i }));

    await waitFor(() => {
      expect(onRescheduleEvent).toHaveBeenCalledWith(
        "events/2026-12-01T10-45-00.md",
        "2026-12-02T14:15:00",
      );
    });
  });

  it("remembers and restores pane scroll position when switching between tabs", () => {
    render(
      <WorkspaceLayout
        mindName="Test Mind"
        mindPath="/minds/scroll-test"
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "t1",
                uri: "notes/one.md",
                title: "One",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
              {
                tabId: "t2",
                uri: "notes/two.md",
                title: "Two",
                pinned: false,
                isActive: false,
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
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    const paneBody = screen.getByTestId("workspace-pane-body-pane-1");
    paneBody.scrollTop = 320;
    fireEvent.scroll(paneBody);

    fireEvent.click(screen.getByRole("button", { name: "Two" }));
    expect(paneBody.scrollTop).toBe(0);

    fireEvent.click(screen.getByRole("button", { name: "One" }));
    expect(paneBody.scrollTop).toBe(320);
  });

  it("opens New Note as a popup modal that can be cancelled, and supports New Folder, Move/Rename, and Delete Folder", async () => {
    const onCreateNote = vi.fn().mockResolvedValue(undefined);
    const onCreateFolder = vi.fn().mockResolvedValue(undefined);
    const onDeleteFolder = vi.fn().mockResolvedValue(undefined);
    const onRenameFile = vi.fn().mockResolvedValue(undefined);

    render(
      <WorkspaceLayout
        mindName="Test Mind"
        mindPath="/minds/modal-test"
        files={[
          { path: "Projects", name: "Projects", isDir: true },
          { path: "Projects/Alpha.md", name: "Alpha.md" },
        ]}
        onCreateNote={onCreateNote}
        onCreateFolder={onCreateFolder}
        onDeleteFolder={onDeleteFolder}
        onRenameFile={onRenameFile}
        statusBar={{
          saveState: "saved",
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    // Clicking New Note opens a modal dialog (not top banner) and Cancel backs out
    fireEvent.click(screen.getByRole("button", { name: /^New Note$/i }));
    const newNoteDialog = screen.getByRole("dialog", { name: /^New Note$/i });
    expect(newNoteDialog).toBeInTheDocument();
    fireEvent.click(within(newNoteDialog).getByRole("button", { name: /^Cancel$/i }));
    expect(screen.queryByRole("dialog", { name: /^New Note$/i })).toBeNull();
    expect(onCreateNote).not.toHaveBeenCalled();

    // Open Explorer, create folder, move file, delete folder
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(screen.getByRole("button", { name: /^New Folder$/i }));
    const folderDialog = screen.getByRole("dialog", { name: /^New Folder$/i });
    fireEvent.change(within(folderDialog).getByLabelText(/Folder path/i), {
      target: { value: "Archive" },
    });
    fireEvent.click(within(folderDialog).getByRole("button", { name: /^Create$/i }));
    await waitFor(() => {
      expect(onCreateFolder).toHaveBeenCalledWith("Archive");
    });

    fireEvent.contextMenu(screen.getByRole("button", { name: /^Projects$/i }));
    fireEvent.click(screen.getByRole("menuitem", { name: /Delete Folder/i }));
    const deleteDialog = screen.getByRole("dialog", { name: /Delete Folder/i });
    fireEvent.click(within(deleteDialog).getByRole("button", { name: /^Delete$/i }));
    await waitFor(() => {
      expect(onDeleteFolder).toHaveBeenCalledWith("Projects");
    });
  });

  it("opens a folder-picker dialog on Move... and moves a file to the selected folder without typing", async () => {
    const onRenameFile = vi.fn().mockResolvedValue(undefined);

    render(
      <WorkspaceLayout
        mindName="Test Mind"
        mindPath="/minds/move-picker-test"
        files={[
          { path: "Projects", name: "Projects", isDir: true },
          { path: "Projects/Alpha.md", name: "Alpha.md" },
          { path: "Archive", name: "Archive", isDir: true },
        ]}
        onRenameFile={onRenameFile}
        statusBar={{
          saveState: "saved",
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(screen.getByRole("button", { name: /^Projects$/i }));
    fireEvent.contextMenu(screen.getByRole("button", { name: /Alpha\.md/i }));
    fireEvent.click(screen.getByRole("menuitem", { name: /^Move\.\.\.$/i }));

    const moveDialog = screen.getByRole("dialog", { name: /Move to Folder/i });
    expect(moveDialog).toBeInTheDocument();
    fireEvent.click(within(moveDialog).getByRole("button", { name: /^Archive$/i }));
    fireEvent.click(within(moveDialog).getByRole("button", { name: /^Move$/i }));

    await waitFor(() => {
      expect(onRenameFile).toHaveBeenCalledWith("Projects/Alpha.md", "Archive/Alpha.md");
    });
  });

  it("opens the Rename dialog when right-clicking a file in Explorer and clicking Rename...", async () => {
    const onRenameFile = vi.fn().mockResolvedValue(undefined);

    render(
      <WorkspaceLayout
        mindName="Test Mind"
        mindPath="/minds/rename-explorer-test"
        files={[
          { path: "Projects", name: "Projects", isDir: true },
          { path: "Projects/Alpha.md", name: "Alpha.md" },
        ]}
        onRenameFile={onRenameFile}
        statusBar={{
          saveState: "saved",
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(screen.getByRole("button", { name: /^Projects$/i }));
    fireEvent.contextMenu(screen.getByRole("button", { name: /Alpha\.md/i }));
    fireEvent.click(screen.getByRole("menuitem", { name: /^Rename\.\.\.$/i }));

    const renameDialog = screen.getByRole("dialog", { name: /Rename File/i });
    const input = within(renameDialog).getByLabelText(/New file path/i);
    fireEvent.change(input, { target: { value: "Projects/Beta.md" } });
    fireEvent.click(within(renameDialog).getByRole("button", { name: /^Rename$/i }));

    await waitFor(() => {
      expect(onRenameFile).toHaveBeenCalledWith("Projects/Alpha.md", "Projects/Beta.md");
    });
  });

  it("shrinks tabs with ellipsis instead of wrapping and moves tab-row icons into the tab context menu", () => {
    render(
      <WorkspaceLayout
        mindName="Test Mind"
        mindPath="/minds/tab-shrink-test"
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "t1",
                uri: "notes/A-Very-Long-Note-Title-That-Should-Truncate.md",
                title: "A Very Long Note Title That Should Truncate",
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
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    // Tab row no longer renders Split/Undock/Backlinks/History/Close Unpinned buttons inline
    expect(screen.queryByRole("button", { name: /Split Pane/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /Undock to New Window/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /Toggle Backlinks Drawer/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /Toggle History Drawer/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /Close Unpinned Tabs/i })).toBeNull();

    const tabEl = screen.getByTestId("workspace-tab-notes/A-Very-Long-Note-Title-That-Should-Truncate.md");
    expect(tabEl.style.flexGrow).toBe("1");
    expect(tabEl.style.flexShrink).toBe("1");
    expect(tabEl.style.minWidth).toBe("48px");
    const titleBtn = within(tabEl).getByRole("button", {
      name: /^A Very Long Note Title That Should Truncate$/i,
    });
    expect(titleBtn.style.textOverflow).toBe("ellipsis");
    expect(titleBtn.style.whiteSpace).toBe("nowrap");
    expect(titleBtn.style.overflow).toBe("hidden");

    // All pane actions are available in the tab right-click context menu
    fireEvent.contextMenu(tabEl);
    expect(screen.getByRole("menuitem", { name: /Split Right/i })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /Split Down/i })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /Close Unpinned Tabs/i })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /Toggle Backlinks Drawer/i })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /Toggle History Drawer/i })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /Undock to New Window/i })).toBeInTheDocument();
  });

  it("removes left padding on the pane scroll container so there is no dead scroll margin next to gutters", () => {
    render(
      <WorkspaceLayout
        mindName="Test"
        mindPath="/tmp/test"
        files={[{ path: "notes/a.md", name: "a.md" }]}
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "t1",
                uri: "notes/a.md",
                title: "a",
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
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
        renderTabContent={() => <div data-testid="editor-slot">Editor</div>}
      />,
    );

    const scrollHost = screen.getByTestId("editor-slot").parentElement!;
    expect(scrollHost.style.paddingLeft).toBe("0px");
  });

  it("uses a single unified layout state model without mounting a redundant hidden createDockview host", async () => {
    const saveWorkspaceSession = vi.fn().mockResolvedValue(undefined);
    render(
      <WorkspaceLayout
        mindName="Work Mind"
        mindPath="/tmp/work-mind"
        gateway={{
          saveWorkspaceSession,
          undockPaneToNewWindow: vi.fn(),
          redockWindowToMain: vi.fn(),
        }}
        statusBar={{
          saveState: "saved",
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
        renderTabContent={() => <div>Editor</div>}
      />,
    );

    expect(screen.queryByTestId("dockview-engine-host")).not.toBeInTheDocument();

    await waitFor(() => {
      expect(saveWorkspaceSession).toHaveBeenCalled();
    });
    const lastCall = saveWorkspaceSession.mock.calls[saveWorkspaceSession.mock.calls.length - 1][0];
    expect(lastCall.dockviewLayout).toMatchObject({
      layoutTree: expect.any(Object),
      paneOrder: expect.any(Array),
    });
  });

  it("restores and persists per-tab scrollTop and flushes pending session saves on beforeunload", async () => {
    const saveWorkspaceSession = vi.fn().mockResolvedValue(undefined);
    render(
      <WorkspaceLayout
        mindName="Scroll Mind"
        mindPath="/tmp/scroll-mind"
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "tab-scroll-1",
                uri: "notes/Long.md",
                title: "Long",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 180,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
        gateway={{
          saveWorkspaceSession,
          undockPaneToNewWindow: vi.fn(),
          redockWindowToMain: vi.fn(),
        }}
        statusBar={{
          saveState: "saved",
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    const paneBody = screen.getByTestId("workspace-pane-body-pane-1");
    expect(paneBody.scrollTop).toBe(180);

    fireEvent.scroll(paneBody, { target: { scrollTop: 420 } });
    fireEvent(window, new Event("beforeunload"));

    expect(saveWorkspaceSession).toHaveBeenCalled();
    const lastCall = saveWorkspaceSession.mock.calls[saveWorkspaceSession.mock.calls.length - 1][0];
    expect(lastCall.panes[0].tabs[0].scrollTop).toBe(420);
  });

  it("flushes pending saves before undock and merges live workspace.window.redocked tabs", async () => {
    let redockListener:
      | ((ev: { closedWindowId: string; mainLayout: { windowId: string; panes: import("./tabModel").PaneTabState[] } }) => void)
      | null = null;
    const callOrder: string[] = [];
    const saveWorkspaceSession = vi.fn(async () => {
      callOrder.push("save");
    });
    const undockPaneToNewWindow = vi.fn(async () => {
      callOrder.push("undock");
      return { windowId: "undock-1" };
    });

    render(
      <WorkspaceLayout
        windowId="main"
        mindName="Multi"
        mindPath="/tmp/multi"
        files={[
          { path: "a.md", name: "a.md", isDir: false },
          { path: "b.md", name: "b.md", isDir: false },
        ]}
        gateway={{
          saveWorkspaceSession,
          undockPaneToNewWindow,
          redockWindowToMain: vi.fn().mockResolvedValue(undefined),
          subscribeWindowRedocked: (cb) => {
            redockListener = cb;
            return () => {
              redockListener = null;
            };
          },
        }}
        statusBar={{
          saveState: "saved",
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(await screen.findByRole("button", { name: /a\.md/i }));
    fireEvent.contextMenu(await screen.findByTestId("workspace-tab-a.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /Undock to New Window/i }));

    await waitFor(() => {
      expect(undockPaneToNewWindow).toHaveBeenCalled();
    });
    expect(callOrder.slice(0, 2)).toEqual(["save", "undock"]);

    // Simulate redock event from backend bringing b.md back into main
    act(() => {
      redockListener?.({
        closedWindowId: "undock-1",
        mainLayout: {
          windowId: "main",
          panes: [
            {
              paneId: "pane-1",
              tabs: [
                {
                  tabId: "tab-redocked-b",
                  uri: "b.md",
                  title: "b",
                  pinned: false,
                  isActive: true,
                  cursor: { line: 4, column: 2 },
                  scrollTop: 50,
                  foldedRanges: [],
                  viewer: {},
                },
              ],
            },
          ],
        },
      });
    });

    expect(await screen.findByTestId("workspace-tab-b.md")).toBeInTheDocument();
  });

  it("splits on the first tab drop even when pane-split-1 already exists and avoids dragleave flicker", () => {
    render(
      <WorkspaceLayout
        windowId="main"
        mindName="Split"
        mindPath="/tmp/split"
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "t1",
                uri: "a.md",
                title: "a",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
              {
                tabId: "t2",
                uri: "b.md",
                title: "b",
                pinned: false,
                isActive: false,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
          {
            paneId: "pane-split-1",
            tabs: [
              {
                tabId: "t3",
                uri: "c.md",
                title: "c",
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
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    const dropTarget = screen.getByTestId("pane-drop-target-pane-main");
    vi.spyOn(dropTarget, "getBoundingClientRect").mockReturnValue({
      left: 0,
      top: 0,
      right: 400,
      bottom: 400,
      width: 400,
      height: 400,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });

    const fireDragAt = (el: Element, type: string, clientX: number, clientY: number) => {
      const ev = new Event(type, { bubbles: true, cancelable: true });
      Object.defineProperty(ev, "clientX", { value: clientX });
      Object.defineProperty(ev, "clientY", { value: clientY });
      fireEvent(el, ev);
    };

    const tabB = screen.getByTestId("workspace-tab-b.md");
    fireEvent.dragStart(tabB, { dataTransfer: { effectAllowed: "move", setData: vi.fn() } });
    fireDragAt(dropTarget, "dragover", 380, 200);
    expect(screen.getByTestId("pane-drop-overlay")).toBeInTheDocument();

    // DragLeave with relatedTarget=null inside bounds must NOT clear the drop preview
    const dragLeaveEv = new Event("dragleave", { bubbles: true, cancelable: true });
    Object.defineProperties(dragLeaveEv, {
      relatedTarget: { value: null },
      clientX: { value: 360 },
      clientY: { value: 200 },
    });
    fireEvent(dropTarget, dragLeaveEv);
    expect(screen.getByTestId("pane-drop-overlay")).toBeInTheDocument();

    // First drop creates pane-split-2 cleanly instead of colliding with pane-split-1
    fireDragAt(dropTarget, "drop", 380, 200);
    fireEvent.dragEnd(tabB);
    expect(screen.getByTestId("workspace-pane-pane-split-2")).toBeInTheDocument();
  });

  it("closes the tab context menu when clicking another tab and undocks only the selected tab", async () => {
    const undockPaneToNewWindow = vi.fn().mockResolvedValue({ windowId: "undock-1" });
    render(
      <WorkspaceLayout
        windowId="main"
        mindName="Multi"
        mindPath="/tmp/multi"
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "tab-1",
                uri: "a.md",
                title: "a",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
              {
                tabId: "tab-2",
                uri: "b.md",
                title: "b",
                pinned: false,
                isActive: false,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
        gateway={{
          undockPaneToNewWindow,
          redockWindowToMain: vi.fn().mockResolvedValue(undefined),
        }}
        statusBar={{
          saveState: "saved",
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    // Right-click a.md, then click b.md tab button (which calls stopPropagation) -> menu closes
    fireEvent.contextMenu(screen.getByTestId("workspace-tab-a.md"));
    expect(screen.getByRole("menu", { name: /Tab actions/i })).toBeInTheDocument();
    fireEvent.pointerDown(screen.getByRole("button", { name: /^b$/i }));
    expect(screen.queryByRole("menu", { name: /Tab actions/i })).not.toBeInTheDocument();

    // Right-click b.md -> Undock to New Window -> moves ONLY b.md, leaving a.md in pane-1
    fireEvent.contextMenu(screen.getByTestId("workspace-tab-b.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /Undock to New Window/i }));

    await waitFor(() => {
      expect(undockPaneToNewWindow).toHaveBeenCalledTimes(1);
    });
    expect(undockPaneToNewWindow.mock.calls[0][0].tabs.map((t: { tabId: string }) => t.tabId)).toEqual(["tab-2"]);
    expect(screen.getByTestId("workspace-tab-a.md")).toBeInTheDocument();
    expect(screen.queryByTestId("workspace-tab-b.md")).not.toBeInTheDocument();
  });

  it("shows the event Title on mouseover for event tabs instead of repeating the date and time", () => {
    render(
      <WorkspaceLayout
        windowId="main"
        mindName="Events"
        mindPath="/tmp/events"
        timeFormat="12h"
        files={[
          {
            path: "events/2026-12-01T14-50-00.md",
            name: "2026-12-01T14-50-00.md",
            isDir: false,
            title: "Architecture Review",
          },
          {
            path: "Notes/Design.md",
            name: "Design.md",
            isDir: false,
            title: "Design",
          },
        ]}
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "t-event",
                uri: "events/2026-12-01T14-50-00.md",
                title: "2026-12-01 2:50 PM",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
              {
                tabId: "t-note",
                uri: "Notes/Design.md",
                title: "Design",
                pinned: false,
                isActive: false,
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
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    const eventTab = screen.getByTestId("workspace-tab-events/2026-12-01T14-50-00.md");
    const eventTabButton = within(eventTab).getByRole("button", { name: "2026-12-01 2:50 PM" });
    expect(eventTabButton).toHaveAttribute("title", "Architecture Review");

    const noteTab = screen.getByTestId("workspace-tab-Notes/Design.md");
    const noteTabButton = within(noteTab).getByRole("button", { name: "Design" });
    expect(noteTabButton).toHaveAttribute("title", "Design");
  });

  it("focuses the pane content rather than the tab button when a tab is opened or selected", async () => {
    render(
      <WorkspaceLayout
        windowId="main"
        mindName="Focus"
        mindPath="/tmp/focus"
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "t1",
                uri: "a.md",
                title: "A",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
              {
                tabId: "t2",
                uri: "b.md",
                title: "B",
                pinned: false,
                isActive: false,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
        renderTabContent={(tab, controls) => (
          <div>
            <button type="button" onClick={() => controls?.openUri("c.md", "C")}>
              Open C
            </button>
            <div key={tab.uri} className="cm-content" contentEditable suppressContentEditableWarning>
              {`Content for ${tab.uri}`}
            </div>
          </div>
        )}
        statusBar={{
          saveState: "saved",
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    const bTabButton = within(screen.getByTestId("workspace-tab-b.md")).getByRole("button", { name: "B" });
    await waitFor(() => {
      expect(document.activeElement).toBe(screen.getByText("Content for a.md"));
    });

    bTabButton.focus();
    fireEvent.click(bTabButton);

    await waitFor(() => {
      const bContent = screen.getByText("Content for b.md");
      expect(document.activeElement).toBe(bContent);
      expect(document.activeElement).not.toBe(bTabButton);
    });

    fireEvent.click(screen.getByRole("button", { name: "Open C" }));

    await waitFor(() => {
      const cContent = screen.getByText("Content for c.md");
      expect(document.activeElement).toBe(cContent);
    });
  });

  it("closes all other tabs including other pinned tabs via Close All But This in the tab context menu", () => {
    const onTabClosed = vi.fn();
    render(
      <WorkspaceLayout
        windowId="main"
        mindName="CloseOthers"
        mindPath="/tmp/closeothers"
        onTabClosed={onTabClosed}
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "t1",
                uri: "pinned.md",
                title: "Pinned",
                pinned: true,
                isActive: false,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
              {
                tabId: "t2",
                uri: "keep.md",
                title: "Keep",
                pinned: false,
                isActive: false,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
              {
                tabId: "t3",
                uri: "other.md",
                title: "Other",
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
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    fireEvent.contextMenu(screen.getByTestId("workspace-tab-keep.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /Close All But This/i }));

    expect(screen.getByTestId("workspace-tab-keep.md")).toBeInTheDocument();
    expect(screen.queryByTestId("workspace-tab-pinned.md")).not.toBeInTheDocument();
    expect(screen.queryByTestId("workspace-tab-other.md")).not.toBeInTheDocument();
    expect(onTabClosed).toHaveBeenCalledWith("pinned.md");
    expect(onTabClosed).toHaveBeenCalledWith("other.md");
  });

  it("opens Merge Note Into modal from Explorer right-click and calls onMergeFile with selected target", async () => {
    const onMergeFile = vi.fn().mockResolvedValue(undefined);
    render(
      <WorkspaceLayout
        windowId="main"
        mindName="Merge"
        mindPath="/tmp/merge"
        files={[
          { path: "brad.md", name: "brad.md", isDir: false },
          { path: "people", name: "people", isDir: true },
          { path: "people/brad.md", name: "brad.md", isDir: false },
        ]}
        initialToolPanel={{ activeTool: "explorer", expanded: true, drawerWidth: 260, expandedFolders: ["people"] }}
        onMergeFile={onMergeFile}
        initialPanes={[{ paneId: "pane-main", tabs: [] }]}
        statusBar={{
          saveState: "saved",
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    const rootBrad = screen.getAllByText("brad.md")[1];
    fireEvent.contextMenu(rootBrad);
    fireEvent.click(screen.getByRole("menuitem", { name: /Merge Into\.\.\./i }));

    const dialog = screen.getByRole("dialog", { name: /Merge Note/i });
    fireEvent.click(within(dialog).getByRole("button", { name: /people\/brad\.md/i }));
    fireEvent.click(within(dialog).getByRole("button", { name: /^Merge$/i }));

    await waitFor(() => {
      expect(onMergeFile).toHaveBeenCalledWith("brad.md", "people/brad.md");
    });
  });

  it("flushes pending debounced workspace session save on unmount", () => {
    const saveWorkspaceSession = vi.fn().mockResolvedValue(undefined);
    const { unmount } = render(
      <WorkspaceLayout
        mindName="Test Mind"
        mindPath="/minds/unmount-flush"
        files={[{ path: "a.md", name: "a.md" }]}
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "t1",
                uri: "a.md",
                title: "A",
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
        gateway={{
          saveWorkspaceSession,
        } as never}
        statusBar={{
          saveState: "saved",
          walActive: true,
          syncStatus: { state: "synced", label: "Synced" },
          openTodoCount: 0,
          assetTrashSummary: "Assets: Clean",
          formatStatus: { ok: true, message: "Format OK" },
        }}
      />,
    );

    expect(saveWorkspaceSession).not.toHaveBeenCalled();
    unmount();
    expect(saveWorkspaceSession).toHaveBeenCalledTimes(1);
  });
});
