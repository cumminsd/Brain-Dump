import type { TodoPropertyRenderer } from "../plugins";

export type TodoGroupBy = "category" | "priority" | "due" | "source";
export type TodoStatusFilter = "open" | "completed" | "all";
export type EventSortOrder = "newest" | "oldest";

export interface TodoItem {
  id: string;
  text: string;
  completed: boolean;
  category?: string;
  due?: string;
  priority?: string;
  properties?: Record<string, string>;
  sourcePath: string;
  sourceLabel: string;
  sourceType: "event" | "note";
  /** Optional linked note label shown alongside event source, e.g. "[[Project-Alpha]]" */
  linkedNoteLabel?: string;
}

export interface TodoBoardViewProps {
  todos: TodoItem[];
  onToggleTodo: (todoId: string, completed: boolean) => Promise<void> | void;
  onUpdateTodo?: (
    todoId: string,
    patch: { priority?: string; category?: string; due?: string },
  ) => Promise<void> | void;
  onCreateTodo?: (input: {
    text: string;
    category?: string;
    priority?: string;
    due?: string;
  }) => Promise<void> | void;
  availableCategories?: string[];
  onViewChange?: (view: {
    groupBy: TodoGroupBy;
    filter: TodoStatusFilter;
    search: string;
  }) => void;
  onOpenSource: (sourcePath: string) => void;
  initialGroupBy?: TodoGroupBy;
  initialFilter?: TodoStatusFilter;
  initialSearch?: string;
  title?: string;
  resolvePropertyRenderer?: (key: string) => TodoPropertyRenderer | undefined;
}

export interface DailyEventTodo {
  id: string;
  text: string;
  completed: boolean;
  category?: string;
  due?: string;
}

export interface DailyEventEntry {
  id: string;
  path: string;
  title: string;
  /** ISO-8601 timestamp string, e.g. "2026-11-28T09:00:00-07:00" */
  createdAt: string;
  category?: string;
  body: string;
  links?: string[];
  todos?: DailyEventTodo[];
}

export interface DailyNoteViewProps {
  /** Date in YYYY-MM-DD format */
  date: string;
  events: DailyEventEntry[];
  sortOrder?: EventSortOrder;
  onNavigateDate: (newDate: string) => void;
  onOpenEvent: (eventPath: string) => void;
  onToggleTodo: (todoId: string, completed: boolean) => Promise<void> | void;
  onPrint?: () => void;
  /** Injectable today date (YYYY-MM-DD) for deterministic "Today" navigation */
  todayDate?: string;
}

export interface EventHeaderBarProps {
  eventPath: string;
  /** ISO-8601 timestamp string, e.g. "2026-11-28T10:45:00" */
  createdAt: string;
  category?: string;
  onChangeCategory?: (category: string) => void;
  onRescheduleEvent?: (eventPath: string, newIsoTimestamp: string) => Promise<void> | void;
  saveStatus?: "saved" | "saving" | "unsaved" | "error";
  errorMessage?: string;
}

export interface LinkedEventEntry {
  id: string;
  path: string;
  title: string;
  /** ISO-8601 timestamp string */
  createdAt: string;
  category?: string;
  body?: string;
  links?: string[];
  todos?: DailyEventTodo[];
}

export interface SearchHighlightState {
  query: string;
  caseSensitive: boolean;
  activeEventId?: string;
  activeMatchInCard?: number;
}

export interface NoteEventsFooterProps {
  events: LinkedEventEntry[];
  sortOrder?: EventSortOrder;
  onOpenEvent: (eventPath: string) => void;
  onToggleTodo?: (todoId: string, completed: boolean) => Promise<void> | void;
  isLiveUpdating?: boolean;
  isLoadingEvents?: boolean;
  searchHighlight?: SearchHighlightState;
}

export type QuickCaptureMode = "event" | "todo";

export interface QuickCapturePayload {
  mode: QuickCaptureMode;
  text: string;
  linkedNotes: string[];
  category?: string;
  due?: string;
}

export interface WikiNoteOption {
  path: string;
  aliases?: string[];
}

export interface QuickCaptureModalProps {
  isOpen: boolean;
  onClose: () => void;
  onSubmit: (payload: QuickCapturePayload) => Promise<void> | void;
  availableNotes?: Array<string | WikiNoteOption>;
  availableCategories?: string[];
  initialMode?: QuickCaptureMode;
}
