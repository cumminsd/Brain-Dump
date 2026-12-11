import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { DocumentFindBar } from "../editor/DocumentFindBar";
import { ThemeIcon } from "../theme";
import {
  getLocalTodayIsoDate,
  parseTimestampMs,
  shiftIsoDate,
} from "./dateHelpers";
import { EventCard } from "./EventCard";
import { findMatchOffsets } from "./highlightText";
import { useOptimisticTodoToggle } from "./useOptimisticTodoToggle";
import type { DailyNoteViewProps } from "./types";

export function DailyNoteView({
  date,
  events,
  sortOrder = "oldest",
  onNavigateDate,
  onOpenEvent,
  onToggleTodo,
  onPrint,
  todayDate,
}: DailyNoteViewProps) {
  const { isCompleted, toggleError, handleToggle } = useOptimisticTodoToggle(onToggleTodo);

  const sortedEvents = useMemo(() => {
    return [...events].sort((a, b) => {
      const diff = parseTimestampMs(a.createdAt) - parseTimestampMs(b.createdAt);
      return sortOrder === "newest" ? -diff : diff;
    });
  }, [events, sortOrder]);

  const resolvedToday = todayDate ?? getLocalTodayIsoDate();
  const panelRef = useRef<HTMLElement>(null);
  const findInputRef = useRef<HTMLInputElement>(null);
  const [findOpen, setFindOpen] = useState(false);
  const [findQuery, setFindQueryState] = useState("");
  const [caseSensitive, setCaseSensitiveState] = useState(false);
  const [activeMatchIdx, setActiveMatchIdx] = useState(0);

  const openFindBar = useCallback(() => {
    setFindOpen(true);
    window.requestAnimationFrame(() => {
      findInputRef.current?.focus();
      findInputRef.current?.select();
    });
  }, []);

  const closeFindBar = useCallback(() => {
    setFindOpen(false);
    setFindQueryState("");
    setActiveMatchIdx(0);
  }, []);

  useEffect(() => {
    const paneEl =
      panelRef.current?.closest<HTMLElement>('[data-testid^="workspace-pane-body-"]') ??
      panelRef.current?.closest<HTMLElement>('[data-testid^="workspace-pane-"]');
    if (!paneEl) return undefined;
    const onOpenFind = () => openFindBar();
    paneEl.addEventListener("braindump:open-find", onOpenFind);
    return () => paneEl.removeEventListener("braindump:open-find", onOpenFind);
  }, [openFindBar]);

  const matches = useMemo(() => {
    if (!findOpen || !findQuery) {
      return [] as Array<{ eventId: string; matchInCard: number }>;
    }
    const out: Array<{ eventId: string; matchInCard: number }> = [];
    for (const ev of sortedEvents) {
      const titleCount = findMatchOffsets(ev.title, findQuery, caseSensitive).length;
      const bodyCount = ev.body ? findMatchOffsets(ev.body, findQuery, caseSensitive).length : 0;
      const total = titleCount + bodyCount;
      for (let i = 0; i < total; i++) {
        out.push({ eventId: ev.id, matchInCard: i });
      }
    }
    return out;
  }, [caseSensitive, findOpen, findQuery, sortedEvents]);

  const totalMatches = matches.length;
  const clampedMatchIdx =
    totalMatches > 0 ? ((activeMatchIdx % totalMatches) + totalMatches) % totalMatches : 0;
  const activeMatch = totalMatches > 0 ? matches[clampedMatchIdx] : undefined;

  const setFindQuery = useCallback((next: string) => {
    setFindQueryState(next);
    setActiveMatchIdx(0);
  }, []);

  const toggleCaseSensitive = useCallback(() => {
    setCaseSensitiveState((prev) => !prev);
    setActiveMatchIdx(0);
  }, []);

  const stepMatch = useCallback(
    (delta: number) => {
      if (totalMatches === 0) return;
      setActiveMatchIdx((prev) => (((prev + delta) % totalMatches) + totalMatches) % totalMatches);
    },
    [totalMatches],
  );

  return (
    <section
      ref={panelRef}
      className="bd-feature-panel"
      aria-label={`Daily Note ${date}`}
      onKeyDown={(e) => {
        if (e.key === "Escape" && findOpen) {
          e.preventDefault();
          e.stopPropagation();
          closeFindBar();
          return;
        }
        if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "f" && !e.shiftKey) {
          e.preventDefault();
          e.stopPropagation();
          openFindBar();
        }
      }}
    >
      <header className="bd-feature-toolbar">
        <div className="bd-feature-controls">
          <h1
            style={{
              margin: 0,
              fontSize: "calc(var(--bd-font-size-document, 15px) * 1.8)",
              fontWeight: 700,
              lineHeight: 1.3,
            }}
          >
            {date}
          </h1>
          <span className="bd-pill">Read-Only</span>
        </div>
        <div className="bd-feature-controls">
          {onPrint && (
            <button
              type="button"
              className="bd-btn"
              aria-label="Export / Print PDF"
              title="Export / Print PDF"
              style={{ display: "inline-flex", alignItems: "center", padding: "4px 6px" }}
              onClick={onPrint}
            >
              <ThemeIcon name="printer" size={14} />
            </button>
          )}
          <button
            type="button"
            className="bd-btn"
            aria-label="Find in Daily Note"
            title="Find in Daily Note (Ctrl+F)"
            style={{ display: "inline-flex", alignItems: "center", padding: "4px 6px" }}
            onClick={openFindBar}
          >
            <ThemeIcon name="search" size={14} />
          </button>
          <button
            type="button"
            className="bd-btn"
            aria-label="Previous Day"
            title="Previous Day"
            style={{ display: "inline-flex", alignItems: "center", padding: "4px 6px" }}
            onClick={() => onNavigateDate(shiftIsoDate(date, -1))}
          >
            <ThemeIcon name="chevronLeft" size={14} />
          </button>
          <button
            type="button"
            className="bd-btn"
            aria-label="Today"
            title="Today"
            style={{ display: "inline-flex", alignItems: "center", padding: "4px 6px" }}
            onClick={() => onNavigateDate(resolvedToday)}
          >
            <ThemeIcon name="calendar" size={14} />
          </button>
          <button
            type="button"
            className="bd-btn"
            aria-label="Next Day"
            title="Next Day"
            style={{ display: "inline-flex", alignItems: "center", padding: "4px 6px" }}
            onClick={() => onNavigateDate(shiftIsoDate(date, 1))}
          >
            <ThemeIcon name="chevronRight" size={14} />
          </button>
        </div>
      </header>

      {findOpen && (
        <div
          data-testid="daily-find-sticky"
          style={{
            position: "sticky",
            top: 0,
            zIndex: 20,
            margin: "-14px -14px 0 -14px",
          }}
        >
          <DocumentFindBar
            findInputRef={findInputRef}
            findQuery={findQuery}
            replaceQuery=""
            replaceOpen={false}
            caseSensitive={caseSensitive}
            totalMatches={totalMatches}
            clampedMatchIdx={clampedMatchIdx}
            noteMatchCount={0}
            readOnly={true}
            onFindQueryChange={setFindQuery}
            onReplaceQueryChange={() => undefined}
            onToggleReplace={() => undefined}
            onToggleCaseSensitive={toggleCaseSensitive}
            onStepMatch={stepMatch}
            onReplaceCurrent={() => undefined}
            onReplaceAll={() => undefined}
            onClose={closeFindBar}
          />
        </div>
      )}

      {toggleError ? (
        <div role="alert" className="bd-alert-error">
          Failed to update todo: {toggleError}
        </div>
      ) : null}

      {sortedEvents.length === 0 ? (
        <p style={{ color: "var(--bd-text-faint, #7f848e)" }}>No events recorded for {date}.</p>
      ) : (
        sortedEvents.map((event) => (
          <EventCard
            key={event.id}
            event={event}
            showDate={false}
            testId="daily-event-card"
            isCompleted={isCompleted}
            onToggleTodo={handleToggle}
            onOpenEvent={onOpenEvent}
            searchQuery={findOpen ? findQuery : ""}
            searchCaseSensitive={caseSensitive}
            activeSearchMatchInCard={activeMatch?.eventId === event.id ? activeMatch.matchInCard : null}
          />
        ))
      )}
    </section>
  );
}
