import {
  AlertTriangle,
  AppWindow,
  ArrowLeftToLine,
  BookOpen,
  Brain,
  Calendar,
  CalendarPlus,
  Check,
  CheckSquare,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Cloud,
  CloudOff,
  Columns2,
  Combine,
  Copy,
  Eraser,
  ExternalLink,
  FilePlus,
  FileSpreadsheet,
  FileText,
  Folder,
  FolderOpen,
  Heart,
  HelpCircle,
  History,
  Image,
  Lightbulb,
  Link2,
  Lock,
  Mic,
  MonitorSmartphone,
  NotebookPen,
  Paperclip,
  Pause,
  Pencil,
  Phone,
  Pin,
  Play,
  Plus,
  Rows2,
  SlidersHorizontal,
  Code2,
  Presentation,
  Printer,
  Save,
  Search,
  Settings,
  Sparkles,
  Stethoscope,
  Tag,
  Trash2,
  UserCheck,
  UserSearch,
  Users,
  Video,
  Workflow,
  X,
  XCircle,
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
  | "pause"
  | "play"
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
  | "chevronLeft"
  | "chevronRight"
  | "pin"
  | "splitPane"
  | "splitPaneDown"
  | "properties"
  | "printer"
  | "sourceMode"
  | "closeUnpinned"
  | "link"
  | "undock"
  | "redock"
  | "mergeWindows"
  | "appWindow"
  | "brain"
  | "save"
  | "cloud"
  | "cloudOff"
  | "error"
  | "trash"
  | "mindHealth"
  | "plus"
  | "filePlus"
  | "calendarPlus"
  | "fileImage"
  | "filePdf"
  | "fileDoc"
  | "fileSheet"
  | "filePresentation"
  | "paperclip"
  | "help"
  | "catPhoneCall"
  | "catInPersonMeeting"
  | "catOnlineMeeting"
  | "catCombinedMeeting"
  | "catOneOnOne"
  | "catWorkshop"
  | "catInterview"
  | "catPresentation"
  | "catIncident"
  | "catResearch"
  | "catJournalEntry"
  | "catIdea"
  | "catPersonal"
  | "catDoctorMedical"
  | "catOther";

export const ICON_COMPONENTS: Record<AppIconName, LucideIcon> = {
  explorer: Folder,
  calendar: Calendar,
  todos: CheckSquare,
  search: Search,
  history: History,
  recorder: Mic,
  pause: Pause,
  play: Play,
  ai: Sparkles,
  settings: Settings,
  folderOpen: FolderOpen,
  folderClosed: Folder,
  folderLocked: Lock,
  fileNote: FileText,
  help: HelpCircle,
  copy: Copy,
  check: Check,
  warning: AlertTriangle,
  close: X,
  edit: Pencil,
  chevronDown: ChevronDown,
  chevronLeft: ChevronLeft,
  chevronRight: ChevronRight,
  pin: Pin,
  splitPane: Columns2,
  splitPaneDown: Rows2,
  properties: SlidersHorizontal,
  printer: Printer,
  sourceMode: Code2,
  closeUnpinned: Eraser,
  link: Link2,
  undock: ExternalLink,
  redock: ArrowLeftToLine,
  mergeWindows: Combine,
  appWindow: AppWindow,
  brain: Brain,
  save: Save,
  cloud: Cloud,
  cloudOff: CloudOff,
  error: XCircle,
  trash: Trash2,
  mindHealth: Stethoscope,
  plus: Plus,
  filePlus: FilePlus,
  calendarPlus: CalendarPlus,
  fileImage: Image,
  filePdf: FileText,
  fileDoc: FileText,
  fileSheet: FileSpreadsheet,
  filePresentation: Presentation,
  paperclip: Paperclip,
  catPhoneCall: Phone,
  catInPersonMeeting: Users,
  catOnlineMeeting: Video,
  catCombinedMeeting: MonitorSmartphone,
  catOneOnOne: UserCheck,
  catWorkshop: Workflow,
  catInterview: UserSearch,
  catPresentation: Presentation,
  catIncident: AlertTriangle,
  catResearch: BookOpen,
  catJournalEntry: NotebookPen,
  catIdea: Lightbulb,
  catPersonal: Heart,
  catDoctorMedical: Stethoscope,
  catOther: Tag,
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
