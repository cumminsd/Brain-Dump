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

  it("submits New Event with autocompleted note links and does not render all notes upfront", async () => {
    const onSubmit = vi.fn().mockResolvedValue(undefined);
    const onClose = vi.fn();

    render(
      <QuickCaptureModal
        isOpen
        onClose={onClose}
        onSubmit={onSubmit}
        availableNotes={["Projects/Project-Alpha", "People/Sarah-Chen", "People/Jarad Duersch"]}
      />,
    );

    expect(screen.getByRole("dialog", { name: /New Event/i })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Quick Todo/i })).not.toBeInTheDocument();
    // Should NOT render all notes as buttons upfront
    expect(screen.queryByText(/Project-Alpha/)).not.toBeInTheDocument();

    const input = screen.getByLabelText(/Event subject/i);
    fireEvent.change(input, { target: { value: "Security review" } });

    // Type in the Link note autocomplete input
    const linkInput = screen.getByLabelText(/Link note/i);
    fireEvent.change(linkInput, { target: { value: "Alpha" } });

    const suggestion = await screen.findByRole("option", { name: /Projects\/Project-Alpha/i });
    fireEvent.click(suggestion);

    // Selected chip appears
    expect(screen.getByText(/\[\[Projects\/Project-Alpha\]\]/)).toBeInTheDocument();

    // Test ArrowDown navigation in Link note autocomplete
    fireEvent.change(linkInput, { target: { value: "People/" } });
    const sarahBtn = await screen.findByRole("option", { name: /People\/Sarah-Chen/i });
    const jaradBtn = screen.getByRole("option", { name: /People\/Jarad Duersch/i });
    expect(sarahBtn).toHaveAttribute("aria-selected", "true");
    expect(jaradBtn).toHaveAttribute("aria-selected", "false");

    fireEvent.keyDown(linkInput, { key: "ArrowDown" });
    expect(sarahBtn).toHaveAttribute("aria-selected", "false");
    expect(jaradBtn).toHaveAttribute("aria-selected", "true");

    fireEvent.keyDown(linkInput, { key: "Enter" });
    expect(screen.getByText(/\[\[People\/Jarad Duersch\]\]/)).toBeInTheDocument();

    fireEvent.keyDown(input, { key: "Enter", metaKey: true });

    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalledWith({
        mode: "event",
        text: "Security review",
        linkedNotes: ["Projects/Project-Alpha", "People/Jarad Duersch"],
        category: undefined,
        due: undefined,
      });
    });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("submits New Event on Enter and closes on Escape", async () => {
    const onSubmit = vi.fn().mockResolvedValue(undefined);
    const onClose = vi.fn();

    render(
      <QuickCaptureModal
        isOpen
        onClose={onClose}
        onSubmit={onSubmit}
      />,
    );

    const input = screen.getByLabelText(/Event subject/i);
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

    fireEvent.click(screen.getByRole("button", { name: /^Create Event$/i }));
    expect(onSubmit).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText(/Event subject/i), {
      target: { value: "Valid capture" },
    });
    fireEvent.click(screen.getByRole("button", { name: /^Create Event$/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent(/Mind is read-only/i);
  });
});
