import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { DailyNoteView } from "./DailyNoteView";
import type { DailyEventEntry } from "./types";

const UNSORTED_EVENTS: DailyEventEntry[] = [
  {
    id: "evt-2",
    path: "events/2026-11-28T14-30-00.md",
    title: "Q4 Architecture Sync",
    createdAt: "2026-11-28T14:30:00-07:00",
    body: "Reviewed Go CDK blob storage.",
    links: ["[[Projects/Project-Alpha]]"],
    todos: [
      {
        id: "t-2",
        text: "Share S3 IAM policy",
        completed: true,
        category: "Engineering",
      },
    ],
  },
  {
    id: "evt-1",
    path: "events/2026-11-28T09-00-00.md",
    title: "Morning Standup",
    createdAt: "2026-11-28T09:00:00-07:00",
    body: "Synced on Sprint 4 priorities.",
    links: ["[[People/Sarah-Chen]]"],
    todos: [
      {
        id: "t-1",
        text: "Finalize key derivation spec",
        completed: false,
        category: "Security",
        due: "2026-12-05",
      },
    ],
  },
];

describe("DailyNoteView", () => {
  it("renders virtual daily:// URI and events strictly oldest at top -> newest at bottom", () => {
    render(
      <DailyNoteView
        date="2026-11-28"
        events={UNSORTED_EVENTS}
        onNavigateDate={vi.fn()}
        onOpenEvent={vi.fn()}
        onToggleTodo={vi.fn()}
      />,
    );

    expect(screen.getByText("daily://2026-11-28")).toBeInTheDocument();
    expect(screen.getByText(/Read-Only/i)).toBeInTheDocument();

    const cards = screen.getAllByTestId("daily-event-card");
    expect(cards).toHaveLength(2);
    expect(cards[0]).toHaveTextContent("Morning Standup");
    expect(cards[1]).toHaveTextContent("Q4 Architecture Sync");
  });

  it("navigates to previous, today, and next dates", () => {
    const onNavigateDate = vi.fn();
    render(
      <DailyNoteView
        date="2026-11-28"
        events={[]}
        onNavigateDate={onNavigateDate}
        onOpenEvent={vi.fn()}
        onToggleTodo={vi.fn()}
        todayDate="2026-11-29"
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Prev/i }));
    expect(onNavigateDate).toHaveBeenCalledWith("2026-11-27");

    fireEvent.click(screen.getByRole("button", { name: /Today/i }));
    expect(onNavigateDate).toHaveBeenCalledWith("2026-11-29");

    fireEvent.click(screen.getByRole("button", { name: /Next/i }));
    expect(onNavigateDate).toHaveBeenCalledWith("2026-11-29");
  });

  it("opens individual event tab and toggles interactive todos optimistically", async () => {
    const onOpenEvent = vi.fn();
    let rejectToggle!: (err: Error) => void;
    const onToggleTodo = vi.fn(
      () =>
        new Promise<void>((_resolve, reject) => {
          rejectToggle = reject;
        }),
    );

    render(
      <DailyNoteView
        date="2026-11-28"
        events={UNSORTED_EVENTS}
        onNavigateDate={vi.fn()}
        onOpenEvent={onOpenEvent}
        onToggleTodo={onToggleTodo}
      />,
    );

    const openButtons = screen.getAllByRole("button", { name: /Open Event Tab/i });
    fireEvent.click(openButtons[0]);
    expect(onOpenEvent).toHaveBeenCalledWith("events/2026-11-28T09-00-00.md");

    const checkbox = screen.getByLabelText(/Toggle todo Finalize key derivation spec/i) as HTMLInputElement;
    expect(checkbox.checked).toBe(false);
    fireEvent.click(checkbox);
    expect(checkbox.checked).toBe(true);
    expect(onToggleTodo).toHaveBeenCalledWith("t-1", true);

    rejectToggle(new Error("save conflict"));
    await waitFor(() => {
      expect(checkbox.checked).toBe(false);
    });
    expect(screen.getByRole("alert")).toHaveTextContent(/save conflict/i);
  });

  it("shows empty state when there are no events for the date", () => {
    render(
      <DailyNoteView
        date="2026-11-20"
        events={[]}
        onNavigateDate={vi.fn()}
        onOpenEvent={vi.fn()}
        onToggleTodo={vi.fn()}
      />,
    );

    expect(screen.getByText(/No events recorded for 2026-11-20/i)).toBeInTheDocument();
  });
});
