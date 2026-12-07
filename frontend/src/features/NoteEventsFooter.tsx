import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { parseTimestampMs } from "./dateHelpers";
import { EventCard } from "./EventCard";
import { useOptimisticTodoToggle } from "./useOptimisticTodoToggle";
import type { LinkedEventEntry, NoteEventsFooterProps } from "./types";

const DEFAULT_CARD_HEIGHT_PX = 140;

interface VirtualizedEventSlotProps {
  event: LinkedEventEntry;
  initiallyVisible: boolean;
  observeSlot: (el: Element, onChange: (visible: boolean) => void) => () => void;
  heightCache: Map<string, number>;
  isCompleted: (todoId: string, initialCompleted: boolean) => boolean;
  onToggleTodo: (todoId: string, completed: boolean) => void | Promise<void>;
  onOpenEvent: (eventPath: string) => void;
  searchQuery: string;
  searchCaseSensitive: boolean;
  activeSearchMatchInCard: number | null;
}

const VirtualizedEventSlot = memo(function VirtualizedEventSlot({
  event,
  initiallyVisible,
  observeSlot,
  heightCache,
  isCompleted,
  onToggleTodo,
  onOpenEvent,
  searchQuery,
  searchCaseSensitive,
  activeSearchMatchInCard,
}: VirtualizedEventSlotProps) {
  const slotRef = useRef<HTMLDivElement>(null);
  const [visible, setVisible] = useState(initiallyVisible);
  const isSearchActiveCard = activeSearchMatchInCard !== null;
  const effectiveVisible = visible || isSearchActiveCard;

  useEffect(() => {
    if (isSearchActiveCard) {
      setVisible(true);
    }
  }, [isSearchActiveCard]);

  useEffect(() => {
    const el = slotRef.current;
    if (!el) return;
    return observeSlot(el, (nextVisible) => {
      setVisible(nextVisible);
    });
  }, [observeSlot]);

  useEffect(() => {
    if (!effectiveVisible) return;
    const raf = window.requestAnimationFrame(() => {
      if (slotRef.current) {
        const measured = slotRef.current.offsetHeight;
        if (measured > 0) {
          heightCache.set(event.id, measured);
        }
      }
    });
    return () => window.cancelAnimationFrame(raf);
  }, [effectiveVisible, event, heightCache]);

  const placeholderHeight = heightCache.get(event.id) ?? DEFAULT_CARD_HEIGHT_PX;

  return (
    <div ref={slotRef}>
      {effectiveVisible ? (
        <EventCard
          event={event}
          showDate={true}
          testId="note-footer-event"
          isCompleted={isCompleted}
          onToggleTodo={onToggleTodo}
          onOpenEvent={onOpenEvent}
          searchQuery={searchQuery}
          searchCaseSensitive={searchCaseSensitive}
          activeSearchMatchInCard={activeSearchMatchInCard}
        />
      ) : (
        <div
          data-testid="note-footer-event-placeholder"
          aria-hidden="true"
          style={{ height: `${placeholderHeight}px` }}
        />
      )}
    </div>
  );
});

