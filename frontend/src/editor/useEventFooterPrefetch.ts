import { Text } from "@codemirror/state";
import type { EditorView } from "@codemirror/view";
import { useEffect, useMemo, useRef, useState } from "react";
import type { DailyEventEntry, LinkedEventEntry } from "../features/types";
import {
  findProtectedEventsFooterSpan,
  parseFooterLinkedEvents,
  protectedEventsFooterSpanField,
} from "./eventsFooterParser";

export interface UseEventFooterPrefetchOptions {
  value: string;
  isEvent: boolean;
  isSourceMode: boolean;
  loadEventCard?: (eventPath: string) => Promise<DailyEventEntry | null>;
  lastScrollAtRef: React.RefObject<number>;
  viewRef?: React.RefObject<EditorView | null>;
}

export interface EventFooterPrefetchResult {
  hasFooter: boolean;
  footerEvents: LinkedEventEntry[];
  eventsLoading: boolean;
}

/**
 * Eagerly prefetches linked event cards in batches (pausing briefly during active scrolling)
 * and returns the merged `LinkedEventEntry[]` list for `NoteEventsFooter` and in-document search.
 */
export function useEventFooterPrefetch({
  value,
  isEvent,
  isSourceMode,
  loadEventCard,
  lastScrollAtRef,
  viewRef,
}: UseEventFooterPrefetchOptions): EventFooterPrefetchResult {
  const prefetchedCardsRef = useRef<Record<string, DailyEventEntry>>({});
  const prevLoadEventCardRef = useRef(loadEventCard);
  const [cacheVersion, setCacheVersion] = useState(0);
  const [eventsLoading, setEventsLoading] = useState(false);

  useEffect(() => {
    if (prevLoadEventCardRef.current !== loadEventCard) {
      prevLoadEventCardRef.current = loadEventCard;
      prefetchedCardsRef.current = {};
      setCacheVersion((v) => v + 1);
    }
  }, [loadEventCard]);

  const { hasFooter, baseEvents } = useMemo(() => {
    if (isEvent) {
      return { hasFooter: false, baseEvents: [] as LinkedEventEntry[] };
    }
    const view = viewRef?.current;
    if (view && view.state.doc.length === value.length) {
      const fieldSpan = view.state.field(protectedEventsFooterSpanField, false);
      if (fieldSpan !== undefined) {
        if (!fieldSpan) {
          return { hasFooter: false, baseEvents: [] as LinkedEventEntry[] };
        }
        return {
          hasFooter: true,
          baseEvents: parseFooterLinkedEvents(view.state.doc.sliceString(fieldSpan.from, fieldSpan.to)),
        };
      }
    }
    const markerIdx = value.lastIndexOf("<!-- braindump:events:start -->");
    const headingIdx = markerIdx < 0 ? value.lastIndexOf("\n## Events") : -1;
    const footerRaw =
      markerIdx >= 0
        ? value.slice(markerIdx)
        : headingIdx >= 0
          ? value.slice(headingIdx)
          : value.startsWith("## Events")
            ? value
            : "";
    if (!footerRaw) {
      return { hasFooter: false, baseEvents: [] as LinkedEventEntry[] };
    }
    const doc = Text.of(footerRaw.split(/\r?\n/));
    const span = findProtectedEventsFooterSpan(doc);
    if (!span) {
      return { hasFooter: false, baseEvents: [] as LinkedEventEntry[] };
    }
    return {
      hasFooter: true,
      baseEvents: parseFooterLinkedEvents(doc.sliceString(span.from, span.to)),
    };
  }, [value, isEvent, viewRef]);

  useEffect(() => {
    if (isSourceMode || isEvent || !loadEventCard || baseEvents.length === 0) {
      setEventsLoading(false);
      return;
    }

    const missing = baseEvents.filter((ev) => !prefetchedCardsRef.current[ev.path]);
    if (missing.length === 0) {
      setEventsLoading(false);
      return;
    }

    let cancelled = false;
    let notifyTimer: number | undefined;
    let batchYieldTimer: number | undefined;
    const SCROLL_IDLE_MS = 350;

    const bumpWhenIdle = () => {
      if (cancelled) return;
      const elapsed = Date.now() - (lastScrollAtRef.current ?? 0);
      if (elapsed < SCROLL_IDLE_MS) {
        if (notifyTimer !== undefined) window.clearTimeout(notifyTimer);
        notifyTimer = window.setTimeout(() => {
          notifyTimer = undefined;
          bumpWhenIdle();
        }, SCROLL_IDLE_MS - elapsed);
        return;
      }
      setCacheVersion((v) => v + 1);
    };

    const yieldBetweenBatches = () =>
      new Promise<void>((resolve) => {
        const elapsed = Date.now() - (lastScrollAtRef.current ?? 0);
        const delay = elapsed < SCROLL_IDLE_MS ? SCROLL_IDLE_MS - elapsed : 30;
        batchYieldTimer = window.setTimeout(() => {
          batchYieldTimer = undefined;
          resolve();
        }, delay);
      });

    setEventsLoading(true);

    const runPrefetch = async () => {
      const BATCH_SIZE = 6;
      const NOTIFY_EVERY_BATCHES = 8;
      try {
        for (let i = 0, batchIdx = 0; i < missing.length; i += BATCH_SIZE, batchIdx++) {
          if (cancelled) return;
          if (batchIdx > 0) {
            await yieldBetweenBatches();
            if (cancelled) return;
          }
          const slice = missing.slice(i, i + BATCH_SIZE);
          const resolved = await Promise.all(
            slice.map(async (ev) => {
              try {
                const card = await loadEventCard(ev.path);
                return { path: ev.path, card };
              } catch (err) {
                console.warn(`[useEventFooterPrefetch] Failed to prefetch event card "${ev.path}":`, err);
                return { path: ev.path, card: null };
              }
            }),
          );
          if (cancelled) return;
          for (const item of resolved) {
            if (item.card) {
              prefetchedCardsRef.current[item.path] = item.card;
            }
          }
          if ((batchIdx + 1) % NOTIFY_EVERY_BATCHES === 0) {
            bumpWhenIdle();
          }
        }
      } finally {
        if (!cancelled) {
          setEventsLoading(false);
          bumpWhenIdle();
        }
      }
    };

    void runPrefetch();
    return () => {
      cancelled = true;
      if (notifyTimer !== undefined) window.clearTimeout(notifyTimer);
      if (batchYieldTimer !== undefined) window.clearTimeout(batchYieldTimer);
    };
  }, [baseEvents, isEvent, isSourceMode, lastScrollAtRef, loadEventCard]);

  const footerEvents = useMemo(() => {
    void cacheVersion;
    if (baseEvents.length === 0) return [];
    return baseEvents.map((ev) => {
      const cached = prefetchedCardsRef.current[ev.path];
      return cached ? { ...ev, ...cached, id: ev.id, path: ev.path } : ev;
    });
  }, [baseEvents, cacheVersion]);

  return {
    hasFooter,
    footerEvents,
    eventsLoading,
  };
}
