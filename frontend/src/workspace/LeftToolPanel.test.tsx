import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import {
  LeftToolPanel,
  clampDrawerWidth,
  type LeftToolPanelState,
} from "./LeftToolPanel";

describe("LeftToolPanel — 44px Activity Rail & Collapsible Resizable Drawer", () => {
  it("clamps drawer width strictly to 240–400px", () => {
    expect(clampDrawerWidth(100)).toBe(240);
    expect(clampDrawerWidth(300)).toBe(300);
    expect(clampDrawerWidth(600)).toBe(400);
  });

  it("renders all 8 rail icons, collapses when clicking active icon, and re-expands when clicked again", () => {
    const onOpenUri = vi.fn();
    function Harness() {
      const [state, setState] = useState<LeftToolPanelState>({
        expanded: true,
        drawerWidth: 260,
        activeTool: "explorer",
        expandedFolders: ["Projects"],
        todoFilterState: { groupBy: "category", filterMode: "open" },
        backlinksDrawerOpen: false,
        historyDrawerOpen: false,
      });
      return (
        <LeftToolPanel
          mindName="Work Mind"
          state={state}
          files={[
            { path: "Projects/Project-Alpha.md", name: "Project-Alpha.md" },
            { path: "events", name: "events/", isDir: true, isProtectedEvents: true },
          ]}
          openTodoCount={4}
          onChange={setState}
          onOpenUri={onOpenUri}
        />
      );
    }

    render(<Harness />);

    // Verify all 8 Activity Rail icons exist
    for (const toolLabel of [
      "Explorer",
      "Calendar",
      "Todos",
      "Search",
      "History",
      "Recorder",
      "AI",
      "Settings",
    ]) {
      expect(screen.getByRole("button", { name: new RegExp(toolLabel, "i") })).toBeInTheDocument();
    }

    // Drawer initially expanded showing Explorer items
    expect(screen.getByTestId("left-tool-drawer")).toBeInTheDocument();
    fireEvent.click(screen.getByText("Project-Alpha.md"));
    expect(onOpenUri).toHaveBeenCalledWith("Projects/Project-Alpha.md", "Project-Alpha.md");

    // Clicking active Explorer icon collapses down to just the 44px rail
    fireEvent.click(screen.getByRole("button", { name: /Explorer/i }));
    expect(screen.queryByTestId("left-tool-drawer")).not.toBeInTheDocument();

    // Clicking Explorer again re-expands the drawer
    fireEvent.click(screen.getByRole("button", { name: /Explorer/i }));
    expect(screen.getByTestId("left-tool-drawer")).toBeInTheDocument();
  });

  describe("calendar daily-note shortcut", () => {
    const baseState: LeftToolPanelState = {
      expanded: true,
      drawerWidth: 260,
      activeTool: "calendar",
      expandedFolders: [],
      todoFilterState: {},
      backlinksDrawerOpen: false,
      historyDrawerOpen: false,
    };

    it("opens the daily note for the injected todayDate", () => {
      const onOpenUri = vi.fn();
      render(<LeftToolPanel mindName="M" state={baseState} todayDate="2031-02-03" onChange={vi.fn()} onOpenUri={onOpenUri} />);
      fireEvent.click(screen.getByRole("button", { name: /2031-02-03|today/i }));
      expect(onOpenUri).toHaveBeenCalledWith("daily://2031-02-03", "2031-02-03");
    });

    it("defaults to today's local date, zero-padded", () => {
      vi.useFakeTimers();
      try {
        vi.setSystemTime(new Date(2030, 0, 5, 23, 30)); // local Jan 5, 2030
        const onOpenUri = vi.fn();
        render(<LeftToolPanel mindName="M" state={baseState} onChange={vi.fn()} onOpenUri={onOpenUri} />);
        fireEvent.click(screen.getByRole("button", { name: /2030-01-05|today/i }));
        expect(onOpenUri).toHaveBeenCalledWith("daily://2030-01-05", "2030-01-05");
      } finally {
        vi.useRealTimers();
      }
    });
  });

  it("removes window drag listeners when unmounted mid-resize", () => {
    const onChange = vi.fn();
    const state: LeftToolPanelState = {
      expanded: true,
      drawerWidth: 260,
      activeTool: "explorer",
      expandedFolders: [],
      todoFilterState: {},
      backlinksDrawerOpen: false,
      historyDrawerOpen: false,
    };
    const { unmount } = render(<LeftToolPanel mindName="M" state={state} onChange={onChange} />);
    fireEvent.mouseDown(screen.getByRole("separator", { name: /Resize Left Drawer/i }), { clientX: 100 });
    const remove = vi.spyOn(window, "removeEventListener");
    unmount();
    expect(remove).toHaveBeenCalledWith("mousemove", expect.any(Function));
    expect(remove).toHaveBeenCalledWith("mouseup", expect.any(Function));
    fireEvent.mouseMove(window, { clientX: 150 });
    expect(onChange).not.toHaveBeenCalled();
    remove.mockRestore();
  });

  it("nests files inside folders and hides children when folder is collapsed", () => {
    function Harness() {
      const [state, setState] = useState<LeftToolPanelState>({
        expanded: true,
        drawerWidth: 260,
        activeTool: "explorer",
        expandedFolders: [],
        todoFilterState: {},
        backlinksDrawerOpen: false,
        historyDrawerOpen: false,
      });
      return (
        <LeftToolPanel
          mindName="Work Mind"
          state={state}
          files={[
            { path: "people", name: "people", isDir: true },
            { path: "people/alice.md", name: "alice.md", isDir: false },
            { path: "inbox.md", name: "inbox.md", isDir: false },
          ]}
          onChange={setState}
        />
      );
    }

    render(<Harness />);

    expect(screen.getByText("people")).toBeInTheDocument();
    expect(screen.getByText("inbox.md")).toBeInTheDocument();
    expect(screen.queryByText("alice.md")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /people/i }));
    expect(screen.getByText("alice.md")).toBeInTheDocument();
  });

  it("invokes onOpenMigrationWizard from Settings", () => {
    const onOpenMigrationWizard = vi.fn();
    render(
      <LeftToolPanel
        mindName="Work Mind"
        state={{
          expanded: true,
          drawerWidth: 260,
          activeTool: "settings",
          expandedFolders: [],
          todoFilterState: {},
          backlinksDrawerOpen: false,
          historyDrawerOpen: false,
        }}
        onChange={vi.fn()}
        onOpenMigrationWizard={onOpenMigrationWizard}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Import Obsidian Vault/i }));
    expect(onOpenMigrationWizard).toHaveBeenCalledTimes(1);
  });

  it("invokes onOpenSyncSettings from Settings", () => {
    const onOpenSyncSettings = vi.fn();
    render(
      <LeftToolPanel
        mindName="Work Mind"
        state={{
          expanded: true,
          drawerWidth: 260,
          activeTool: "settings",
          expandedFolders: [],
          todoFilterState: {},
          backlinksDrawerOpen: false,
          historyDrawerOpen: false,
        }}
        onChange={vi.fn()}
        onOpenSyncSettings={onOpenSyncSettings}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Cloud Sync & E2EE/i }));
    expect(onOpenSyncSettings).toHaveBeenCalledTimes(1);
  });

  it("renders pluginRailPanels and switches activeTool to plugin:<id>", () => {
    const onChange = vi.fn();
    render(
      <LeftToolPanel
        mindName="Work Mind"
        state={{
          expanded: true,
          drawerWidth: 260,
          activeTool: "plugin:graph",
          expandedFolders: [],
          todoFilterState: {},
          backlinksDrawerOpen: false,
          historyDrawerOpen: false,
        }}
        onChange={onChange}
        pluginRailPanels={[
          { id: "graph", label: "Graph View", render: () => <div>Graph Canvas</div> },
        ]}
      />,
    );

    expect(screen.getByRole("button", { name: "Graph View" })).toBeInTheDocument();
    expect(screen.getByText("Graph Canvas")).toBeInTheDocument();
    expect(screen.queryByText(/Active tool:/i)).not.toBeInTheDocument();
  });
});