export function NoteEventsFooter({
  events,
  onOpenEvent,
  onToggleTodo,
  isLiveUpdating = true,
  isLoadingEvents = false,
  searchHighlight,
}: NoteEventsFooterProps) {
  const { isCompleted, toggleError, handleToggle } = useOptimisticTodoToggle(onToggleTodo);

  // Hybrid Note ## Events footer must strictly sort newest at top.
  // Precompute timestamps once per event so sorting large lists avoids O(N log N) regex/Date.parse calls.
  const sortedEvents = useMemo(() => {
    return events
      .map((event) => ({ event, ts: parseTimestampMs(event.createdAt) }))
      .sort((a, b) => b.ts - a.ts)
      .map((item) => item.event);
  }, [events]);

  const supportsIntersectionObserver = typeof IntersectionObserver !== "undefined";
  const INITIAL_RENDER_COUNT = 12;
  const RENDER_CHUNK_SIZE = 6;
  const CHUNK_DELAY_MS = 50;
  const SCROLL_PAUSE_MS = 350;
  const [renderedCount, setRenderedCount] = useState(INITIAL_RENDER_COUNT);
  const lastScrollAtRef = useRef(0);
  const sectionRef = useRef<HTMLElement>(null);
  const heightCacheRef = useRef<Map<string, number>>(new Map());
  const slotCallbacksRef = useRef<Map<Element, (visible: boolean) => void>>(new Map());
  const observerRef = useRef<IntersectionObserver | null>(null);

  useEffect(() => {
    if (!supportsIntersectionObserver) return;
    const scrollRoot =
      sectionRef.current?.closest(".bd-editor-scroller") ??
      sectionRef.current?.closest(".cm-scroller") ??
      null;
    const observer = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          slotCallbacksRef.current.get(entry.target)?.(entry.isIntersecting);
        }
      },
      { root: scrollRoot, rootMargin: "1000px 0px" },
    );
    observerRef.current = observer;
    const slotCallbacks = slotCallbacksRef.current;
    for (const el of slotCallbacks.keys()) {
      observer.observe(el);
    }
    return () => {
      observer.disconnect();
      observerRef.current = null;
      slotCallbacks.clear();
    };
  }, [supportsIntersectionObserver]);

  const observeSlot = useCallback((el: Element, onChange: (visible: boolean) => void) => {
    slotCallbacksRef.current.set(el, onChange);
    observerRef.current?.observe(el);
    return () => {
      slotCallbacksRef.current.delete(el);
      observerRef.current?.unobserve(el);
    };
  }, []);

  useEffect(() => {
    const onScrollActivity = () => {
      lastScrollAtRef.current = Date.now();
    };
    document.addEventListener("scroll", onScrollActivity, { capture: true, passive: true });
    document.addEventListener("wheel", onScrollActivity, { capture: true, passive: true });
    return () => {
      document.removeEventListener("scroll", onScrollActivity, { capture: true });
      document.removeEventListener("wheel", onScrollActivity, { capture: true });
    };
  }, []);

  useEffect(() => {
    if (supportsIntersectionObserver) return;
    if (renderedCount >= sortedEvents.length) return;
    let timer: number | undefined;
    let idleId: number | undefined;
    const scheduleNext = () => {
      const elapsed = Date.now() - lastScrollAtRef.current;
      const delay = elapsed < SCROLL_PAUSE_MS ? SCROLL_PAUSE_MS - elapsed : CHUNK_DELAY_MS;
      timer = window.setTimeout(() => {
        const sinceScroll = Date.now() - lastScrollAtRef.current;
        if (sinceScroll < SCROLL_PAUSE_MS) {
          scheduleNext();
          return;
        }
        const commitChunk = () => {
          if (Date.now() - lastScrollAtRef.current < SCROLL_PAUSE_MS) {
            scheduleNext();
            return;
          }
          setRenderedCount((prev) => Math.min(sortedEvents.length, prev + RENDER_CHUNK_SIZE));
        };
        if (typeof window.requestIdleCallback === "function") {
          idleId = window.requestIdleCallback(commitChunk, { timeout: 150 });
        } else {
          commitChunk();
        }
      }, delay);
    };
    scheduleNext();
    return () => {
      if (timer !== undefined) {
        window.clearTimeout(timer);
      }
      if (idleId !== undefined && typeof window.cancelIdleCallback === "function") {
        window.cancelIdleCallback(idleId);
      }
    };
  }, [supportsIntersectionObserver, renderedCount, sortedEvents.length]);

  const showLoadingBadge =
    isLoadingEvents || (!supportsIntersectionObserver && renderedCount < sortedEvents.length);

  return (
    <section
      ref={sectionRef}
      className="bd-note-events-footer"
      aria-label="Linked Events Footer"
      style={{ marginTop: "32px", overflowAnchor: "none" }}
    >
      <div className="bd-daily-card-header">
        <h2
          style={{
            margin: 0,
            fontSize: "1.35em",
            fontWeight: 600,
            lineHeight: 1.3,
            color: "var(--bd-text, #dcdfe4)",
          }}
        >
          Events
        </h2>
        {showLoadingBadge ? (
          <span
            className="bd-live-badge"
            role="status"
            style={{ fontWeight: 700, color: "var(--bd-pill-text, #e5c07b)" }}
          >
            Loading events...
          </span>
        ) : isLiveUpdating ? (
          <span className="bd-live-badge">● Live Updating</span>
        ) : null}
      </div>

      {toggleError ? (
        <div role="alert" className="bd-alert-error">
          Failed to update todo: {toggleError}
        </div>
      ) : null}

      {sortedEvents.length === 0 ? (
        <p style={{ color: "var(--bd-text-faint, #7f848e)", fontSize: "12px" }}>No linked events yet.</p>
      ) : supportsIntersectionObserver ? (
        sortedEvents.map((event, idx) => (
          <VirtualizedEventSlot
            key={event.id}
            event={event}
            initiallyVisible={idx < INITIAL_RENDER_COUNT}
            observeSlot={observeSlot}
            heightCache={heightCacheRef.current}
            isCompleted={isCompleted}
            onToggleTodo={handleToggle}
            onOpenEvent={onOpenEvent}
            searchQuery={searchHighlight?.query ?? ""}
            searchCaseSensitive={Boolean(searchHighlight?.caseSensitive)}
            activeSearchMatchInCard={
              searchHighlight?.activeEventId === event.id
                ? (searchHighlight.activeMatchInCard ?? null)
                : null
            }
          />
        ))
      ) : (
        sortedEvents.slice(0, renderedCount).map((event) => (
          <EventCard
            key={event.id}
            event={event}
            showDate={true}
            testId="note-footer-event"
            isCompleted={isCompleted}
            onToggleTodo={handleToggle}
            onOpenEvent={onOpenEvent}
            searchQuery={searchHighlight?.query ?? ""}
            searchCaseSensitive={Boolean(searchHighlight?.caseSensitive)}
            activeSearchMatchInCard={
              searchHighlight?.activeEventId === event.id
                ? (searchHighlight.activeMatchInCard ?? null)
                : null
            }
          />
        ))
      )}
    </section>
  );
}
