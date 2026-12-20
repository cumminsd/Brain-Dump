import { useEffect, useState } from "react";
import { formatTimePart, normalizeDisplayPath, type TimeFormat } from "../../features/dateHelpers";
import { getEventCategoryMeta } from "../../features/eventCategories";
import { ThemeIcon } from "../../theme";
import type { ExplorerItem, ItemContextMenuTarget } from "./types";

interface CalendarEventEntry {
  date: string;
  time: string;
  title: string;
  category?: string;
  name: string;
  path: string;
}

const EVENT_PATH_RE = /^events\/(\d{4}-\d{2}-\d{2})T(\d{2})-(\d{2})(?:-(\d{2}))?(?:-[^/]+)?\.md$/i;
const MONTH_NAMES = [
  "January",
  "February",
  "March",
  "April",
  "May",
  "June",
  "July",
  "August",
  "September",
  "October",
  "November",
  "December",
] as const;
const MONTH_SHORT_NAMES = [
  "Jan",
  "Feb",
  "Mar",
  "Apr",
  "May",
  "Jun",
  "Jul",
  "Aug",
  "Sep",
  "Oct",
  "Nov",
  "Dec",
] as const;
const WEEKDAY_LABELS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"] as const;

/** Today's date in the user's local timezone as `YYYY-MM-DD`. */
export function localIsoDate(now: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

function parseEventFileMetadata(item: ExplorerItem): CalendarEventEntry | null {
  if (item.isDir) return null;
  const clean = normalizeDisplayPath(item.path);
  const fallbackTitle = item.name.replace(/\.md$/i, "");
  if (item.eventDate && item.eventTime) {
    return {
      date: item.eventDate,
      time: item.eventTime,
      title: item.title?.trim() || fallbackTitle,
      category: item.category,
      name: clean.split("/").pop() || item.name,
      path: clean,
    };
  }
  const match = EVENT_PATH_RE.exec(clean);
  if (!match) return null;
  const [, date, hh, mm] = match;
  return {
    date,
    time: `${hh}:${mm}`,
    title: item.title?.trim() || fallbackTitle,
    category: item.category,
    name: clean.split("/").pop() || item.name,
    path: clean,
  };
}

function parseIsoDateParts(iso: string): { year: number; month: number; day: number } {
  const [y, m, d] = iso.split("-").map((n) => Number.parseInt(n, 10));
  if (!Number.isFinite(y) || !Number.isFinite(m) || !Number.isFinite(d)) {
    const now = new Date();
    return { year: now.getFullYear(), month: now.getMonth(), day: now.getDate() };
  }
  return { year: y, month: m - 1, day: d };
}

function buildCalendarMonthGrid(
  year: number,
  monthZeroBased: number,
): Array<{ date: string; day: number; inMonth: boolean }> {
  const firstOfMonth = new Date(year, monthZeroBased, 1);
  const startWeekday = firstOfMonth.getDay();
  const gridStart = new Date(year, monthZeroBased, 1 - startWeekday);
  const cells: Array<{ date: string; day: number; inMonth: boolean }> = [];
  for (let i = 0; i < 42; i += 1) {
    const cellDate = new Date(gridStart.getFullYear(), gridStart.getMonth(), gridStart.getDate() + i);
    cells.push({
      date: localIsoDate(cellDate),
      day: cellDate.getDate(),
      inMonth: cellDate.getMonth() === monthZeroBased && cellDate.getFullYear() === year,
    });
  }
  return cells;
}

export interface CalendarPanelProps {
  files: ExplorerItem[];
  todayDate?: string;
  timeFormat?: TimeFormat;
  onOpenUri?: (uri: string, title?: string) => void;
  onOpenItemContextMenu: (target: ItemContextMenuTarget) => void;
}

export function CalendarPanel({
  files,
  todayDate,
  timeFormat,
  onOpenUri,
  onOpenItemContextMenu,
}: CalendarPanelProps) {
  const resolvedToday = todayDate ?? localIsoDate(new Date());
  const [selectedDate, setSelectedDate] = useState<string>(resolvedToday);
  const [viewMonth, setViewMonth] = useState<{ year: number; month: number }>(() => {
    const parts = parseIsoDateParts(resolvedToday);
    return { year: parts.year, month: parts.month };
  });

  useEffect(() => {
    if (!todayDate) return;
    setSelectedDate(todayDate);
    const parts = parseIsoDateParts(todayDate);
    setViewMonth({ year: parts.year, month: parts.month });
  }, [todayDate]);

  const eventsByDate = new Map<string, CalendarEventEntry[]>();
  for (const item of files) {
    const parsed = parseEventFileMetadata(item);
    if (!parsed) continue;
    const list = eventsByDate.get(parsed.date) ?? [];
    list.push(parsed);
    eventsByDate.set(parsed.date, list);
  }
  for (const list of eventsByDate.values()) {
    list.sort((a, b) => a.time.localeCompare(b.time) || a.path.localeCompare(b.path));
  }
  const selectedDayEvents = eventsByDate.get(selectedDate) ?? [];
  const calendarCells = buildCalendarMonthGrid(viewMonth.year, viewMonth.month);
  const baseYear = parseIsoDateParts(resolvedToday).year;
  let minYear = Math.min(baseYear - 15, viewMonth.year);
  let maxYear = Math.max(baseYear + 5, viewMonth.year);
  for (const dateKey of eventsByDate.keys()) {
    const yr = Number(dateKey.slice(0, 4));
    if (Number.isFinite(yr)) {
      if (yr < minYear) minYear = yr;
      if (yr > maxYear) maxYear = yr;
    }
  }
  const calendarYears: number[] = [];
  for (let y = minYear; y <= maxYear; y++) {
    calendarYears.push(y);
  }

  return (
    <div
      style={{
        display: "flex",
        flexDirection: "column",
        gap: "10px",
        flex: 1,
        minHeight: 0,
        overflow: "hidden",
      }}
    >
      <div
        style={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          gap: "4px",
          paddingRight: "10px",
        }}
      >
        <button
          type="button"
          aria-label="Previous month"
          onClick={() =>
            setViewMonth((prev) =>
              prev.month === 0 ? { year: prev.year - 1, month: 11 } : { year: prev.year, month: prev.month - 1 },
            )
          }
          style={{
            background: "transparent",
            color: "var(--bd-text-muted, #9da5b4)",
            border: "1px solid var(--bd-border, #282c34)",
            borderRadius: "4px",
            padding: "2px 7px",
            cursor: "pointer",
            fontSize: "inherit",
          }}
        >
          ‹
        </button>
        <div style={{ display: "flex", alignItems: "center", gap: "4px", minWidth: 0 }}>
          <select
            aria-label="Select month"
            className="bd-select"
            value={viewMonth.month}
            onChange={(e) =>
              setViewMonth((prev) => ({ ...prev, month: Number(e.target.value) }))
            }
            style={{ fontSize: "0.85em", fontWeight: 600, padding: "2px 4px" }}
          >
            {MONTH_SHORT_NAMES.map((label, idx) => (
              <option key={label} value={idx} title={MONTH_NAMES[idx]}>
                {label}
              </option>
            ))}
          </select>
          <select
            aria-label="Select year"
            className="bd-select"
            value={viewMonth.year}
            onChange={(e) =>
              setViewMonth((prev) => ({ ...prev, year: Number(e.target.value) }))
            }
            style={{ fontSize: "0.85em", fontWeight: 600, padding: "2px 4px" }}
          >
            {calendarYears.map((yr) => (
              <option key={yr} value={yr}>
                {yr}
              </option>
            ))}
          </select>
        </div>
        <div style={{ display: "flex", alignItems: "center", gap: "4px" }}>
          <button
            type="button"
            aria-label="Jump to today"
            onClick={() => {
              const today = todayDate ?? localIsoDate(new Date());
              setSelectedDate(today);
              const parts = parseIsoDateParts(today);
              setViewMonth({ year: parts.year, month: parts.month });
            }}
            style={{
              background: "transparent",
              color: "var(--bd-link-color, #61afef)",
              border: "1px solid var(--bd-border, #282c34)",
              borderRadius: "4px",
              padding: "2px 6px",
              cursor: "pointer",
              fontSize: "0.85em",
            }}
          >
            Today
          </button>
          <button
            type="button"
            aria-label="Next month"
            onClick={() =>
              setViewMonth((prev) =>
                prev.month === 11 ? { year: prev.year + 1, month: 0 } : { year: prev.year, month: prev.month + 1 },
              )
            }
            style={{
              background: "transparent",
              color: "var(--bd-text-muted, #9da5b4)",
              border: "1px solid var(--bd-border, #282c34)",
              borderRadius: "4px",
              padding: "2px 7px",
              cursor: "pointer",
              fontSize: "inherit",
            }}
          >
            ›
          </button>
        </div>
      </div>

      <div
        style={{
          display: "grid",
          gridTemplateColumns: "repeat(7, minmax(0, 1fr))",
          gap: "2px",
          textAlign: "center",
          paddingRight: "10px",
        }}
      >
        {WEEKDAY_LABELS.map((wd) => (
          <div
            key={wd}
            style={{
              fontSize: "0.78em",
              color: "var(--bd-text-muted, #7f848e)",
              padding: "2px 0",
              fontWeight: 600,
            }}
          >
            {wd}
          </div>
        ))}
        {calendarCells.map((cell) => {
          const isSelected = cell.date === selectedDate;
          const isToday = cell.date === resolvedToday;
          const dayEventCount = eventsByDate.get(cell.date)?.length ?? 0;
          const dotCount =
            dayEventCount === 0 ? 0 : dayEventCount <= 2 ? 1 : dayEventCount <= 5 ? 2 : 3;
          return (
            <button
              key={cell.date}
              type="button"
              data-testid={`calendar-day-${cell.date}`}
              aria-pressed={isSelected}
              title={dayEventCount > 0 ? `${dayEventCount} event${dayEventCount === 1 ? "" : "s"}` : undefined}
              onClick={() => {
                setSelectedDate(cell.date);
                if (!cell.inMonth) {
                  const parts = parseIsoDateParts(cell.date);
                  setViewMonth({ year: parts.year, month: parts.month });
                }
              }}
              style={{
                display: "flex",
                flexDirection: "column",
                alignItems: "center",
                justifyContent: "center",
                padding: "4px 0",
                minHeight: "28px",
                borderRadius: "4px",
                cursor: "pointer",
                background: isSelected ? "var(--bd-bg-active, #2c313c)" : "transparent",
                color: isSelected
                  ? "var(--bd-link-color, #61afef)"
                  : cell.inMonth
                    ? "var(--bd-text, #d7dae0)"
                    : "var(--bd-text-muted, #7f848e)",
                opacity: cell.inMonth ? 1 : 0.55,
                border: isToday
                  ? "1px solid var(--bd-link-color, #61afef)"
                  : "1px solid transparent",
                fontWeight: isSelected || isToday ? 700 : 600,
                fontSize: "1em",
              }}
            >
              <span>{cell.day}</span>
              {dotCount > 0 ? (
                <span
                  data-testid={`calendar-dot-${cell.date}`}
                  style={{
                    display: "flex",
                    justifyContent: "center",
                    alignItems: "center",
                    gap: "2px",
                    height: "6px",
                    marginTop: "2px",
                  }}
                >
                  {Array.from({ length: dotCount }, (_, dotIdx) => (
                    <span
                      key={dotIdx}
                      data-testid={`calendar-dot-item-${cell.date}`}
                      style={{
                        width: "3.5px",
                        height: "3.5px",
                        borderRadius: "50%",
                        background: "var(--bd-link-color, #61afef)",
                      }}
                    />
                  ))}
                </span>
              ) : (
                <span style={{ height: "6px", marginTop: "2px" }} />
              )}
            </button>
          );
        })}
      </div>

      <div
        style={{
          borderTop: "1px solid var(--bd-border, #282c34)",
          paddingTop: "8px",
          display: "flex",
          flexDirection: "column",
          gap: "6px",
          flex: 1,
          minHeight: 0,
          overflow: "hidden",
        }}
      >
        <div
          style={{
            fontSize: "0.85em",
            fontWeight: 600,
            color: "var(--bd-text-muted, #9da5b4)",
            flexShrink: 0,
          }}
        >
          {selectedDayEvents.length > 0 ? `Events · ${selectedDate}` : `No events · ${selectedDate}`}
        </div>
        <button
          type="button"
          disabled={selectedDayEvents.length === 0}
          onClick={() => {
            onOpenUri?.(`daily://${selectedDate}`, selectedDate);
          }}
          style={{
            flexShrink: 0,
            marginRight: "16px",
            background: "var(--bd-bg-active, #2c313c)",
            color:
              selectedDayEvents.length > 0
                ? "var(--bd-link-color, #61afef)"
                : "var(--bd-text-muted, #9da5b4)",
            border: "1px solid var(--bd-border, #282c34)",
            padding: "6px 10px",
            borderRadius: "4px",
            cursor: selectedDayEvents.length > 0 ? "pointer" : "not-allowed",
            opacity: selectedDayEvents.length > 0 ? 1 : 0.45,
            fontSize: "inherit",
          }}
        >
          Open Daily Note ({selectedDate})
        </button>
        <div
          style={{
            flex: 1,
            minHeight: 0,
            overflowY: "auto",
            paddingRight: "16px",
            paddingBottom: "10px",
            display: "flex",
            flexDirection: "column",
            gap: "6px",
          }}
        >
          {selectedDayEvents.map((ev) => {
            const categoryMeta = getEventCategoryMeta(ev.category);
            return (
              <button
                key={ev.path}
                type="button"
                data-testid="calendar-event-item"
                onClick={() => onOpenUri?.(ev.path, ev.name)}
                onContextMenu={(e) => {
                  e.preventDefault();
                  e.stopPropagation();
                  onOpenItemContextMenu({
                    path: ev.path,
                    title: ev.title,
                    openTitle: ev.name,
                    x: e.clientX,
                    y: e.clientY,
                  });
                }}
                style={{
                  display: "flex",
                  alignItems: "center",
                  gap: "6px",
                  width: "100%",
                  textAlign: "left",
                  background: "var(--bd-bg-hover, #252932)",
                  color: "var(--bd-text, #d7dae0)",
                  border: "1px solid var(--bd-border, #282c34)",
                  borderRadius: "4px",
                  padding: "6px 8px",
                  cursor: "pointer",
                  fontSize: "inherit",
                }}
              >
                <span
                  data-testid="calendar-event-category-icon"
                  aria-label={`Category: ${categoryMeta.label}`}
                  title={categoryMeta.label}
                  style={{
                    display: "inline-flex",
                    alignItems: "center",
                    color: "var(--bd-link-color, #61afef)",
                    flexShrink: 0,
                  }}
                >
                  <ThemeIcon name={categoryMeta.icon} size={13} />
                </span>
                <span
                  style={{
                    color: "var(--bd-link-color, #61afef)",
                    fontVariantNumeric: "tabular-nums",
                    fontSize: "0.85em",
                    flexShrink: 0,
                  }}
                >
                  {formatTimePart(ev.time, timeFormat)}
                </span>
                <span
                  style={{
                    overflow: "hidden",
                    textOverflow: "ellipsis",
                    whiteSpace: "nowrap",
                  }}
                >
                  {ev.title}
                </span>
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}
