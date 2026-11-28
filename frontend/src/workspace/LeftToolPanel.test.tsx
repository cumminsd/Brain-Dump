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
});
