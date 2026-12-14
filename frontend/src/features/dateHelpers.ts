/**
 * Pure date and timestamp helpers for Phase 3 feature views.
 */

export type TimeFormat = "12h" | "24h";

export function getConfiguredTimeFormat(): TimeFormat {
  if (typeof document !== "undefined" && document.documentElement?.dataset?.timeFormat === "12h") {
    return "12h";
  }
  return "24h";
}

export function formatTimePart(
  hhmm: string,
  timeFormat: TimeFormat = getConfiguredTimeFormat(),
): string {
  const m = hhmm.match(/^(\d{2})[:-](\d{2})/);
  if (!m) return hhmm;
  const hour24 = Number(m[1]);
  const min = m[2];
  if (timeFormat === "24h") {
    return `${m[1]}:${min}`;
  }
  const period = hour24 >= 12 ? "PM" : "AM";
  const hour12 = hour24 % 12 === 0 ? 12 : hour24 % 12;
  return `${hour12}:${min} ${period}`;
}

export function normalizeDisplayPath(raw: string): string {
  return raw.trim().replace(/\\/g, "/").replace(/^(?:\.\/|\/)+/, "");
}

export function formatEventDisplayName(
  raw: string,
  timeFormat: TimeFormat = getConfiguredTimeFormat(),
): string {
  const trimmed = normalizeDisplayPath(raw);
  const fileMatch = trimmed.match(
    /^(?:events\/)?(\d{4}-\d{2}-\d{2})T(\d{2})[-:](\d{2})(?:[-:]\d{2})?(?:-[^/]+)?(?:Z)?(?:\.md)?$/i,
  );
  if (fileMatch) {
    return `${fileMatch[1]} ${formatTimePart(`${fileMatch[2]}:${fileMatch[3]}`, timeFormat)}`;
  }
  const displayMatch = trimmed.match(
    /^(\d{4}-\d{2}-\d{2})\s+(\d{1,2}:\d{2})(?:\s*(AM|PM))?(.*)$/i,
  );
  if (displayMatch) {
    if (displayMatch[3]) {
      return `${displayMatch[1]} ${displayMatch[2]} ${displayMatch[3].toUpperCase()}${displayMatch[4]}`;
    }
    return `${displayMatch[1]} ${formatTimePart(displayMatch[2], timeFormat)}${displayMatch[4]}`;
  }
  return raw;
}

export function formatFileDisplayName(
  pathOrUri: string,
  options?: {
    title?: string;
    includeSubject?: boolean;
    timeFormat?: TimeFormat;
  },
): string {
  const timeFormat = options?.timeFormat ?? getConfiguredTimeFormat();
  const clean = normalizeDisplayPath(pathOrUri);
  if (clean.startsWith("daily://")) {
    return clean.slice("daily://".length);
  }
  if (clean === "todos://board") {
    return "Todos";
  }
  const base = clean.split("/").pop() ?? clean;
  const dot = base.lastIndexOf(".");
  const stem = dot > 0 ? base.slice(0, dot) : base;

  const isEventPath =
    clean.startsWith("events/") ||
    /^\d{4}-\d{2}-\d{2}T\d{2}[-:]\d{2}(?:[-:]\d{2})?(?:-[^/]+)?(?:Z)?$/i.test(stem);

  if (isEventPath) {
    const formatted = formatEventDisplayName(stem, timeFormat);
    const subject = options?.title?.trim();
    if (
      options?.includeSubject &&
      subject &&
      subject !== formatted &&
      subject !== stem &&
      !/^\d{4}-\d{2}-\d{2}[T ]\d{2}[-:]\d{2}/.test(subject)
    ) {
      return `${formatted} — ${subject}`;
    }
    return formatted;
  }

  return options?.title?.trim() || formatEventDisplayName(stem, timeFormat);
}

export function parseTimestampMs(iso: string): number {
  const ms = Date.parse(iso);
  return Number.isNaN(ms) ? 0 : ms;
}

export function formatDisplayTimestamp(
  iso: string,
  timeFormat: TimeFormat = getConfiguredTimeFormat(),
): string {
  const match = iso.match(/^(\d{4}-\d{2}-\d{2})[T ](\d{2}[:-]\d{2})(?:[:-]\d{2})?/);
  if (match) {
    return `${match[1]} ${formatTimePart(match[2], timeFormat)}`;
  }
  return iso;
}

export function formatShortTime(
  iso: string,
  timeFormat: TimeFormat = getConfiguredTimeFormat(),
): string {
  const match = iso.match(/[T ](\d{2}[:-]\d{2})/);
  return match ? formatTimePart(match[1], timeFormat) : iso;
}

export function toDatetimeLocalValue(iso: string): string {
  const match = iso.match(/^(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2})/);
  if (match) {
    return `${match[1]}T${match[2]}`;
  }
  return "";
}

export function fromDatetimeLocalValue(localVal: string): string {
  if (/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(localVal)) {
    return `${localVal}:00`;
  }
  return localVal;
}

export function shiftIsoDate(dateStr: string, deltaDays: number): string {
  const match = dateStr.match(/^(\d{4})-(\d{2})-(\d{2})$/);
  if (!match) {
    return dateStr;
  }
  const year = Number(match[1]);
  const month = Number(match[2]) - 1;
  const day = Number(match[3]);
  const utc = new Date(Date.UTC(year, month, day + deltaDays));
  const yyyy = utc.getUTCFullYear();
  const mm = String(utc.getUTCMonth() + 1).padStart(2, "0");
  const dd = String(utc.getUTCDate()).padStart(2, "0");
  return `${yyyy}-${mm}-${dd}`;
}

export function getLocalTodayIsoDate(): string {
  const now = new Date();
  const yyyy = now.getFullYear();
  const mm = String(now.getMonth() + 1).padStart(2, "0");
  const dd = String(now.getDate()).padStart(2, "0");
  return `${yyyy}-${mm}-${dd}`;
}
