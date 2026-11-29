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

    const input = screen.getByLabelText(/New event date and time/i) as HTMLInputElement;
    expect(input.value).toBe("2026-11-28T10:45");

    fireEvent.change(input, { target: { value: "2026-11-27T09:00" } });
    fireEvent.click(screen.getByRole("button", { name: /Reschedule/i }));

    await waitFor(() => {
      expect(onRescheduleEvent).toHaveBeenCalledWith(
        "events/2026-11-28T10-45-00.md",
        "2026-11-27T09:00:00",
      );
    });
    expect(screen.queryByLabelText(/New event date and time/i)).not.toBeInTheDocument();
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
    const input = screen.getByLabelText(/New event date and time/i);
    fireEvent.keyDown(input, { key: "Escape" });
    expect(screen.queryByLabelText(/New event date and time/i)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /2026-11-28 10:45/i }));
    fireEvent.change(screen.getByLabelText(/New event date and time/i), {
      target: { value: "2026-11-29T11:15" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Reschedule/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent(/timestamp collision/i);
  });
});
