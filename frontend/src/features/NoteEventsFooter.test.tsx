import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { NoteEventsFooter } from "./NoteEventsFooter";
import type { LinkedEventEntry } from "./types";

const UNSORTED_LINKED_EVENTS: LinkedEventEntry[] = [
  {
    id: "evt-old",
    path: "events/2026-11-25T10-00-00.md",
    title: "Kickoff Call",
    createdAt: "2026-11-25T10:00:00-07:00",
  },
  {
    id: "evt-new",
    path: "events/2026-11-28T10-45-00.md",
    title: "Q4 Architecture Sync",
    createdAt: "2026-11-28T10:45:00-07:00",
    todos: [
      {
        id: "t-1",
        text: "Finalize AES-256-GCM key derivation",
        completed: false,
        category: "Security",
        due: "2026-12-05",
      },
    ],
  },
];

describe("NoteEventsFooter", () => {
  it("renders linked events strictly newest at top with live updating badge", () => {
    render(
      <NoteEventsFooter
        events={UNSORTED_LINKED_EVENTS}
        onOpenEvent={vi.fn()}
        isLiveUpdating
      />,
    );

    expect(screen.getByText(/## Events/i)).toBeInTheDocument();
    expect(screen.getByText(/● Live Updating/i)).toBeInTheDocument();

    const items = screen.getAllByTestId("note-footer-event");
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent("Q4 Architecture Sync");
    expect(items[1]).toHaveTextContent("Kickoff Call");
  });

  it("opens clicked event link and toggles inline todo if handler provided", () => {
    const onOpenEvent = vi.fn();
    const onToggleTodo = vi.fn();

    render(
      <NoteEventsFooter
        events={UNSORTED_LINKED_EVENTS}
        onOpenEvent={onOpenEvent}
        onToggleTodo={onToggleTodo}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Q4 Architecture Sync/i }));
    expect(onOpenEvent).toHaveBeenCalledWith("events/2026-11-28T10-45-00.md");

    const checkbox = screen.getByLabelText(/Toggle todo Finalize AES-256-GCM key derivation/i);
    fireEvent.click(checkbox);
    expect(onToggleTodo).toHaveBeenCalledWith("t-1", true);
  });

  it("renders empty state when no events are linked", () => {
    render(<NoteEventsFooter events={[]} onOpenEvent={vi.fn()} />);
    expect(screen.getByText(/No linked events yet/i)).toBeInTheDocument();
  });
});
