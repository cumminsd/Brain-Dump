import "./features.css";

export { TodoBoardView } from "./TodoBoardView";
export { DailyNoteView } from "./DailyNoteView";
export { MarkdownPreviewProvider } from "./MarkdownPreviewContext";
export { EventHeaderBar } from "./EventHeaderBar";
export {
  FrontmatterModal,
  applyFrontmatter,
  parseFrontmatter,
  type FrontmatterEntry,
  type FrontmatterModalProps,
} from "./FrontmatterModal";
export { NoteEventsFooter } from "./NoteEventsFooter";
export { QuickCaptureModal } from "./QuickCaptureModal";
export { QuickSwitcherModal, type QuickSwitcherModalProps } from "./QuickSwitcherModal";
export { ShortcutsModal, type ShortcutsModalProps } from "./ShortcutsModal";
export { TrashModal, type TrashItemEntry, type TrashModalProps } from "./TrashModal";
export { useModalFocusGuard } from "./useModalFocusGuard";
export { MigrationWizardModal } from "./MigrationWizardModal";
export { MindManagerModal, type MindManagerModalProps, type MindSummaryItem } from "./MindManagerModal";
export { ConflictResolutionModal } from "./ConflictResolutionModal";
export { SyncSettingsModal, SyncSettingsPanel } from "./SyncSettingsModal";
export { useAutoSync } from "./useAutoSync";
export { useNoteBuffers, type UseNoteBuffersOptions } from "./useNoteBuffers";
export {
  DEFAULT_PREFERENCES,
  LINK_COLOR_PRESETS,
  PreferencesModal,
  applyPreferencesToDocument,
  loadPreferences,
  resolveThemeMode,
  roundDateToMinutes,
  savePreferences,
  type AIProfile,
  type AISettings,
  type AudioProcessingSettings,
  type EventSortOrder,
  type EventTimeRoundingMinutes,
  type FontSizePreferences,
  type PreferencesModalProps,
  type SemanticModelInfo,
  type SemanticSearchStatus,
  type STTStatus,
  type WhisperModelStatus,
  type ThemeMode,
  type UserPreferences,
} from "./PreferencesModal";
export { RecorderPanel, formatDuration } from "./RecorderPanel";
export { AIAssistantPanel } from "./AIAssistantPanel";
export { formatUserError } from "./formatUserError";

export type {
  RecorderStatus,
  RecorderResult,
  RecorderTranscript,
  RecorderPanelProps,
} from "./RecorderPanel";

export type {
  AIAssistantMode,
  DiffLine,
  RewriteResult,
  SummarizeResult,
  ResearchResult,
  AIAssistantPanelProps,
} from "./AIAssistantPanel";

export type {
  SyncConflictItem,
  ConflictResolutionChoice,
  ConflictResolutionModalProps,
} from "./ConflictResolutionModal";

export type {
  SyncProvider,
  SyncSettingsConfig,
  SyncCredentialsInput,
  SyncTestResult,
  SyncSettingsModalProps,
  SyncSettingsPanelProps,
} from "./SyncSettingsModal";

export type {
  MigrationScratchAction,
  MigrationScratchItem,
  MigrationPreviewReport,
  MigrationVerificationSummary,
  MigrationExecutionResult,
  MigrationProgress,
  MigrationWizardModalProps,
} from "./MigrationWizardModal";

export type {
  TodoGroupBy,
  TodoStatusFilter,
  TodoItem,
  TodoBoardViewProps,
  DailyEventTodo,
  DailyEventEntry,
  DailyNoteViewProps,
  EventHeaderBarProps,
  LinkedEventEntry,
  NoteEventsFooterProps,
  QuickCaptureMode,
  QuickCapturePayload,
  QuickCaptureModalProps,
} from "./types";
