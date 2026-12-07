import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ExplorerPanel } from "./ExplorerPanel";

describe("ExplorerPanel", () => {
  it("renders folders/files, filters by query, and excludes events/", () => {
    const onOpenUri = vi.fn();
    const onToggleFolder = vi.fn();

    render(
      <ExplorerPanel
        files={[
          { path: "notes", name: "notes", isDir: true },
          { path: "notes/alpha.md", name: "alpha.md" },
          { path: "events/2026-12-07T09-00-00.md", name: "2026-12-07T09-00-00.md" },
        ]}
        expandedFolders={[]}
        onToggleFolder={onToggleFolder}
        onOpenUri={onOpenUri}
        onOpenItemContextMenu={vi.fn()}
      />,
    );

    expect(screen.getByRole("button", { name: "notes" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /2026-12-07/ })).not.toBeInTheDocument();

    // Filtering expands matching parent folders automatically
    fireEvent.change(screen.getByLabelText("Filter files"), { target: { value: "alpha" } });
    const fileBtn = screen.getByRole("button", { name: "alpha.md" });
    expect(fileBtn).toBeInTheDocument();

    fireEvent.click(fileBtn);
    expect(onOpenUri).toHaveBeenCalledWith("notes/alpha.md", "alpha.md");
  });
});
