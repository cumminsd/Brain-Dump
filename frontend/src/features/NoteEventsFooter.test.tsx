import { EditorView } from "@codemirror/view";
import { describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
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
    expect(bodyContainer.style.overflowY).toBe("hidden");

    fireEvent.click(bodyContainer);
    expect(bodyContainer.style.overflowY).toBe("auto");

    bodyContainer.scrollTop = 120;
    fireEvent.click(bodyContainer);
    expect(bodyContainer.style.overflowY).toBe("hidden");
    expect(bodyContainer.scrollTop).toBe(0);

    fireEvent.click(bodyContainer);
    expect(bodyContainer.style.overflowY).toBe("auto");

    fireEvent.blur(bodyContainer);
    expect(bodyContainer.style.overflowY).toBe("hidden");
  });

  it("supports oldest-first sortOrder when configured", () => {
    render(
      <NoteEventsFooter
        events={UNSORTED_LINKED_EVENTS}
        sortOrder="oldest"
        onOpenEvent={vi.fn()}
      />,
    );

    const items = screen.getAllByTestId("note-footer-event");
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent("Kickoff Call");
    expect(items[1]).toHaveTextContent("Q4 Architecture Sync");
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

  it("pauses chunked event rendering while scrolling is active and resumes after scroll settles", async () => {
    vi.useFakeTimers();
    try {
      const manyEvents: LinkedEventEntry[] = Array.from({ length: 30 }, (_, i) => ({
        id: `evt-${i}`,
        path: `events/2026-11-${String((i % 28) + 1).padStart(2, "0")}T10-00-00.md`,
        title: `Event ${i + 1}`,
        createdAt: `2026-11-${String((i % 28) + 1).padStart(2, "0")}T10:00:00`,
        body: `Body ${i + 1}`,
      }));

      render(<NoteEventsFooter events={manyEvents} onOpenEvent={vi.fn()} />);
      const initialCount = screen.getAllByTestId("note-footer-event").length;
      expect(initialCount).toBeLessThan(30);

      // Simulate active scrolling: chunked rendering should pause while scroll events arrive.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(55);
      });
      const countBeforeScrollPause = screen.getAllByTestId("note-footer-event").length;
      expect(countBeforeScrollPause).toBe(18);

      await act(async () => {
        document.dispatchEvent(new Event("scroll", { bubbles: false }));
        await vi.advanceTimersByTimeAsync(200);
      });
      expect(screen.getAllByTestId("note-footer-event").length).toBe(countBeforeScrollPause);

      // Once scrolling settles, chunked rendering resumes and completes.
      for (let i = 0; i < 6; i++) {
        await act(async () => {
          await vi.advanceTimersByTimeAsync(200);
        });
      }
      expect(screen.getAllByTestId("note-footer-event")).toHaveLength(30);
    } finally {
      vi.useRealTimers();
    }
  });

  it("virtualizes event cards with height-preserving placeholders when IntersectionObserver is available", () => {
    const callbacks = new Map<Element, IntersectionObserverCallback>();
    const observeMock = vi.fn();
    const disconnectMock = vi.fn();

    class MockIntersectionObserver {
      private cb: IntersectionObserverCallback;
      constructor(cb: IntersectionObserverCallback) {
        this.cb = cb;
      }
      observe(el: Element) {
        callbacks.set(el, this.cb);
        observeMock(el);
      }
      unobserve(el: Element) {
        callbacks.delete(el);
      }
      disconnect() {
        disconnectMock();
      }
    }

    vi.stubGlobal("IntersectionObserver", MockIntersectionObserver);
    try {
      const manyEvents: LinkedEventEntry[] = Array.from({ length: 30 }, (_, i) => ({
        id: `evt-${i}`,
        path: `events/2026-11-${String((i % 28) + 1).padStart(2, "0")}T10-00-00.md`,
        title: `Event ${i + 1}`,
        createdAt: `2026-11-${String((i % 28) + 1).padStart(2, "0")}T10:00:00`,
        body: `Body ${i + 1}`,
      }));

      render(<NoteEventsFooter events={manyEvents} onOpenEvent={vi.fn()} />);

      // Initially only the first batch is mounted; remaining slots are lightweight placeholders.
      expect(screen.getAllByTestId("note-footer-event").length).toBeLessThan(30);
      const placeholders = screen.getAllByTestId("note-footer-event-placeholder");
      expect(placeholders.length).toBeGreaterThan(0);

      // Simulate scrolling a placeholder into the viewport.
      const targetSlot = placeholders[0].parentElement!;
      const cb = callbacks.get(targetSlot);
      expect(cb).toBeDefined();
      act(() => {
        cb!(
          [{ target: targetSlot, isIntersecting: true } as unknown as IntersectionObserverEntry],
          {} as IntersectionObserver,
        );
      });
      expect(screen.getAllByTestId("note-footer-event").length).toBeGreaterThan(12);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("truncates huge event bodies in collapsed preview mode and renders full body when clicked", () => {
    const hugeBody = Array.from({ length: 200 }, (_, i) => `Line ${i + 1}: ${"x".repeat(60)}`).join("\n");
    const events: LinkedEventEntry[] = [
      {
        id: "evt-huge",
        path: "events/2026-11-28T10-45-00.md",
        title: "Huge Event",
        createdAt: "2026-11-28T10:45:00",
        body: hugeBody,
      },
    ];

    render(<NoteEventsFooter events={events} onOpenEvent={vi.fn()} />);
    const bodyContainer = document.querySelector(".bd-event-card-body") as HTMLElement;
    const getBodyDoc = () =>
      EditorView.findFromDOM(bodyContainer.querySelector(".cm-content")!)!.state.doc.toString();
    expect(getBodyDoc().length).toBeLessThan(5000);

    fireEvent.click(bodyContainer);
    expect(getBodyDoc()).toBe(hugeBody);
  });

  it("keeps the active search card mounted even when IntersectionObserver reports isIntersecting: false", () => {
    const callbacks = new Map<Element, IntersectionObserverCallback>();
    class MockIntersectionObserver {
      private cb: IntersectionObserverCallback;
      constructor(cb: IntersectionObserverCallback) {
        this.cb = cb;
      }
      observe(el: Element) {
        callbacks.set(el, this.cb);
      }
      unobserve(el: Element) {
        callbacks.delete(el);
      }
      disconnect() {
        callbacks.clear();
      }
    }

    vi.stubGlobal("IntersectionObserver", MockIntersectionObserver);
    try {
      const manyEvents: LinkedEventEntry[] = Array.from({ length: 20 }, (_, i) => ({
        id: `evt-${i}`,
        path: `events/2024-01-${String(20 - i).padStart(2, "0")}T10-00-00.md`,
        title: `Event ${i + 1}`,
        createdAt: `2024-01-${String(20 - i).padStart(2, "0")}T10:00:00`,
        body: i === 19 ? "Old event mentioning Okta SSO." : `Regular event ${i + 1}`,
      }));

      const { container } = render(
        <NoteEventsFooter
          events={manyEvents}
          onOpenEvent={vi.fn()}
          searchHighlight={{
            query: "Okta",
            caseSensitive: false,
            activeEventId: "evt-19",
            activeMatchInCard: 0,
          }}
        />,
      );

      const activeMark = container.querySelector(".bd-search-match-active");
      expect(activeMark).not.toBeNull();
      const activeSlot = activeMark!.closest("[data-testid='note-footer-event']")!.parentElement!;
      const cb = callbacks.get(activeSlot);
      expect(cb).toBeDefined();

      // Simulate IntersectionObserver firing false while the card is off-screen
      act(() => {
        cb!(
          [{ target: activeSlot, isIntersecting: false } as unknown as IntersectionObserverEntry],
          {} as IntersectionObserver,
        );
      });

      expect(container.querySelector(".bd-search-match-active")).not.toBeNull();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("scrolls .bd-event-card-body to active match when match is past the 60-line collapsed preview", async () => {
    const longLines = Array.from({ length: 70 }, (_, i) =>
      i === 68 ? "Line 69: Okta SSO cutover" : `Line ${i + 1}: regular meeting notes`,
    ).join("\n");
    const events: LinkedEventEntry[] = [
      {
        id: "evt-deep",
        path: "events/2024-06-01T10-00-00.md",
        title: "Deep Event",
        createdAt: "2024-06-01T10:00:00",
        body: longLines,
      },
    ];

    const { container } = render(
      <NoteEventsFooter
        events={events}
        onOpenEvent={vi.fn()}
        searchHighlight={{
          query: "Okta",
          caseSensitive: false,
          activeEventId: "evt-deep",
          activeMatchInCard: 0,
        }}
      />,
    );

    const bodyEl = container.querySelector(".bd-event-card-body") as HTMLElement;
    Object.defineProperty(bodyEl, "clientHeight", { value: 300, configurable: true });
    Object.defineProperty(bodyEl, "scrollHeight", { value: 1500, configurable: true });
    bodyEl.getBoundingClientRect = () =>
      ({ top: 0, bottom: 300, height: 300, left: 0, right: 500, width: 500, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect;

    await waitFor(() => {
      const activeMark = container.querySelector(".bd-search-match-active") as HTMLElement | null;
      expect(activeMark).not.toBeNull();
      activeMark!.getBoundingClientRect = () =>
        ({ top: 900, bottom: 920, height: 20, left: 0, right: 50, width: 50, x: 0, y: 900, toJSON: () => ({}) }) as DOMRect;
    });

    await waitFor(() => {
      expect(bodyEl.scrollTop).toBeGreaterThan(0);
    });
  });

  it("scrolls .bd-event-card-body when event.body arrives after initial mount with activeSearchMatchInCard", async () => {
    const baseEvents: LinkedEventEntry[] = [
      {
        id: "evt-async",
        path: "events/2024-10-15T10-00-00.md",
        title: "Async Event",
        createdAt: "2024-10-15T10:00:00",
      },
    ];
    const longLines = Array.from({ length: 70 }, (_, i) =>
      i === 68 ? "Line 69: Okta SSO cutover" : `Line ${i + 1}: regular meeting notes`,
    ).join("\n");

    const { container, rerender } = render(
      <NoteEventsFooter
        events={baseEvents}
        onOpenEvent={vi.fn()}
        searchHighlight={{
          query: "Okta",
          caseSensitive: false,
          activeEventId: "evt-async",
          activeMatchInCard: 0,
        }}
      />,
    );

    const bodyEl = container.querySelector(".bd-event-card-body") as HTMLElement;
    Object.defineProperty(bodyEl, "clientHeight", { value: 300, configurable: true });
    Object.defineProperty(bodyEl, "scrollHeight", { value: 1500, configurable: true });
    bodyEl.getBoundingClientRect = () =>
      ({ top: 0, bottom: 300, height: 300, left: 0, right: 500, width: 500, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect;

    rerender(
      <NoteEventsFooter
        events={[{ ...baseEvents[0], body: longLines }]}
        onOpenEvent={vi.fn()}
        searchHighlight={{
          query: "Okta",
          caseSensitive: false,
          activeEventId: "evt-async",
          activeMatchInCard: 0,
        }}
      />,
    );

    await waitFor(() => {
      const activeMark = container.querySelector(".bd-search-match-active") as HTMLElement | null;
      expect(activeMark).not.toBeNull();
      activeMark!.getBoundingClientRect = () =>
        ({ top: 900, bottom: 920, height: 20, left: 0, right: 50, width: 50, x: 0, y: 900, toJSON: () => ({}) }) as DOMRect;
    });

    await waitFor(() => {
      expect(bodyEl.scrollTop).toBeGreaterThan(0);
    });
  });
});
