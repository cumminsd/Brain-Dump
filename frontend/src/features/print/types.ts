import type {
  DailyEventEntry,
  EventSortOrder,
  LinkedEventEntry,
} from "../types";

export type NotePrintMode =
  | "note-only"
  | "note-event-summaries"
  | "note-full-events";

export type DailyPrintMode = "event-summaries" | "full-events";

export type PrintDocumentTarget =
  | {
      kind: "note";
      path: string;
      title: string;
      markdown: string;
      linkedEvents: LinkedEventEntry[];
      sortOrder: EventSortOrder;
    }
  | {
      kind: "event";
      path: string;
      title: string;
      markdown: string;
      createdAt: string;
      category?: string;
    }
  | {
      kind: "daily";
      date: string;
      events: DailyEventEntry[];
      sortOrder: EventSortOrder;
    };
