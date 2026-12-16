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

  it("includes virtualNotes with a Virtual badge and opens them on click", () => {
    const onSelectUri = vi.fn();
    render(
      <QuickSwitcherModal
        open={true}
        files={[{ path: "notes/existing.md", name: "existing.md", isDir: false }]}
        virtualNotes={["Virtual Topic.md"]}
        onSelectUri={onSelectUri}
        onClose={vi.fn()}
      />,
    );

    const input = screen.getByPlaceholderText(/Jump to note, event, or view/i);
    fireEvent.change(input, { target: { value: "Virtual" } });
    const option = screen.getByRole("option", { name: /Virtual Topic\.md/i });
    expect(option).toBeInTheDocument();
    expect(screen.getByText("Virtual")).toBeInTheDocument();

    fireEvent.click(option);
    expect(onSelectUri).toHaveBeenCalledWith("Virtual Topic.md", "Virtual Topic.md");
  });

  it("offers to open a non-existent link target as a virtual note when typed", () => {
    const onOpenLink = vi.fn();
    render(
      <QuickSwitcherModal
        open={true}
        files={[{ path: "notes/existing.md", name: "existing.md", isDir: false }]}
        onSelectUri={vi.fn()}
        onOpenLink={onOpenLink}
        onClose={vi.fn()}
      />,
    );

    const input = screen.getByPlaceholderText(/Jump to note, event, or view/i);
    fireEvent.change(input, { target: { value: "people/alice" } });
    const createOpt = screen.getByRole("option", { name: /Open "people\/alice"/i });
    fireEvent.click(createOpt);
    expect(onOpenLink).toHaveBeenCalledWith("people/alice");
  });
});
