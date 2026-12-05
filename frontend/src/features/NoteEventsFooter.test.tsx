import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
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

    const footer = screen.getByRole("region", { name: /Linked Events Footer/i });
    expect(footer.style.marginTop).toBe("32px");

    expect(screen.getByRole("heading", { level: 2, name: /^Events$/i })).toBeInTheDocument();
    expect(screen.queryByText(/## Events/i)).not.toBeInTheDocument();
    expect(screen.getByText(/● Live Updating/i)).toBeInTheDocument();

    const items = screen.getAllByTestId("note-footer-event");
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent("Q4 Architecture Sync");
    expect(items[1]).toHaveTextContent("Kickoff Call");
    const firstHtml = items[0].innerHTML;
    expect(firstHtml.indexOf("Q4 Architecture Sync")).toBeLessThan(firstHtml.indexOf("10:45"));
    const titleEl = screen.getByRole("button", { name: /Q4 Architecture Sync/i });
    expect(titleEl.style.fontSize).toBe("15px");
    const timePill = screen.getByText("2026-11-28 10:45");
    expect(timePill.style.fontSize).toBe("13px");

    const openBtns = screen.getAllByRole("button", { name: /Open Event Tab/i });
    expect(openBtns[0].textContent?.trim()).toBe("");
    expect(openBtns[0].querySelector("svg")).not.toBeNull();

    const bodyContainer = items[0].querySelector(".bd-event-card-body") as HTMLElement;
    expect(bodyContainer.style.maxHeight).toContain("--bd-event-card-max-lines");
    expect(bodyContainer.style.overflowY).toBe("auto");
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

  it("progressively renders large event lists in chunks instead of blocking initial mount", async () => {
    const manyEvents: LinkedEventEntry[] = Array.from({ length: 35 }, (_, i) => ({
      id: `evt-${i}`,
      path: `events/2026-11-${String((i % 28) + 1).padStart(2, "0")}T10-00-00.md`,
      title: `Event ${i + 1}`,
      createdAt: `2026-11-${String((i % 28) + 1).padStart(2, "0")}T10:00:00`,
      body: `Body ${i + 1}`,
    }));

    render(<NoteEventsFooter events={manyEvents} onOpenEvent={vi.fn()} />);

    expect(screen.getAllByTestId("note-footer-event").length).toBeLessThan(35);
    expect(screen.getByText(/Loading events\.\.\./i)).toBeInTheDocument();

    await waitFor(() => {
      expect(screen.getAllByTestId("note-footer-event")).toHaveLength(35);
    });
    expect(screen.queryByText(/Loading events\.\.\./i)).toBeNull();
  });
});
