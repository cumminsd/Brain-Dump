import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QuickCaptureModal } from "./QuickCaptureModal";

describe("QuickCaptureModal", () => {
  it("renders nothing when closed", () => {
    render(
      <QuickCaptureModal
        isOpen={false}
        onClose={vi.fn()}
        onSubmit={vi.fn()}
      />,
    );

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("toggles between Quick Event and Quick Todo modes and submits payload", async () => {
    const onSubmit = vi.fn().mockResolvedValue(undefined);
    const onClose = vi.fn();

    render(
      <QuickCaptureModal
        isOpen
        onClose={onClose}
        onSubmit={onSubmit}
        availableNotes={["Projects/Project-Alpha", "People/Sarah-Chen"]}
        availableCategories={["Security", "Engineering", "Legal"]}
      />,
    );

    expect(screen.getByRole("dialog")).toBeInTheDocument();

    // Switch to Quick Todo mode
    fireEvent.click(screen.getByRole("button", { name: /Quick Todo/i }));

    const input = screen.getByLabelText(/Capture text/i);
    fireEvent.change(input, { target: { value: "Review E2EE key rotation" } });

    // Select a note link
    fireEvent.click(screen.getByRole("button", { name: /\[\[Projects\/Project-Alpha\]\]/i }));

    // Select a category
    fireEvent.change(screen.getByLabelText(/Category/i), { target: { value: "Security" } });

    // Set due date
    fireEvent.change(screen.getByLabelText(/Due date/i), { target: { value: "2026-12-05" } });

    // Submit with Cmd+Enter
    fireEvent.keyDown(input, { key: "Enter", metaKey: true });

    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalledWith({
        mode: "todo",
        text: "Review E2EE key rotation",
        linkedNotes: ["Projects/Project-Alpha"],
        category: "Security",
        due: "2026-12-05",
      });
    });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("submits Quick Event on Enter and closes on Escape", async () => {
    const onSubmit = vi.fn().mockResolvedValue(undefined);
    const onClose = vi.fn();

    render(
      <QuickCaptureModal
        isOpen
        onClose={onClose}
        onSubmit={onSubmit}
      />,
    );

    const input = screen.getByLabelText(/Capture text/i);
    fireEvent.change(input, { target: { value: "Impromptu sync with Sarah" } });
    fireEvent.keyDown(input, { key: "Enter" });

    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalledWith({
        mode: "event",
        text: "Impromptu sync with Sarah",
        linkedNotes: [],
        category: undefined,
        due: undefined,
      });
    });

    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(onClose).toHaveBeenCalled();
  });

  it("prevents empty submit and displays error when onSubmit rejects", async () => {
    const onSubmit = vi.fn().mockRejectedValue(new Error("Mind is read-only"));

    render(
      <QuickCaptureModal
        isOpen
        onClose={vi.fn()}
        onSubmit={onSubmit}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /^Capture$/i }));
    expect(onSubmit).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText(/Capture text/i), {
      target: { value: "Valid capture" },
    });
    fireEvent.click(screen.getByRole("button", { name: /^Capture$/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent(/Mind is read-only/i);
  });
});
