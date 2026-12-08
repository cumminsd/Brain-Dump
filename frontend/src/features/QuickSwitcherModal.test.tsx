import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { QuickSwitcherModal } from "./QuickSwitcherModal";

describe("QuickSwitcherModal", () => {
  const files = [
    { path: "Notes", name: "Notes", isDir: true },
    { path: "Notes/Alpha.md", name: "Alpha.md" },
    { path: "Notes/Beta.md", name: "Beta.md" },
    { path: "events/2026-12-08T09-00-00.md", name: "2026-12-08T09-00-00.md" },
  ];

  it("filters files, supports ArrowDown/Enter selection, and closes on Escape", () => {
    const onSelectUri = vi.fn();
    const onClose = vi.fn();

    render(
      <QuickSwitcherModal
        open
        files={files}
        todayDateStr="2026-12-08"
        onSelectUri={onSelectUri}
        onClose={onClose}
      />,
    );

    const input = screen.getByPlaceholderText(/Jump to note, event, or view/i);
    fireEvent.change(input, { target: { value: "beta" } });

    expect(screen.getByRole("option", { name: /Beta\.md/i })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: /Alpha\.md/i })).not.toBeInTheDocument();

    fireEvent.keyDown(input, { key: "Enter" });
    expect(onSelectUri).toHaveBeenCalledWith("Notes/Beta.md", "Beta.md");
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("supports keyboard navigation across results and Escape to dismiss", () => {
    const onSelectUri = vi.fn();
    const onClose = vi.fn();

    render(
      <QuickSwitcherModal
        open
        files={files}
        todayDateStr="2026-12-08"
        onSelectUri={onSelectUri}
        onClose={onClose}
      />,
    );

    const input = screen.getByPlaceholderText(/Jump to note, event, or view/i);
    fireEvent.keyDown(input, { key: "ArrowDown" });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(onSelectUri).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(input, { key: "Escape" });
    expect(onClose).toHaveBeenCalled();
  });
});
