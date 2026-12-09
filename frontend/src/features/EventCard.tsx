import { memo, useEffect, useMemo, useRef, useState } from "react";
import { MarkdownLiveEditor } from "../editor/MarkdownLiveEditor";
import { ThemeIcon } from "../theme";
import { formatDisplayTimestamp, formatShortTime } from "./dateHelpers";
import { getEventCategoryMeta } from "./eventCategories";
import { findMatchOffsets, renderHighlightedText } from "./highlightText";
import { useMarkdownPreviewContext } from "./MarkdownPreviewContext";
import type { DailyEventEntry, LinkedEventEntry } from "./types";

export interface EventCardProps {
  event: DailyEventEntry | LinkedEventEntry;
  showDate?: boolean;
  testId?: string;
  isCompleted: (todoId: string, initialCompleted: boolean) => boolean;
  onToggleTodo: (todoId: string, completed: boolean) => void | Promise<void>;
  onOpenEvent: (eventPath: string) => void;
  searchQuery?: string;
  searchCaseSensitive?: boolean;
  activeSearchMatchInCard?: number | null;
}

const PREVIEW_BODY_MAX_CHARS = 4000;
const PREVIEW_BODY_MAX_LINES = 60;

function truncatePreviewBody(body: string): string {
  let end = Math.min(body.length, PREVIEW_BODY_MAX_CHARS);
  let lines = 0;
  for (let i = 0; i < end; i++) {
    if (body.charCodeAt(i) === 10) {
      lines++;
      if (lines >= PREVIEW_BODY_MAX_LINES) {
        end = i;
        break;
      }
    }
  }
  return end < body.length ? body.slice(0, end) : body;
}

function scrollElementIntoContainer(container: HTMLElement, target: HTMLElement) {
  const cRect = container.getBoundingClientRect();
  const tRect = target.getBoundingClientRect();
  const targetCenter = tRect.top + tRect.height / 2;
  const containerCenter = cRect.top + cRect.height / 2;
  const nextTop = container.scrollTop + (targetCenter - containerCenter);
  const maxTop = Math.max(0, container.scrollHeight - container.clientHeight);
  container.scrollTop = Math.max(0, Math.min(maxTop, nextTop));
}

function findOuterScrollableAncestor(el: HTMLElement): HTMLElement | null {
  const editorScroller = (el.closest(".bd-editor-scroller") ?? el.closest(".cm-scroller")) as HTMLElement | null;
  if (editorScroller && editorScroller.clientHeight > 0) {
    return editorScroller;
  }
  let parent = el.parentElement;
  while (parent && parent !== document.body && parent !== document.documentElement) {
    if (parent.clientHeight > 0 && parent.scrollHeight > parent.clientHeight) {
      const overflowY = window.getComputedStyle(parent).overflowY;
      if (overflowY === "auto" || overflowY === "scroll") {
        return parent;
      }
    }
    parent = parent.parentElement;
  }
  return null;
}

/**
 * Shared event card used by both DailyNoteView and NoteEventsFooter so
 * event rendering stays identical across both views.
 */
