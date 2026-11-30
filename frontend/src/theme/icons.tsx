import {
  AlertTriangle,
  Calendar,
  Check,
  CheckSquare,
  ChevronDown,
  ChevronRight,
  Copy,
  FileText,
  Folder,
  FolderOpen,
  History,
  Lock,
  Mic,
  Pencil,
  Search,
  Settings,
  Sparkles,
  X,
  type LucideIcon,
} from "lucide-react";
import { renderToStaticMarkup } from "react-dom/server";

export type AppIconName =
  | "explorer"
  | "calendar"
  | "todos"
  | "search"
  | "history"
  | "recorder"
  | "ai"
  | "settings"
  | "folderOpen"
  | "folderClosed"
  | "folderLocked"
  | "fileNote"
  | "copy"
  | "check"
  | "warning"
  | "close"
  | "edit"
  | "chevronDown"
  | "chevronRight";

export const ICON_COMPONENTS: Record<AppIconName, LucideIcon> = {
  explorer: Folder,
  calendar: Calendar,
  todos: CheckSquare,
  search: Search,
  history: History,
  recorder: Mic,
  ai: Sparkles,
  settings: Settings,
  folderOpen: FolderOpen,
  folderClosed: Folder,
  folderLocked: Lock,
  fileNote: FileText,
  copy: Copy,
  check: Check,
  warning: AlertTriangle,
  close: X,
  edit: Pencil,
  chevronDown: ChevronDown,
  chevronRight: ChevronRight,
};

export interface ThemeIconProps {
  name: AppIconName;
  size?: number;
  strokeWidth?: number;
  className?: string;
}

/** Renders a themed Lucide SVG icon inline. */
export function ThemeIcon({
  name,
  size = 14,
  strokeWidth = 1.75,
  className,
}: ThemeIconProps) {
  const Icon = ICON_COMPONENTS[name];
  return (
    <Icon
      size={size}
      strokeWidth={strokeWidth}
      className={className}
      aria-hidden="true"
      style={{ display: "inline-block", verticalAlign: "middle", flexShrink: 0 }}
    />
  );
}

/** Renders a themed Lucide SVG icon into a DOM span for imperative widgets (e.g., CodeMirror). */
export function createThemeIconElement(name: AppIconName, size = 13): HTMLSpanElement {
  const span = document.createElement("span");
  span.setAttribute("aria-hidden", "true");
  span.style.display = "inline-flex";
  span.style.alignItems = "center";
  span.innerHTML = renderToStaticMarkup(<ThemeIcon name={name} size={size} />);
  return span;
}
