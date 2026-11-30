import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { EventHeaderBar } from "./EventHeaderBar";

describe("EventHeaderBar", () => {
  it("displays event timestamp chip and auto-save status", () => {
    render(
      <EventHeaderBar
        eventPath="events/2026-11-28T10-45-00.md"
        createdAt="2026-11-28T10:45:00"
        onRescheduleEvent={vi.fn()}
        saveStatus="saved"
      />,
    );

    expect(screen.getByRole("button", { name: /2026-11-28 10:45/i })).toBeInTheDocument();
    expect(screen.getByText(/Auto-saved/i)).toBeInTheDocument();
  });

  it("opens inline datetime editor on click and submits new ISO timestamp", async () => {
    const onRescheduleEvent = vi.fn().mockResolvedValue(undefined);
    render(
      <EventHeaderBar
        eventPath="events/2026-11-28T10-45-00.md"
        createdAt="2026-11-28T10:45:00"
        onRescheduleEvent={onRescheduleEvent}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /2026-11-28 10:45/i }));

    const dateInput = screen.getByLabelText(/New event date/i) as HTMLInputElement;
    const timeInput = screen.getByLabelText(/New event time/i) as HTMLInputElement;
    expect(dateInput.value).toBe("2026-11-28");
    expect(timeInput.value).toBe("10:45");

    fireEvent.change(dateInput, { target: { value: "2026-11-27" } });
    fireEvent.change(timeInput, { target: { value: "09:15" } });
    fireEvent.click(screen.getByRole("button", { name: /Rename/i }));

    await waitFor(() => {
      expect(onRescheduleEvent).toHaveBeenCalledWith(
        "events/2026-11-28T10-45-00.md",
        "2026-11-27T09:15:00",
      );
    });
    expect(screen.queryByLabelText(/New event date/i)).not.toBeInTheDocument();
  });

  it("cancels editing on Cancel or Escape and surfaces reschedule errors", async () => {
    const onRescheduleEvent = vi.fn().mockRejectedValue(new Error("timestamp collision"));
    render(
      <EventHeaderBar
        eventPath="events/2026-11-28T10-45-00.md"
        createdAt="2026-11-28T10:45:00"
        onRescheduleEvent={onRescheduleEvent}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /2026-11-28 10:45/i }));
    const dateInput = screen.getByLabelText(/New event date/i);
    fireEvent.keyDown(dateInput, { key: "Escape" });
    expect(screen.queryByLabelText(/New event date/i)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /2026-11-28 10:45/i }));
    fireEvent.change(screen.getByLabelText(/New event date/i), {
      target: { value: "2026-11-29" },
    });
    fireEvent.change(screen.getByLabelText(/New event time/i), {
      target: { value: "11:15" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Rename/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent(/timestamp collision/i);
  });
});