export const EventCard = memo(function EventCard({
  event,
  showDate = false,
  testId = "daily-event-card",
  isCompleted,
  onToggleTodo,
  onOpenEvent,
  searchQuery = "",
  searchCaseSensitive = false,
  activeSearchMatchInCard = null,
}: EventCardProps) {
  const cardRef = useRef<HTMLElement>(null);
  const [bodyScrollable, setBodyScrollable] = useState(activeSearchMatchInCard !== null);
  const searchExpandedRef = useRef(activeSearchMatchInCard !== null);
  const previewCtx = useMarkdownPreviewContext();
  const externalSearch = useMemo(
    () =>
      searchQuery
        ? {
            query: searchQuery,
            caseSensitive: searchCaseSensitive,
            activeMatchIndex: activeSearchMatchInCard === null ? null : undefined,
          }
        : undefined,
    [searchQuery, searchCaseSensitive, activeSearchMatchInCard],
  );

  useEffect(() => {
    if (activeSearchMatchInCard === null) {
      if (searchExpandedRef.current) {
        searchExpandedRef.current = false;
        const bodyEl = cardRef.current?.querySelector(".bd-event-card-body") as HTMLElement | null;
        if (bodyEl) {
          bodyEl.scrollTop = 0;
        }
        setBodyScrollable(false);
      }
      return;
    }
    if (!bodyScrollable) {
      searchExpandedRef.current = true;
      setBodyScrollable(true);
      return;
    }
    const scrollToActive = (onlyIfOutOfView: boolean) => {
      const card = cardRef.current;
      if (!card) return;
      const activeMark = card.querySelector(".bd-search-match-active") as HTMLElement | null;
      const target = activeMark ?? card;
      const bodyEl = card.querySelector(".bd-event-card-body") as HTMLElement | null;
      if (
        bodyEl &&
        activeMark &&
        bodyEl.contains(activeMark) &&
        bodyEl.clientHeight > 0 &&
        bodyEl.scrollHeight > bodyEl.clientHeight
      ) {
        if (!onlyIfOutOfView) {
          scrollElementIntoContainer(bodyEl, activeMark);
        } else {
          const bRect = bodyEl.getBoundingClientRect();
          const mRect = activeMark.getBoundingClientRect();
          if (mRect.top < bRect.top || mRect.bottom > bRect.bottom) {
            scrollElementIntoContainer(bodyEl, activeMark);
          }
        }
      }
      const outerScroller = findOuterScrollableAncestor(card);
      if (outerScroller) {
        if (!onlyIfOutOfView) {
          scrollElementIntoContainer(outerScroller, target);
        } else {
          const cRect = outerScroller.getBoundingClientRect();
          const tRect = target.getBoundingClientRect();
          if (tRect.top < cRect.top + 8 || tRect.bottom > cRect.bottom - 8) {
            scrollElementIntoContainer(outerScroller, target);
          }
        }
      } else if (!onlyIfOutOfView) {
        target.scrollIntoView?.({ block: "center" });
      }
    };

    const raf = window.requestAnimationFrame(() => scrollToActive(false));
    const footerEl = cardRef.current?.closest(".bd-note-events-footer") ?? null;
    const outerForDisconnect = cardRef.current ? findOuterScrollableAncestor(cardRef.current) : null;
    let footerObserver: ResizeObserver | undefined;
    const stopObserving = () => {
      footerObserver?.disconnect();
      footerObserver = undefined;
    };
    if (footerEl && typeof ResizeObserver !== "undefined") {
      footerObserver = new ResizeObserver(() => scrollToActive(true));
      footerObserver.observe(footerEl);
    }
    outerForDisconnect?.addEventListener("wheel", stopObserving, { passive: true, once: true });
    outerForDisconnect?.addEventListener("pointerdown", stopObserving, { passive: true, once: true });
    const settleTimer = window.setTimeout(() => {
      scrollToActive(true);
      stopObserving();
    }, 600);
    return () => {
      window.cancelAnimationFrame(raf);
      window.clearTimeout(settleTimer);
      outerForDisconnect?.removeEventListener("wheel", stopObserving);
      outerForDisconnect?.removeEventListener("pointerdown", stopObserving);
      stopObserving();
    };
  }, [activeSearchMatchInCard, bodyScrollable, event.body, event.title, searchQuery, searchCaseSensitive]);

  const displayedBody = event.body
    ? bodyScrollable
      ? event.body
      : truncatePreviewBody(event.body)
    : "";
  const titleMatchCount = searchQuery
    ? findMatchOffsets(event.title, searchQuery, searchCaseSensitive).length
    : 0;
  const activeTitleMatch =
    activeSearchMatchInCard !== null && activeSearchMatchInCard < titleMatchCount
      ? activeSearchMatchInCard
      : null;
  const activeBodyMatch =
    activeSearchMatchInCard !== null && activeSearchMatchInCard >= titleMatchCount
      ? activeSearchMatchInCard - titleMatchCount
      : null;
  const resolvedExternalSearch = useMemo(
    () =>
      externalSearch
        ? {
            ...externalSearch,
            activeMatchIndex: activeBodyMatch,
          }
        : undefined,
    [externalSearch, activeBodyMatch],
  );

  const categoryMeta = getEventCategoryMeta(event.category);

  return (
    <article ref={cardRef} className="bd-daily-card" data-testid={testId}>
      <div className="bd-daily-card-header">
        <div style={{ display: "inline-flex", alignItems: "center", gap: "6px", minWidth: 0 }}>
          <span
            data-testid="event-category-icon"
            aria-label={`Category: ${categoryMeta.label}`}
            title={categoryMeta.label}
            style={{
              display: "inline-flex",
              alignItems: "center",
              color: "var(--bd-link-color, #61afef)",
              flexShrink: 0,
            }}
          >
            <ThemeIcon name={categoryMeta.icon} size={14} />
          </span>
          <button
            type="button"
            className="bd-btn-link"
            style={{ fontSize: "15px" }}
            onClick={() => onOpenEvent(event.path)}
          >
            <strong>
              {searchQuery
                ? renderHighlightedText(event.title, searchQuery, searchCaseSensitive, activeTitleMatch)
                : event.title}
            </strong>
          </button>
        </div>
        <button
          type="button"
          className="bd-btn"
          aria-label="Open Event Tab"
          title="Open Event Tab"
          style={{
            display: "inline-flex",
            alignItems: "center",
            justifyContent: "center",
            padding: "4px 6px",
          }}
          onClick={() => onOpenEvent(event.path)}
        >
          <ThemeIcon name="undock" size={14} />
        </button>
      </div>

      <div className="bd-feature-controls">
        <span className="bd-pill" style={{ fontSize: "13px" }}>
          {showDate ? formatDisplayTimestamp(event.createdAt) : formatShortTime(event.createdAt)}
        </span>
      </div>

      <div
        className="bd-event-card-body"
        tabIndex={-1}
        onClick={(e) => {
          if (
            e.target !== e.currentTarget &&
            (e.target as HTMLElement).closest("input, button, a, label, .bd-wikilink, [data-wikilink]")
          ) {
            return;
          }
          if (bodyScrollable) {
            searchExpandedRef.current = false;
            e.currentTarget.scrollTop = 0;
            setBodyScrollable(false);
          } else {
            searchExpandedRef.current = false;
            setBodyScrollable(true);
          }
        }}
        onBlur={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
            searchExpandedRef.current = false;
            e.currentTarget.scrollTop = 0;
            setBodyScrollable(false);
          }
        }}
        style={{
          lineHeight: 1.5,
          maxHeight: "calc(var(--bd-event-card-max-lines, 20) * 1.5em)",
          overflowY: bodyScrollable ? "auto" : "hidden",
          outline: "none",
          display: "block",
        }}
      >
        {displayedBody ? (
          <MarkdownLiveEditor
            readOnly
            isEvent
            value={displayedBody}
            themeMode={previewCtx.themeMode}
            timeFormat={previewCtx.timeFormat}
            codeBlockRegistry={previewCtx.codeBlockRegistry}
            renderEmbedWidget={previewCtx.renderEmbedWidget}
            availableWikiTargets={previewCtx.availableWikiTargets}
            availableTodoCategories={previewCtx.availableTodoCategories}
            onOpenOrCreateWikiLink={previewCtx.onOpenOrCreateWikiLink}
            onOpenExternalUrl={previewCtx.onOpenExternalUrl}
            externalSearch={resolvedExternalSearch}
          />
        ) : null}

        {event.links && event.links.length > 0 ? (
          <div className="bd-feature-controls" style={{ marginTop: displayedBody ? "8px" : undefined }}>
            {event.links.map((link) => (
              <span key={link} className="bd-pill">
                {link}
              </span>
            ))}
          </div>
        ) : null}

        {event.todos && event.todos.length > 0 ? (
          <div
            className="bd-todo-group"
            style={{ marginTop: displayedBody || (event.links && event.links.length > 0) ? "8px" : undefined }}
          >
            {event.todos.map((todo) => {
              const completed = isCompleted(todo.id, todo.completed);
              return (
                <label
                  key={todo.id}
                  className={`bd-todo-main${completed ? " bd-todo-row--completed" : ""}`}
                >
                  <input
                    type="checkbox"
                    checked={completed}
                    aria-label={`Toggle todo ${todo.text}`}
                    onChange={(e) => {
                      void onToggleTodo(todo.id, e.target.checked);
                    }}
                  />
                  <span className="bd-todo-text">{todo.text}</span>
                  {todo.category ? (
                    <span className="bd-pill bd-pill-category">{todo.category}</span>
                  ) : null}
                  {todo.due ? <span className="bd-pill">due: {todo.due}</span> : null}
                </label>
              );
            })}
          </div>
        ) : null}
      </div>
    </article>
  );
});
