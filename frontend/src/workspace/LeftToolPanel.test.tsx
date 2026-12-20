import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import {
  LeftToolPanel,
  clampDrawerWidth,
  type LeftPanelSearchHit,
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

    // Verify all 8 Activity Rail icons exist and Calendar is the top (first) item
    const railButtons = screen.getByRole("navigation", { name: /Activity Rail/i }).querySelectorAll("button");
    expect(railButtons[0]).toHaveAttribute("aria-label", "Calendar");
    for (const toolLabel of [
      "Calendar",
      "Explorer",
      "Todos",
      "Search",
      "History",
      "Recorder",
      "AI",
      "Settings",
    ]) {
      expect(screen.getByRole("button", { name: new RegExp(toolLabel, "i") })).toBeInTheDocument();
    }

    // Drawer initially expanded showing Explorer items (excluding protected events/)
    expect(screen.getByTestId("left-tool-drawer")).toBeInTheDocument();
    expect(screen.queryByText("events/")).not.toBeInTheDocument();
    expect(screen.queryByText("events")).not.toBeInTheDocument();
    fireEvent.click(screen.getByText("Project-Alpha.md"));
    expect(onOpenUri).toHaveBeenCalledWith("Projects/Project-Alpha.md", "Project-Alpha.md");

    // Clicking active Explorer icon collapses down to just the 44px rail
    fireEvent.click(screen.getByRole("button", { name: /Explorer/i }));
    expect(screen.queryByTestId("left-tool-drawer")).not.toBeInTheDocument();

    // Clicking Explorer again re-expands the drawer
    fireEvent.click(screen.getByRole("button", { name: /Explorer/i }));
    expect(screen.getByTestId("left-tool-drawer")).toBeInTheDocument();
  });

  it("renders New Note and New Event at the top of the Activity Rail above a spacer without changing activeTool", () => {
    const onChange = vi.fn();
    const onNewNote = vi.fn();
    const onNewEvent = vi.fn();
    render(
      <LeftToolPanel
        mindName="Work Mind"
        state={{
          expanded: true,
          drawerWidth: 260,
          activeTool: "calendar",
          expandedFolders: [],
          todoFilterState: {},
          backlinksDrawerOpen: false,
          historyDrawerOpen: false,
        }}
        onChange={onChange}
        onNewNote={onNewNote}
        onNewEvent={onNewEvent}
      />,
    );

    const rail = screen.getByRole("navigation", { name: /Activity Rail/i });
    const railButtons = rail.querySelectorAll("button");
    expect(railButtons[0]).toHaveAttribute("aria-label", "New Event");
    expect(railButtons[1]).toHaveAttribute("aria-label", "New Note");
    expect(railButtons[2]).toHaveAttribute("aria-label", "Calendar");
    expect(screen.getByTestId("rail-actions-spacer")).toBeInTheDocument();

    fireEvent.click(railButtons[0]);
    expect(onNewEvent).toHaveBeenCalledTimes(1);
    fireEvent.click(railButtons[1]);
    expect(onNewNote).toHaveBeenCalledTimes(1);
    expect(onChange).not.toHaveBeenCalled();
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
      render(
        <LeftToolPanel
          mindName="M"
          state={baseState}
          todayDate="2031-02-03"
          files={[{ path: "events/2031-02-03T09-00-00.md", name: "2031-02-03T09-00-00.md", isDir: false }]}
          onChange={vi.fn()}
          onOpenUri={onOpenUri}
        />,
      );
      fireEvent.click(screen.getByRole("button", { name: /Open Daily Note \(2031-02-03\)/i }));
      expect(onOpenUri).toHaveBeenCalledWith("daily://2031-02-03", "2031-02-03");
      const dayCell = screen.getByTestId("calendar-day-2031-02-10");
      expect(dayCell.style.fontWeight).toBe("600");
      expect(dayCell.style.fontSize).toBe("1em");
    });

    it("defaults to today's local date, zero-padded", () => {
      vi.useFakeTimers();
      try {
        vi.setSystemTime(new Date(2030, 0, 5, 23, 30)); // local Jan 5, 2030
        const onOpenUri = vi.fn();
        render(
          <LeftToolPanel
            mindName="M"
            state={baseState}
            files={[{ path: "events/2030-01-05T09-00-00.md", name: "2030-01-05T09-00-00.md", isDir: false }]}
            onChange={vi.fn()}
            onOpenUri={onOpenUri}
          />,
        );
        fireEvent.click(screen.getByRole("button", { name: /Open Daily Note \(2030-01-05\)/i }));
        expect(onOpenUri).toHaveBeenCalledWith("daily://2030-01-05", "2030-01-05");
      } finally {
        vi.useRealTimers();
      }
    });

    it("excludes events/ folder and event files from the Explorer tree", () => {
      const state: LeftToolPanelState = {
        expanded: true,
        drawerWidth: 260,
        activeTool: "explorer",
        expandedFolders: ["events", "Projects"],
        todoFilterState: {},
        backlinksDrawerOpen: false,
        historyDrawerOpen: false,
      };
      render(
        <LeftToolPanel
          mindName="Work Mind"
          state={state}
          files={[
            { path: "events", name: "events", isDir: true, isProtectedEvents: true },
            { path: "events/2026-12-01T09-00-00.md", name: "2026-12-01T09-00-00.md", title: "Standup" },
            { path: "Projects", name: "Projects", isDir: true },
            { path: "Projects/Roadmap.md", name: "Roadmap.md" },
            { path: "Inbox.md", name: "Inbox.md" },
          ]}
          onChange={vi.fn()}
        />,
      );
      expect(screen.queryByText("events")).not.toBeInTheDocument();
      expect(screen.queryByText("2026-12-01T09-00-00.md")).not.toBeInTheDocument();
      expect(screen.getByText("Projects")).toBeInTheDocument();
      expect(screen.getByText("Roadmap.md")).toBeInTheDocument();
      expect(screen.getByText("Inbox.md")).toBeInTheDocument();
    });

    it("renders an Obsidian-style monthly calendar with event dots, selected-day events, and daily note button", () => {
      const onOpenUri = vi.fn();
      render(
        <LeftToolPanel
          mindName="Work Mind"
          state={baseState}
          todayDate="2026-12-01"
          files={[
            { path: "events", name: "events", isDir: true, isProtectedEvents: true },
            { path: "events/2026-12-01T08-00-00.md", name: "2026-12-01T08-00-00.md", title: "Coffee Sync" },
            { path: "events/2026-12-15T14-15-00.md", name: "2026-12-15T14-15-00.md", title: "Design Review" },
            { path: "events/2026-12-15T09-30-00.md", name: "2026-12-15T09-30-00.md", title: "Morning Standup" },
            { path: "Projects/Alpha.md", name: "Alpha.md" },
          ]}
          onChange={vi.fn()}
          onOpenUri={onOpenUri}
        />,
      );

      // Month/Year selectors & dots on days with events
      const monthSelect = screen.getByLabelText(/Select month/i) as HTMLSelectElement;
      const yearSelect = screen.getByLabelText(/Select year/i) as HTMLSelectElement;
      expect(monthSelect.value).toBe("11");
      expect(yearSelect.value).toBe("2026");
      expect(screen.getByTestId("calendar-dot-2026-12-01")).toBeInTheDocument();
      expect(screen.getAllByTestId("calendar-dot-item-2026-12-01")).toHaveLength(1);
      expect(screen.getByTestId("calendar-dot-2026-12-15")).toBeInTheDocument();
      expect(screen.getAllByTestId("calendar-dot-item-2026-12-15")).toHaveLength(1);
      expect(screen.queryByTestId("calendar-dot-2026-12-02")).not.toBeInTheDocument();

      // Default selected day is todayDate (2026-12-01)
      expect(screen.getByText("08:00")).toBeInTheDocument();
      expect(screen.getByText("Coffee Sync")).toBeInTheDocument();

      // Select day 15 -> lists both events sorted chronologically with timestamp + title
      fireEvent.click(screen.getByTestId("calendar-day-2026-12-15"));
      const eventItems = screen.getAllByTestId("calendar-event-item");
      expect(eventItems).toHaveLength(2);
      expect(eventItems[0].textContent).toContain("09:30");
      expect(eventItems[0].textContent).toContain("Morning Standup");
      expect(eventItems[1].textContent).toContain("14:15");
      expect(eventItems[1].textContent).toContain("Design Review");

      // Clicking an individual event opens it with the filename as tab title
      fireEvent.click(eventItems[0]);
      expect(onOpenUri).toHaveBeenCalledWith("events/2026-12-15T09-30-00.md", "2026-12-15T09-30-00.md");

      // Clicking Daily Note button opens daily:// for the selected day and sits above the events list
      const dailyBtn = screen.getByRole("button", { name: /Open Daily Note \(2026-12-15\)/i });
      expect(
        dailyBtn.compareDocumentPosition(eventItems[0]) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).not.toBe(0);
      fireEvent.click(dailyBtn);
      expect(onOpenUri).toHaveBeenCalledWith("daily://2026-12-15", "2026-12-15");

      // Month navigation & big jumps via Month/Year selectors
      fireEvent.click(screen.getByRole("button", { name: /Previous month/i }));
      expect(monthSelect.value).toBe("10");
      expect(yearSelect.value).toBe("2026");
      fireEvent.click(screen.getByRole("button", { name: /Next month/i }));
      expect(monthSelect.value).toBe("11");
      expect(yearSelect.value).toBe("2026");

      fireEvent.change(yearSelect, { target: { value: "2024" } });
      fireEvent.change(monthSelect, { target: { value: "0" } });
      expect(yearSelect.value).toBe("2024");
      expect(monthSelect.value).toBe("0");
      expect(screen.getByTestId("calendar-day-2024-01-15")).toBeInTheDocument();
    });

    it("renders 1 dot for 1-2 events, 2 dots for 3-5 events, and 3 dots for >5 events, and calls onRefreshCalendar when opened", () => {
      const onRefreshCalendar = vi.fn();
      const busyEvents = [
        ...Array.from({ length: 7 }, (_, i) => ({
          path: `events/2026-12-10T0${i + 1}-00-00.md`,
          name: `2026-12-10T0${i + 1}-00-00.md`,
          title: `Meeting ${i + 1}`,
        })),
        ...Array.from({ length: 4 }, (_, i) => ({
          path: `events/2026-12-11T0${i + 1}-00-00.md`,
          name: `2026-12-11T0${i + 1}-00-00.md`,
          title: `Mid ${i + 1}`,
        })),
      ];

      const { rerender } = render(
        <LeftToolPanel
          mindName="Work"
          todayDate="2026-12-10"
          state={{
            expanded: true,
            drawerWidth: 260,
            activeTool: "explorer",
            expandedFolders: [],
            todoFilterState: {},
            backlinksDrawerOpen: false,
            historyDrawerOpen: false,
          }}
          files={busyEvents}
          onChange={vi.fn()}
          onRefreshCalendar={onRefreshCalendar}
        />,
      );

      fireEvent.click(screen.getByRole("button", { name: /^Calendar$/i }));
      expect(onRefreshCalendar).toHaveBeenCalledTimes(1);

      rerender(
        <LeftToolPanel
          mindName="Work"
          todayDate="2026-12-10"
          state={{
            expanded: true,
            drawerWidth: 260,
            activeTool: "calendar",
            expandedFolders: [],
            todoFilterState: {},
            backlinksDrawerOpen: false,
            historyDrawerOpen: false,
          }}
          files={busyEvents}
          onChange={vi.fn()}
          onRefreshCalendar={onRefreshCalendar}
        />,
      );

      expect(screen.getAllByTestId("calendar-dot-item-2026-12-10")).toHaveLength(3);
      expect(screen.getAllByTestId("calendar-dot-item-2026-12-11")).toHaveLength(2);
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

  it("opens a context menu on Explorer files and Calendar events to delete them", () => {
    const onDeleteFile = vi.fn();
    const { rerender } = render(
      <LeftToolPanel
        mindName="Work Mind"
        state={{
          expanded: true,
          drawerWidth: 260,
          activeTool: "explorer",
          expandedFolders: ["Projects"],
          todoFilterState: {},
          backlinksDrawerOpen: false,
          historyDrawerOpen: false,
        }}
        files={[
          { path: "Projects", name: "Projects", isDir: true },
          { path: "Projects/Project-Alpha.md", name: "Project-Alpha.md" },
          { path: "events/2026-12-15T09-30-00.md", name: "2026-12-15T09-30-00.md", title: "Morning Standup" },
        ]}
        todayDate="2026-12-15"
        onChange={vi.fn()}
        onDeleteFile={onDeleteFile}
      />,
    );

    fireEvent.contextMenu(screen.getByText("Project-Alpha.md"));
    expect(screen.getByRole("menu", { name: /File actions/i })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("menuitem", { name: /^Delete$/i }));
    expect(onDeleteFile).toHaveBeenCalledWith("Projects/Project-Alpha.md", "Project-Alpha.md");

    rerender(
      <LeftToolPanel
        mindName="Work Mind"
        state={{
          expanded: true,
          drawerWidth: 260,
          activeTool: "calendar",
          expandedFolders: [],
          todoFilterState: {},
          backlinksDrawerOpen: false,
          historyDrawerOpen: false,
        }}
        files={[
          { path: "Projects/Project-Alpha.md", name: "Project-Alpha.md" },
          { path: "events/2026-12-15T09-30-00.md", name: "2026-12-15T09-30-00.md", title: "Morning Standup" },
        ]}
        todayDate="2026-12-15"
        onChange={vi.fn()}
        onDeleteFile={onDeleteFile}
      />,
    );

    fireEvent.contextMenu(screen.getByTestId("calendar-event-item"));
    expect(screen.getByRole("menu", { name: /File actions/i })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("menuitem", { name: /^Delete$/i }));
    expect(onDeleteFile).toHaveBeenCalledWith("events/2026-12-15T09-30-00.md", "Morning Standup");
  });

  it("switches to the todos pane and renders renderTodosPanel when clicking the Todos rail icon", () => {
    const onChange = vi.fn();
    const onOpenUri = vi.fn();
    const { rerender } = render(
      <LeftToolPanel
        mindName="Work Mind"
        state={{
          expanded: true,
          drawerWidth: 260,
          activeTool: "calendar",
          expandedFolders: [],
          todoFilterState: {},
          backlinksDrawerOpen: false,
          historyDrawerOpen: false,
        }}
        onChange={onChange}
        onOpenUri={onOpenUri}
        renderTodosPanel={() => <div>Todo Board Sidebar</div>}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /^Todos$/i }));
    expect(onOpenUri).not.toHaveBeenCalled();
    expect(onChange).toHaveBeenCalledWith(
      expect.objectContaining({ activeTool: "todos", expanded: true }),
    );

    rerender(
      <LeftToolPanel
        mindName="Work Mind"
        state={{
          expanded: true,
          drawerWidth: 260,
          activeTool: "todos",
          expandedFolders: [],
          todoFilterState: {},
          backlinksDrawerOpen: false,
          historyDrawerOpen: false,
        }}
        onChange={onChange}
        onOpenUri={onOpenUri}
        renderTodosPanel={() => <div>Todo Board Sidebar</div>}
      />,
    );
    expect(screen.getByText("Todo Board Sidebar")).toBeInTheDocument();
  });

  it("auto-searches after typing and shows Searching / No results states", async () => {
    vi.useFakeTimers();
    try {
      let resolveSearch!: (hits: LeftPanelSearchHit[]) => void;
      const onSearch = vi.fn().mockImplementation(
        () =>
          new Promise<LeftPanelSearchHit[]>((res) => {
            resolveSearch = res;
          }),
      );
      render(
        <LeftToolPanel
          mindName="Work Mind"
          state={{
            expanded: true,
            drawerWidth: 260,
            activeTool: "search",
            expandedFolders: [],
            todoFilterState: {},
            backlinksDrawerOpen: false,
            historyDrawerOpen: false,
          }}
          onChange={vi.fn()}
          onSearch={onSearch}
        />,
      );

      const input = screen.getByLabelText(/Search notes/i);
      expect(screen.queryByRole("button", { name: /^Go$/i })).toBeNull();
      fireEvent.change(input, { target: { value: "beach trip" } });

      await vi.advanceTimersByTimeAsync(350);
      expect(onSearch).toHaveBeenCalledWith("beach trip");
      await vi.waitFor(() => {
        expect(screen.getByText(/Searching\.\.\./i)).toBeInTheDocument();
      });

      resolveSearch([
        {
          path: "notes/oregon.md",
          title: "oregon",
          lineNumber: 1,
          snippet: "Coastal cabins in <mark>Oregon</mark> with hiking trails.",
          matchType: "hybrid",
          similarity: 0.72,
        },
        {
          path: "notes/packing.md",
          title: "packing",
          lineNumber: 1,
          snippet: "Bring hiking boots and rain jacket.",
          matchType: "semantic",
          similarity: 0.58,
        },
      ]);
      await vi.waitFor(() => {
        expect(screen.getByText(/Keyword \+ Semantic \(72%\)/i)).toBeInTheDocument();
        expect(screen.getByText(/Semantic match \(58%\)/i)).toBeInTheDocument();
        expect(screen.queryByText(/<mark>/i)).toBeNull();
      });
    } finally {
      vi.useRealTimers();
    }
  });

  it("filters the Explorer file tree using the quick search input and expands matching parent folders", () => {
    render(
      <LeftToolPanel
        mindName="Work Mind"
        state={{
          expanded: true,
          drawerWidth: 260,
          activeTool: "explorer",
          expandedFolders: [],
          todoFilterState: {},
          backlinksDrawerOpen: false,
          historyDrawerOpen: false,
        }}
        files={[
          { path: "Projects", name: "Projects", isDir: true },
          { path: "Projects/Alpha.md", name: "Alpha.md" },
          { path: "People", name: "People", isDir: true },
          { path: "People/Paul.md", name: "Paul.md" },
        ]}
        onChange={vi.fn()}
      />,
    );

    const filterInput = screen.getByLabelText(/Filter files/i);
    fireEvent.change(filterInput, { target: { value: "paul" } });

    expect(screen.getByRole("button", { name: /Paul\.md/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^People$/i })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Projects$/i })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: /Clear file filter/i }));
    expect(screen.getByRole("button", { name: /^Projects$/i })).toBeInTheDocument();
  });

  it("supports folder context menu actions and drag-and-drop moving in Explorer", () => {
    const onNewNote = vi.fn();
    const onNewFolder = vi.fn();
    const onDeleteFolder = vi.fn();
    const onRequestMoveOrRename = vi.fn();
    const onRequestRename = vi.fn();
    const onMoveFile = vi.fn();

    render(
      <LeftToolPanel
        mindName="Work Mind"
        state={{
          expanded: true,
          drawerWidth: 260,
          activeTool: "explorer",
          expandedFolders: ["Projects"],
          todoFilterState: {},
          backlinksDrawerOpen: false,
          historyDrawerOpen: false,
        }}
        files={[
          { path: "Projects", name: "Projects", isDir: true },
          { path: "Projects/Alpha.md", name: "Alpha.md" },
          { path: "Archive", name: "Archive", isDir: true },
        ]}
        onChange={vi.fn()}
        onNewNote={onNewNote}
        onNewFolder={onNewFolder}
        onDeleteFolder={onDeleteFolder}
        onRequestMoveOrRename={onRequestMoveOrRename}
        onRequestRename={onRequestRename}
        onMoveFile={onMoveFile}
      />,
    );

    fireEvent.contextMenu(screen.getByRole("button", { name: /^Projects$/i }));
    fireEvent.click(screen.getByRole("menuitem", { name: /New Note Here/i }));
    expect(onNewNote).toHaveBeenCalledWith("Projects");

    fireEvent.contextMenu(screen.getByRole("button", { name: /^Projects$/i }));
    fireEvent.click(screen.getByRole("menuitem", { name: /New Folder Here/i }));
    expect(onNewFolder).toHaveBeenCalledWith("Projects");

    fireEvent.contextMenu(screen.getByRole("button", { name: /^Projects$/i }));
    fireEvent.click(screen.getByRole("menuitem", { name: /^Move\.\.\.$/i }));
    expect(onRequestMoveOrRename).toHaveBeenCalledWith("Projects", true);

    fireEvent.contextMenu(screen.getByRole("button", { name: /^Projects$/i }));
    fireEvent.click(screen.getByRole("menuitem", { name: /^Rename\.\.\.$/i }));
    expect(onRequestRename).toHaveBeenCalledWith("Projects", true);

    fireEvent.contextMenu(screen.getByRole("button", { name: /^Projects$/i }));
    fireEvent.click(screen.getByRole("menuitem", { name: /Delete Folder/i }));
    expect(onDeleteFolder).toHaveBeenCalledWith("Projects");

    const fileBtn = screen.getByRole("button", { name: /Alpha\.md/i });
    const archiveFolder = screen.getByRole("button", { name: /^Archive$/i });
    fireEvent.dragStart(fileBtn);
    fireEvent.dragOver(archiveFolder);
    fireEvent.drop(archiveFolder);
    expect(onMoveFile).toHaveBeenCalledWith("Projects/Alpha.md", "Archive/Alpha.md");
  });

  it("shows semantic indexing notice near the search bar only while indexing", () => {
    const baseState = {
      expanded: true,
      drawerWidth: 280,
      activeTool: "search" as const,
      expandedFolders: [],
      todoFilterState: {},
      backlinksDrawerOpen: false,
      historyDrawerOpen: false,
    };

    const { rerender } = render(
      <LeftToolPanel
        mindName="Main"
        state={baseState}
        onChange={vi.fn()}
        semanticIndexState="indexing"
        semanticIndexProgress={{ completed: 120, total: 400 }}
      />,
    );
    expect(screen.getByTestId("search-semantic-indexing")).toHaveTextContent(
      /Indexing semantic search.*120\s*\/\s*400/i,
    );
    const bar = screen.getByRole("progressbar", { name: /Semantic indexing progress/i });
    expect(bar).toHaveAttribute("aria-valuenow", "120");
    expect(bar).toHaveAttribute("aria-valuemax", "400");

    // Near-complete progress must not round up to 100% while files remain.
    rerender(
      <LeftToolPanel
        mindName="Main"
        state={baseState}
        onChange={vi.fn()}
        semanticIndexState="indexing"
        semanticIndexProgress={{ completed: 5260, total: 5273 }}
      />,
    );
    expect(screen.getByTestId("search-semantic-indexing")).toHaveTextContent("99%");
    expect(screen.getByTestId("search-semantic-indexing")).not.toHaveTextContent("100%");

    rerender(
      <LeftToolPanel
        mindName="Main"
        state={baseState}
        onChange={vi.fn()}
        semanticIndexState="indexed"
      />,
    );
    expect(screen.queryByTestId("search-semantic-indexing")).not.toBeInTheDocument();

    rerender(
      <LeftToolPanel
        mindName="Main"
        state={baseState}
        onChange={vi.fn()}
        semanticIndexState="disabled"
      />,
    );
    expect(screen.queryByTestId("search-semantic-indexing")).not.toBeInTheDocument();
  });

  it("formats event paths using display name in Search results and when opening", async () => {
    const onSearch = vi.fn().mockResolvedValue([
      {
        path: "events/2026-12-03T14-30-00.md",
        title: "Peer Reviews",
        lineNumber: 1,
        snippet: "Discussed peer reviews",
        matchType: "hybrid",
        similarity: 0.82,
      },
    ]);
    const onOpenUri = vi.fn();
    render(
      <LeftToolPanel
        mindName="Main"
        state={{
          expanded: true,
          drawerWidth: 280,
          activeTool: "search",
          expandedFolders: [],
          todoFilterState: {},
          backlinksDrawerOpen: false,
          historyDrawerOpen: false,
        }}
        timeFormat="12h"
        onSearch={onSearch}
        onOpenUri={onOpenUri}
        onChange={vi.fn()}
      />,
    );

    fireEvent.change(screen.getByLabelText("Search notes"), { target: { value: "Peer" } });
    const btn = await screen.findByRole("button", { name: /2026-12-03 2:30 PM/i });
    expect(btn).toBeInTheDocument();
    expect(btn).not.toHaveTextContent("events/2026-12-03T14-30-00.md");

    fireEvent.click(btn);
    expect(onOpenUri).toHaveBeenCalledWith(
      "events/2026-12-03T14-30-00.md",
      "2026-12-03 2:30 PM",
    );
  });

  it("renders New Event, New Note, and Open Link in highlight color and exposes Merge Into... on Explorer files", () => {
    const onOpenLink = vi.fn();
    const onRequestMergeFile = vi.fn();
    render(
      <LeftToolPanel
        mindName="Test Mind"
        state={{
          activeTool: "explorer",
          expanded: true,
          drawerWidth: 260,
          expandedFolders: [],
          todoFilterState: {},
          backlinksDrawerOpen: false,
          historyDrawerOpen: false,
        }}
        files={[{ path: "brad.md", name: "brad.md", isDir: false }]}
        onNewEvent={vi.fn()}
        onNewNote={vi.fn()}
        onOpenLink={onOpenLink}
        onRequestMergeFile={onRequestMergeFile}
        onOpenUri={vi.fn()}
        onChange={vi.fn()}
      />,
    );

    const newEventBtn = screen.getByRole("button", { name: "New Event" });
    const newNoteBtn = screen.getByRole("button", { name: "New Note" });
    const openLinkBtn = screen.getByRole("button", { name: "Open Link" });
    expect(newEventBtn).toHaveStyle({ color: "var(--bd-link-color, #61afef)" });
    expect(newNoteBtn).toHaveStyle({ color: "var(--bd-link-color, #61afef)" });
    expect(openLinkBtn).toHaveStyle({ color: "var(--bd-link-color, #61afef)" });

    fireEvent.click(openLinkBtn);
    expect(onOpenLink).toHaveBeenCalledTimes(1);

    fireEvent.contextMenu(screen.getByText("brad.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /Merge Into\.\.\./i }));
    expect(onRequestMergeFile).toHaveBeenCalledWith("brad.md");
  });

  it("highlights the Todos rail icon in red when hasHighPriorityTodos is true", () => {
    render(
      <LeftToolPanel
        mindName="Test Mind"
        state={{
          activeTool: "explorer",
          expanded: true,
          drawerWidth: 260,
          expandedFolders: [],
          todoFilterState: {},
          backlinksDrawerOpen: false,
          historyDrawerOpen: false,
        }}
        files={[]}
        hasHighPriorityTodos={true}
        onOpenUri={vi.fn()}
        onChange={vi.fn()}
      />,
    );

    const todosBtn = screen.getByRole("button", { name: "Todos" });
    expect(todosBtn).toHaveStyle({ color: "var(--bd-danger-border, #e06c75)" });
  });

  it("highlights the Search rail icon in yellow while semantic indexing is in progress", () => {
    const baseState = {
      activeTool: "explorer" as const,
      expanded: true,
      drawerWidth: 260,
      expandedFolders: [],
      todoFilterState: {},
      backlinksDrawerOpen: false,
      historyDrawerOpen: false,
    };

    const { rerender } = render(
      <LeftToolPanel
        mindName="Test Mind"
        state={baseState}
        files={[]}
        semanticIndexState="indexing"
        onOpenUri={vi.fn()}
        onChange={vi.fn()}
      />,
    );

    const searchBtn = screen.getByRole("button", { name: "Search" });
    expect(searchBtn).toHaveStyle({ color: "var(--bd-warning-text, #e5c07b)" });

    rerender(
      <LeftToolPanel
        mindName="Test Mind"
        state={baseState}
        files={[]}
        semanticIndexState="indexed"
        onOpenUri={vi.fn()}
        onChange={vi.fn()}
      />,
    );

    expect(screen.getByRole("button", { name: "Search" })).not.toHaveStyle({
      color: "var(--bd-warning-text, #e5c07b)",
    });
  });
});
