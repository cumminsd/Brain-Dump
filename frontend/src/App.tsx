import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type FormEvent } from "react";
import { createRoot } from "react-dom/client";
import { MarkdownLiveEditor } from "./editor";
import { formatAllMarkdownTables } from "./editor/markdownTable";
import { renameTranscriptSpeaker, upsertEventSummary } from "./editor/eventRecordings";
import { PrintDocumentModal, type PrintDocumentTarget } from "./features/print";
import { MindHealthModal, type MindHealthFix, type MindHealthReport } from "./features/MindHealthModal";
import {
  AIAssistantPanel,
  ConflictResolutionModal,
  DailyNoteView,
  FrontmatterModal,
  applyFrontmatter,
  parseFrontmatter,
  MarkdownPreviewProvider,
  MigrationWizardModal,
  MindManagerModal,
  PreferencesModal,
  RecorderPanel,
  SyncSettingsPanel,
  TodoBoardView,
  TrashModal,
  useAutoSync,
  useModalFocusGuard,
  useNoteBuffers,
  applyPreferencesToDocument,
  formatUserError,
  loadPreferences,
  resolveThemeMode,
  roundDateToMinutes,
  savePreferences,
  type AIProfile,
  type AISettings,
  type AudioProcessingSettings,
  type ConflictResolutionChoice,
  type DailyEventEntry,
  type MigrationExecutionResult,
  type MigrationProgress,
  type TrashItemEntry,
  type TodoGroupBy,
  type TodoStatusFilter,
  type SemanticSearchStatus,
  type STTStatus,
  type UserPreferences,
  type MigrationPreviewReport,
  formatDuration,
  type RecorderResult,
  type RecorderStatus,
  type RecorderTranscript,
  type ResearchResult,
  type RewriteResult,
  type SummarizeResult,
  type SyncConflictItem,
  type SyncCredentialsInput,
  type SyncSettingsConfig,
  type TodoItem,
} from "./features";
import { createThemeIconElement } from "./theme";
import {
  PluginRegistry,
  PluginsPanel,
  type MindPluginSummary,
  type PluginCapability,
  type PluginInvokeResult,
} from "./plugins";
import {
  CodeBlockRegistry,
  QueryBlock,
  createDefaultCodeBlockRegistry,
  type CodeBlockRendererProps,
  type QueryDataProvider,
} from "./blocks";
import { DocumentViewport, createViewerDeps, detectDocumentKind, parseDocumentTarget } from "./viewers";
import {
  WorkspaceLayout,
  type ExplorerItem,
  type FileHistorySnapshot,
  type LeftPanelSearchHit,
  type NoteBacklinkItem,
  type PaneTabState,
  type PersistedMindWorkspacePayload,
  type WorkspaceTab,
} from "./workspace";
import { formatTabTitle } from "./workspace/tabModel";

export interface HealthReport {
  appName: string;
  version: string;
  ready: boolean;
  checkedAt: string;
}

export interface UpdateStatusEvent {
  state: string;
  currentVersion: string;
  latestVersion?: string;
  stagedPath?: string;
  badgeText?: string;
  error?: string;
}

export interface SystemGateway {
  getHealthStatus(): Promise<HealthReport>;
  getUpdateStatus?: () => Promise<UpdateStatusEvent>;
  checkForUpdates?: () => Promise<UpdateStatusEvent>;
  applySignedUpdate?: () => Promise<void>;
  subscribeUpdateStatus?: (handler: (status: UpdateStatusEvent) => void) => () => void;
  selectDirectory?: (title?: string) => Promise<string | null>;
  selectFile?: (title?: string) => Promise<string | null>;
  saveFile?: (
    title: string,
    defaultFilename: string,
    initialDir?: string,
    filterDisplay?: string,
    filterPattern?: string,
  ) => Promise<string | null>;
  exportPDF?: (defaultFilename: string, initialDir?: string) => Promise<string | null>;
  openExternalUrl?: (url: string) => void | Promise<void>;
}

export interface MindSummary {
  mindId: string;
  name: string;
  rootDir: string;
  active: boolean;
}

export interface WorkspaceState {
  activeMind: MindSummary | null;
  minds: MindSummary[];
  files: ExplorerItem[];
  mindsDir?: string;
  mindsDirMissing?: boolean;
}

export interface NoteDocument {
  relPath: string;
  title: string;
  content: string;
  isEvent: boolean;
  isVirtual?: boolean;
}

export interface DailyNoteCard {
  eventPath: string;
  eventId: string;
  title: string;
  category?: string;
  occurredAt: string;
  timeLabel: string;
  body: string;
  rawMarkdown: string;
}

export interface DailyNoteData {
  uri: string;
  date: string;
  cards: DailyNoteCard[];
}

export interface BackendTodo {
  todoId: string;
  sourcePath: string;
  sourceKind: string;
  lineNumber: number;
  lineFingerprint: string;
  completed: boolean;
  body: string;
  category?: string;
  dueDate?: string;
  priority?: string;
  properties?: Record<string, string>;
}

export interface ImportedAssetResult {
  relPath: string;
  category: string;
  created: boolean;
  linkMarkdown: string;
  embedMarkdown: string;
}

export interface WorkspaceGateway {
  getWorkspaceState(): Promise<WorkspaceState>;
  createMind(name: string): Promise<WorkspaceState>;
  switchMind(mindId: string): Promise<WorkspaceState>;
  renameMind?: (mindId: string, newName: string) => Promise<WorkspaceState>;
  deleteMind?: (mindId: string) => Promise<WorkspaceState>;
  setMindsDir?: (newDir: string, moveExisting: boolean) => Promise<WorkspaceState>;
  locateMindsDir?: (locatedDir: string) => Promise<WorkspaceState>;
  listFiles(): Promise<ExplorerItem[]>;
  listVirtualNotes?: () => Promise<string[]>;
  readNote(relPath: string): Promise<NoteDocument>;
  createNote(relPath: string): Promise<NoteDocument>;
  saveNote(relPath: string, content: string): Promise<void>;
  importAsset?: (filename: string, base64Data: string) => Promise<ImportedAssetResult>;
  readAssetBase64?: (relPath: string) => Promise<string>;
  openAssetInExternalApp?: (relPath: string) => Promise<void>;
  listInstalledExternalApps?: () => Promise<Array<{ name: string; path: string }>>;
  renameNote?: (oldPath: string, newPath: string) => Promise<void>;
  moveFile?: (oldPath: string, newPath: string) => Promise<void>;
  createFolder?: (relDir: string) => Promise<void>;
  deleteFolder?: (relDir: string) => Promise<void>;
  deleteFile?: (relPath: string) => Promise<void>;
  mergeNotes?: (sourcePath: string, targetPath: string) => Promise<void>;
  rewriteLinkTarget?: (oldTargetPath: string, newTargetPath: string) => Promise<void>;
  runMindHealthChecks?: () => Promise<MindHealthReport>;
  subscribeRefactorMoved?: (handler: (event: { oldPath: string; newPath: string }) => void) => () => void;
  subscribeNoteSaved?: (
    handler: (event: { mindId?: string; relPath: string; content: string }) => void,
  ) => () => void;
  subscribeFilesChanged?: (handler: (event: { mindId?: string }) => void) => () => void;
  subscribeFilesDropped?: (
    handler: (event: {
      windowId: string;
      x: number;
      y: number;
      links: string[];
      error?: string;
    }) => void,
  ) => () => void;
  quickCapture(
    text: string,
    linkedNotes: string[],
  ): Promise<{ id: string; relPath: string; title: string; occurredAt: string; body: string; rawMarkdown: string }>;
  createEvent?(
    title: string,
    occurredAtISO: string,
    linkedNotes: string[],
    body: string,
  ): Promise<{ id: string; relPath: string; title: string; occurredAt: string; body: string; rawMarkdown: string }>;
  getDailyNote(dateYYYYMMDD: string): Promise<DailyNoteData>;
  listTodos(filterMode: string): Promise<BackendTodo[]>;
  getBacklinks?: (relPath: string) => Promise<NoteBacklinkItem[]>;
  listFileHistory?: (relPath: string) => Promise<FileHistorySnapshot[]>;
  restoreFileHistory?: (relPath: string, snapshotId: string) => Promise<string>;
  listTrash?: () => Promise<TrashItemEntry[]>;
  restoreFromTrash?: (trashId: string) => Promise<string>;
  toggleTodo(
    relPath: string,
    lineNumber: number,
    lineFingerprint: string,
    checked: boolean,
  ): Promise<BackendTodo>;
  updateTodoProperties?: (
    relPath: string,
    lineNumber: number,
    lineFingerprint: string,
    setProps: Record<string, string>,
    removeKeys: string[],
  ) => Promise<BackendTodo>;
  createStandaloneTodo?: (
    text: string,
    category: string,
    priority: string,
    dueDate: string,
  ) => Promise<BackendTodo>;
  searchNotes(query: string): Promise<LeftPanelSearchHit[]>;
  executeQueryBlock?: (
    code: string,
    language: string,
  ) => Promise<{
    spec: {
      from: "notes" | "todos" | "events" | "all";
      status: "open" | "completed" | "all";
      category?: string;
      priority?: string;
      folder?: string;
      search?: string;
      limit: number;
      title?: string;
    };
    todos: BackendTodo[];
    notes: Array<{ path: string; title: string; snippet?: string; matchType?: string }>;
  }>;
  applyFrontmatter?: (
    markdown: string,
    entries: Array<{ key: string; value: string }>,
  ) => Promise<string>;
  renameTranscriptSpeaker?: (
    markdown: string,
    oldName: string,
    newName: string,
  ) => Promise<string>;
  upsertEventSummary?: (markdown: string, summaryText: string) => Promise<string>;
  getEventCard?: (
    eventPath: string,
    liveMarkdown?: string,
  ) => Promise<{
    id: string;
    path: string;
    title: string;
    category?: string;
    createdAt: string;
    body: string;
  }>;
  setDirtyBuffer?: (relPath: string, content: string, dirty: boolean) => Promise<void>;
  rescheduleEvent?: (
    oldEventPath: string,
    newOccurredAtISO: string,
  ) => Promise<{ oldPath: string; newPath: string }>;
  resolveWikiLink?: (target: string) => Promise<string>;
  previewObsidianMigration?: (sourceDir: string, mindName: string) => Promise<MigrationPreviewReport>;
  executeObsidianMigration?: (
    sourceDir: string,
    mindName: string,
    scratchDecisions: Record<string, "keep_as_note" | "convert_to_event">,
  ) => Promise<MigrationExecutionResult>;
  subscribeMigrationProgress?: (handler: (progress: MigrationProgress) => void) => () => void;
  getSyncSettings?: () => Promise<SyncSettingsConfig & { hasSavedPassphrase?: boolean }>;
  saveSyncSettings?: (
    cfg: SyncSettingsConfig,
    creds: SyncCredentialsInput,
  ) => Promise<{ state: string; label: string; pendingCount?: number; errorMessage?: string }>;
  testSyncConnection?: (
    cfg: SyncSettingsConfig,
    creds: SyncCredentialsInput,
  ) => Promise<{ ok: boolean; message: string }>;
  detectS3BucketRegion?: (bucketName: string) => Promise<string>;
  triggerSync?: () => Promise<{
    status: { state: string; label: string; pendingCount?: number; errorMessage?: string };
    conflicts: SyncConflictItem[];
  }>;
  verifySyncIntegrity?: () => Promise<{
    remoteFiles: number;
    localFiles: number;
    matched: number;
    missingLocally: string[];
    extraLocally: string[];
    shaMismatches: string[];
    passed: boolean;
  }>;
  resolveSyncConflicts?: (
    resolutions: Record<string, ConflictResolutionChoice>,
    mergedContents?: Record<string, string>,
  ) => Promise<{
    status: { state: string; label: string; pendingCount?: number; errorMessage?: string };
    conflicts: SyncConflictItem[];
  }>;
  getSemanticSearchStatus?: () => Promise<SemanticSearchStatus>;
  installSemanticModel?: (modelId: string) => Promise<SemanticSearchStatus>;
  selectSemanticModel?: (modelId: string) => Promise<SemanticSearchStatus>;
  removeSemanticModel?: (modelId: string) => Promise<SemanticSearchStatus>;
  rebuildSemanticIndex?: () => Promise<SemanticSearchStatus>;
  subscribeSemanticIndexStatus?: (
    handler: (ev: {
      state: "disabled" | "indexing" | "indexed" | "error";
      modelId?: string;
      completed?: number;
      total?: number;
      error?: string;
    }) => void,
  ) => () => void;
  subscribeSyncStatus?: (
    handler: (ev: { state: string; label: string; pendingCount?: number; errorMessage?: string }) => void,
  ) => () => void;
  subscribeAppActivity?: (
    handler: (ev: { active: boolean; message: string }) => void,
  ) => () => void;
  getStartupWarnings?: () => Promise<{
    issues: Array<{ code: string; title: string; message: string; path?: string }>;
  }>;
  subscribeStartupWarnings?: (
    handler: (report: {
      issues: Array<{ code: string; title: string; message: string; path?: string }>;
    }) => void,
  ) => () => void;
  subscribeIndexDelta?: (
    handler: (delta: { path?: string; action?: string }) => void,
  ) => () => void;
  startRecording?: (eventRelPath: string) => Promise<{ active: boolean; assetPath?: string; eventPath?: string }>;
  stopRecording?: () => Promise<{ assetPath: string; eventPath?: string; duration?: number }>;
  pauseRecording?: () => Promise<{ active: boolean; paused?: boolean; assetPath?: string; eventPath?: string }>;
  resumeRecording?: () => Promise<{ active: boolean; paused?: boolean; assetPath?: string; eventPath?: string }>;
  keepRecording?: () => Promise<void>;
  subscribeRecorderSilencePrompt?: (
    handler: (ev: { active: boolean; remainingSeconds?: number; silenceMinutes?: number }) => void,
  ) => () => void;
  subscribeRecorderAutoStopped?: (
    handler: (ev: {
      reason: string;
      message: string;
      result?: { assetPath: string; eventPath?: string; duration?: number };
    }) => void,
  ) => () => void;
  getRecordingStatus?: () => Promise<{ active: boolean; assetPath?: string; eventPath?: string; startedAt?: string }>;
  transcribeRecording?: (
    audioRelPath: string,
    eventRelPath: string,
  ) => Promise<{ text: string; provider: string }>;
  deleteEventRecording?: (audioRelPath: string, eventRelPath: string) => Promise<void>;
  getAudioExportFormats?: () => Promise<string[]>;
  exportAudio?: (audioRelPath: string, destPath: string, format: string) => Promise<void>;
  getAppSettings?: () => Promise<{
    semanticModelId?: string;
    whisperModelId?: string;
    lastPdfExportDir?: string;
    themeMode?: string;
    aiProfiles?: AIProfile[];
    preferences?: UserPreferences | null;
  }>;
  saveUIPreferences?: (prefs: UserPreferences) => Promise<unknown>;
  saveThemeMode?: (themeMode: string) => Promise<unknown>;
  getMindPreferences?: () => Promise<UserPreferences>;
  saveMindPreferences?: (prefs: UserPreferences) => Promise<UserPreferences>;
  saveLastPDFExportDir?: (dir: string) => Promise<unknown>;
  getAISettings?: () => Promise<AISettings>;
  saveAISettings?: (cfg: AISettings, apiKey: string) => Promise<void>;
  listAIProfiles?: () => Promise<AIProfile[]>;
  saveAIProfile?: (profile: AIProfile, apiKey: string) => Promise<AIProfile>;
  deleteAIProfile?: (profileId: string) => Promise<void>;
  selectMindAIProfile?: (profileId: string) => Promise<void>;
  getSTTStatus?: () => Promise<STTStatus>;
  saveSTTSettings?: (sttProvider: string, apiKey: string, sttModel?: string) => Promise<STTStatus>;
  getAudioSettings?: () => Promise<AudioProcessingSettings>;
  saveAudioSettings?: (opts: AudioProcessingSettings) => Promise<AudioProcessingSettings>;
  installWhisperModel?: (modelId: string) => Promise<STTStatus>;
  selectWhisperModel?: (modelId: string) => Promise<STTStatus>;
  removeWhisperModel?: (modelId: string) => Promise<STTStatus>;
  aiRewrite?: (text: string, instruction: string) => Promise<RewriteResult>;
  aiSummarize?: (text: string, extractTodos: boolean) => Promise<SummarizeResult>;
  aiResearch?: (
    prompt: string,
    targetNotePath: string,
    webURLs: string[],
  ) => Promise<{ targetNotePath: string; content: string }>;
  listPlugins?: () => Promise<MindPluginSummary[]>;
  setPluginEnabled?: (pluginId: string, enabled: boolean) => Promise<void>;
  grantPluginCapabilities?: (pluginId: string, capabilities: PluginCapability[]) => Promise<void>;
  invokePlugin?: (pluginId: string, fnName: string, payload: string) => Promise<PluginInvokeResult>;
  undockPaneToNewWindow?: (params: {
    sourceWindowId: string;
    sourcePaneId: string;
    tabIds: string[];
  }) => Promise<{ windowId: string }>;
  redockWindowToMain?: (undockedWindowId: string) => Promise<void>;
  mergeWindows?: (sourceWindowId: string, targetWindowId: string) => Promise<void>;
  moveTabToWindow?: (
    sourceWindowId: string,
    sourcePaneId: string,
    tabId: string,
    targetWindowId: string,
  ) => Promise<void>;
  listOpenWindows?: () => Promise<
    Array<{
      windowId: string;
      isPrimary: boolean;
      activeTabTitle: string;
      tabCount: number;
    }>
  >;
  loadWorkspaceSession?: (
    mindPath: string,
    windowId: string,
  ) => Promise<{
    windowId?: string;
    dockviewLayout?: unknown;
    panes?: PaneTabState[];
    toolPanel?: Partial<PersistedMindWorkspacePayload["toolPanel"]>;
  } | null>;
  saveWorkspaceSession?: (payload: PersistedMindWorkspacePayload) => Promise<void>;
  subscribeWindowRedocked?: (
    handler: (ev: {
      closedWindowId: string;
      targetWindowId?: string;
      mainLayout: { windowId: string; panes: PaneTabState[] };
    }) => void,
  ) => () => void;
  subscribeWindowsChanged?: (
    handler: (
      windows: Array<{
        windowId: string;
        isPrimary: boolean;
        activeTabTitle: string;
        tabCount: number;
      }>,
    ) => void,
  ) => () => void;
}

export interface AppProps {
  gateway: SystemGateway;
  workspaceGateway?: WorkspaceGateway;
  initialPanes?: PaneTabState[];
  pluginRegistry?: PluginRegistry;
  codeBlockRegistry?: CodeBlockRegistry;
}

function mapBackendTodoToItem(t: BackendTodo): TodoItem {
  const parts = t.sourcePath.split("/");
  const fileName = parts[parts.length - 1] ?? t.sourcePath;
  return {
    id: t.todoId,
    text: t.body,
    completed: t.completed,
    category: t.category,
    due: t.dueDate,
    priority: t.priority,
    properties: t.properties,
    sourcePath: t.sourcePath,
    sourceLabel: fileName.replace(/\.md$/i, ""),
    sourceType: t.sourceKind === "event" ? "event" : "note",
  };
}

function mapBackendSyncStatus(s: {
  state: string;
  label: string;
  pendingCount?: number;
  errorMessage?: string;
}): {
  state: "disabled" | "synced" | "syncing" | "offline" | "conflict" | "error";
  label: string;
  conflictCount?: number;
  errorMessage?: string;
} {
  const mappedState =
    s.state === "auth_error"
      ? "error"
      : (s.state as "disabled" | "synced" | "syncing" | "offline" | "conflict" | "error");
  return {
    state: mappedState,
    label: s.label,
    conflictCount: s.pendingCount,
    errorMessage: s.errorMessage,
  };
}

export function App({ gateway, workspaceGateway, initialPanes, pluginRegistry, codeBlockRegistry }: AppProps) {
  const params = new URLSearchParams(globalThis.location?.search ?? "");
  const windowId = params.get("windowId") || "main";
  const isDetachedWindow = windowId !== "main";

  const [health, setHealth] = useState<HealthReport | null>(null);
  const [signedUpdateReady, setSignedUpdateReady] = useState<{ version: string; verified: boolean } | null>(null);
  const [signedUpdateProgress, setSignedUpdateProgress] = useState<{
    state: "downloading" | "reloading";
    version: string;
  } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [backgroundActivity, setBackgroundActivity] = useState<string | null>(null);
  const [silencePrompt, setSilencePrompt] = useState<{
    active: boolean;
    remainingSeconds: number;
    silenceMinutes: number;
  } | null>(null);
  const [recorderAutoStopNotice, setRecorderAutoStopNotice] = useState<string | null>(null);
  const [workspace, setWorkspace] = useState<WorkspaceState | null>(null);
  const [workspaceLoaded, setWorkspaceLoaded] = useState(!workspaceGateway);
  const [newMindName, setNewMindName] = useState("Personal");
  const [firstRunMindsDir, setFirstRunMindsDir] = useState("");
  const [creatingMind, setCreatingMind] = useState(false);
  const [mindManagerOpen, setMindManagerOpen] = useState(false);

  const [dailyNotesByDate, setDailyNotesByDate] = useState<Record<string, DailyEventEntry[]>>({});
  const [todos, setTodos] = useState<BackendTodo[]>([]);
  const [migrationOpen, setMigrationOpen] = useState(false);
  const [migrationProgress, setMigrationProgress] = useState<MigrationProgress | null>(null);
  const [activeInitialPanes, setActiveInitialPanes] = useState<PaneTabState[] | undefined>(initialPanes);
  const [activeInitialLayout, setActiveInitialLayout] = useState<unknown>(undefined);
  const [activeInitialToolPanel, setActiveInitialToolPanel] = useState<
    Partial<PersistedMindWorkspacePayload["toolPanel"]> | undefined
  >(undefined);
  const [preferencesInitialGroup, setPreferencesInitialGroup] = useState<"global-general" | "sync">("global-general");
  const [conflictModalOpen, setConflictModalOpen] = useState(false);
  const [syncSettings, setSyncSettings] = useState<
    SyncSettingsConfig & { hasSavedPassphrase?: boolean }
  >({
    provider: "",
    bucketOrRepo: "",
    regionOrBranch: "",
    prefix: "",
    e2eeEnabled: false,
    hasSavedPassphrase: false,
  });
  const [syncStatus, setSyncStatus] = useState<{
    state: "disabled" | "synced" | "syncing" | "offline" | "conflict" | "error";
    label: string;
    conflictCount?: number;
    errorMessage?: string;
  }>({ state: "disabled", label: "Local Only" });
  const [syncConflicts, setSyncConflicts] = useState<SyncConflictItem[]>([]);
  const [recorderStatus, setRecorderStatus] = useState<RecorderStatus>({
    recording: false,
    elapsedSeconds: 0,
  });
  const [lastRecordingResult, setLastRecordingResult] = useState<RecorderResult | null>(null);
  const [lastTranscript, setLastTranscript] = useState<RecorderTranscript | null>(null);
  const [mindPlugins, setMindPlugins] = useState<MindPluginSummary[]>([]);

  const emptyStatusItems = useMemo(() => [], []);
  const emptyRailPanels = useMemo(() => [], []);
  const emptySlashCommands = useMemo(() => [], []);

  const pluginStatusItems = useSyncExternalStore(
    (cb) => pluginRegistry?.subscribe(cb) ?? (() => {}),
    () => (pluginRegistry ? pluginRegistry.getStatusBarItems() : emptyStatusItems),
  );
  const pluginRailPanels = useSyncExternalStore(
    (cb) => pluginRegistry?.subscribe(cb) ?? (() => {}),
    () => (pluginRegistry ? pluginRegistry.getRailPanels() : emptyRailPanels),
  );
  const pluginSlashCommands = useSyncExternalStore(
    (cb) => pluginRegistry?.subscribe(cb) ?? (() => {}),
    () => (pluginRegistry ? pluginRegistry.getSlashCommands() : emptySlashCommands),
  );
  const [requestOpenUri, setRequestOpenUri] = useState<{ uri: string; title?: string; seq: number } | null>(null);
  const [requestRenameTab, setRequestRenameTab] = useState<{ oldPath: string; newPath: string; seq: number } | null>(null);
  const [openTabUris, setOpenTabUris] = useState<string[]>([]);
  const openTabUrisRef = useRef<string[]>([]);
  openTabUrisRef.current = openTabUris;
  const [activeNoteUri, setActiveNoteUri] = useState<string | undefined>(undefined);
  useModalFocusGuard();
  const [backlinksByUri, setBacklinksByUri] = useState<Record<string, NoteBacklinkItem[]>>({});
  const [historyByUri, setHistoryByUri] = useState<Record<string, FileHistorySnapshot[]>>({});
  const [trashOpen, setTrashOpen] = useState(false);
  const [trashItems, setTrashItems] = useState<TrashItemEntry[]>([]);
  const queryRefreshListenersRef = useRef<Set<() => void>>(new Set());
  const queryRefreshTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const scheduleQueryRefresh = useCallback(() => {
    if (queryRefreshTimerRef.current) {
      clearTimeout(queryRefreshTimerRef.current);
    }
    queryRefreshTimerRef.current = setTimeout(() => {
      queryRefreshTimerRef.current = null;
      for (const listener of queryRefreshListenersRef.current) {
        listener();
      }
    }, 300);
  }, []);
  useEffect(() => {
    return () => {
      if (queryRefreshTimerRef.current) {
        clearTimeout(queryRefreshTimerRef.current);
        queryRefreshTimerRef.current = null;
      }
    };
  }, []);
  const [trashLoading, setTrashLoading] = useState(false);
  const [mindHealthOpen, setMindHealthOpen] = useState(false);
  const [mindHealthReport, setMindHealthReport] = useState<MindHealthReport | null>(null);
  const [mindHealthLoading, setMindHealthLoading] = useState(false);
  const [mindHealthError, setMindHealthError] = useState<string | null>(null);
  const [preferences, setPreferences] = useState<UserPreferences>(() => loadPreferences());
  const [lastPdfExportDir, setLastPdfExportDir] = useState<string>("");
  const [systemThemeTick, setSystemThemeTick] = useState(0);
  const effectiveTheme = useMemo(() => {
    void systemThemeTick;
    return resolveThemeMode(preferences.themeMode);
  }, [preferences.themeMode, systemThemeTick]);

  useEffect(() => {
    if (
      preferences.themeMode !== "system" ||
      typeof window === "undefined" ||
      typeof window.matchMedia !== "function"
    ) {
      return;
    }
    const mq = window.matchMedia("(prefers-color-scheme: light)");
    const onChange = () => setSystemThemeTick((t) => t + 1);
    mq.addEventListener?.("change", onChange);
    return () => mq.removeEventListener?.("change", onChange);
  }, [preferences.themeMode]);
  const [editingPropertiesUri, setEditingPropertiesUri] = useState<string | null>(null);
  const [printTarget, setPrintTarget] = useState<PrintDocumentTarget | null>(null);
  const [preferencesOpen, setPreferencesOpen] = useState(false);
  const [semanticStatus, setSemanticStatus] = useState<SemanticSearchStatus | null>(null);
  const [sttStatus, setSttStatus] = useState<STTStatus | null>(null);
  const [aiSettings, setAiSettings] = useState<AISettings | null>(null);
  const [aiProfiles, setAiProfiles] = useState<AIProfile[]>([]);
  const [audioSettings, setAudioSettings] = useState<AudioProcessingSettings | null>(null);
  const [audioExportFormats, setAudioExportFormats] = useState<string[]>(["wav"]);
  const [startupWarnings, setStartupWarnings] = useState<
    Array<{ code: string; title: string; message: string; path?: string }>
  >([]);
  const [semanticIndexState, setSemanticIndexState] = useState<"disabled" | "indexing" | "indexed" | "error">("disabled");
  const [semanticIndexProgress, setSemanticIndexProgress] = useState<{
    completed: number;
    total: number;
  } | null>(null);

  useEffect(() => {
    if (!workspaceGateway?.subscribeSemanticIndexStatus) return;
    return workspaceGateway.subscribeSemanticIndexStatus((ev) => {
      if (
        ev.state === "indexing" ||
        ev.state === "indexed" ||
        ev.state === "disabled" ||
        ev.state === "error"
      ) {
        semanticEventSeenRef.current = true;
        setSemanticIndexState(ev.state);
        if (ev.state === "indexing" && typeof ev.total === "number" && ev.total > 0) {
          setSemanticIndexProgress({
            completed: typeof ev.completed === "number" ? ev.completed : 0,
            total: ev.total,
          });
        } else if (ev.state !== "indexing") {
          setSemanticIndexProgress(null);
          if (ev.state === "error" && ev.error) {
            setError(`Semantic indexing failed: ${ev.error}`);
          }
        }
      }
    });
  }, [workspaceGateway]);

  useEffect(() => {
    semanticEventSeenRef.current = false;
    setSemanticIndexProgress(null);
    if (!workspaceGateway?.getSemanticSearchStatus) return;
    let cancelled = false;
    workspaceGateway
      .getSemanticSearchStatus()
      .then((status) => {
        if (!cancelled) {
          setSemanticStatus(status);
          if (!semanticEventSeenRef.current) {
            setSemanticIndexState(
              !status.activeModelId ? "disabled" : status.indexing ? "indexing" : "indexed",
            );
          }
        }
      })
      .catch((err: unknown) => {
        console.error("Failed to fetch semantic search status:", err);
      });
    return () => {
      cancelled = true;
    };
  }, [workspace?.activeMind?.mindId, workspaceGateway]);

  useEffect(() => {
    if (!preferencesOpen || !workspaceGateway) return;
    let cancelled = false;
    if (workspaceGateway.getSemanticSearchStatus) {
      workspaceGateway
        .getSemanticSearchStatus()
        .then((status) => {
          if (!cancelled) setSemanticStatus(status);
        })
        .catch((err: unknown) => {
          console.error("Failed to refresh semantic search status:", err);
        });
    }
    if (workspaceGateway.getAISettings) {
      workspaceGateway
        .getAISettings()
        .then((settings) => {
          if (!cancelled) setAiSettings(settings);
        })
        .catch((err: unknown) => {
          console.error("Failed to refresh AI settings:", err);
        });
    }
    if (workspaceGateway.listAIProfiles) {
      workspaceGateway
        .listAIProfiles()
        .then((profiles) => {
          if (!cancelled && Array.isArray(profiles)) setAiProfiles(profiles);
        })
        .catch((err: unknown) => {
          console.error("Failed to refresh AI profiles:", err);
        });
    }
    if (workspaceGateway.getSTTStatus) {
      workspaceGateway
        .getSTTStatus()
        .then((status) => {
          if (!cancelled) setSttStatus(status);
        })
        .catch((err: unknown) => {
          console.error("Failed to refresh STT status:", err);
        });
    }
    if (workspaceGateway.getAudioSettings) {
      workspaceGateway
        .getAudioSettings()
        .then((settings) => {
          if (!cancelled) setAudioSettings(settings);
        })
        .catch((err: unknown) => {
          console.error("Failed to refresh audio settings:", err);
        });
    }
    if (workspaceGateway.getAudioExportFormats) {
      workspaceGateway
        .getAudioExportFormats()
        .then((formats) => {
          if (!cancelled && Array.isArray(formats) && formats.length > 0) {
            setAudioExportFormats(formats);
          }
        })
        .catch(() => {});
    }
    return () => {
      cancelled = true;
    };
  }, [preferencesOpen, workspaceGateway]);

  const handleInstallSemanticModel = useCallback(
    async (modelId: string) => {
      if (!workspaceGateway?.installSemanticModel) return;
      const next = await workspaceGateway.installSemanticModel(modelId);
      setSemanticStatus(next);
      setSemanticIndexState(!next.activeModelId ? "disabled" : next.indexing ? "indexing" : "indexed");
    },
    [workspaceGateway],
  );

  const handleSelectSemanticModel = useCallback(
    async (modelId: string) => {
      if (!workspaceGateway?.selectSemanticModel) return;
      const next = await workspaceGateway.selectSemanticModel(modelId);
      setSemanticStatus(next);
      setSemanticIndexState(!next.activeModelId ? "disabled" : next.indexing ? "indexing" : "indexed");
    },
    [workspaceGateway],
  );

  const handleRemoveSemanticModel = useCallback(
    async (modelId: string) => {
      if (!workspaceGateway?.removeSemanticModel) return;
      const next = await workspaceGateway.removeSemanticModel(modelId);
      setSemanticStatus(next);
      setSemanticIndexState(!next.activeModelId ? "disabled" : next.indexing ? "indexing" : "indexed");
    },
    [workspaceGateway],
  );

  const handleRebuildSemanticIndex = useCallback(async () => {
    if (!workspaceGateway?.rebuildSemanticIndex) return;
    const next = await workspaceGateway.rebuildSemanticIndex();
    setSemanticStatus(next);
    setSemanticIndexState(!next.activeModelId ? "disabled" : next.indexing ? "indexing" : "indexed");
  }, [workspaceGateway]);

  useEffect(() => {
    applyPreferencesToDocument(preferences);
  }, [preferences, effectiveTheme]);

  useEffect(() => {
    if (!workspaceGateway?.getAppSettings) return;
    let cancelled = false;
    workspaceGateway
      .getAppSettings()
      .then((settings) => {
        if (cancelled) return;
        if (settings.preferences) {
          const globalTheme =
            settings.themeMode === "light" || settings.themeMode === "dark" || settings.themeMode === "system"
              ? settings.themeMode
              : settings.preferences.themeMode;
          const merged: UserPreferences = {
            ...loadPreferences(),
            ...settings.preferences,
            themeMode: globalTheme ?? loadPreferences().themeMode,
            fontSizes: {
              ...loadPreferences().fontSizes,
              ...(settings.preferences.fontSizes ?? {}),
            },
          };
          setPreferences(merged);
          savePreferences(merged);
        } else if (
          settings.themeMode === "light" ||
          settings.themeMode === "dark" ||
          settings.themeMode === "system"
        ) {
          const globalTheme = settings.themeMode as "light" | "dark" | "system";
          setPreferences((prev) => {
            const next: UserPreferences = { ...prev, themeMode: globalTheme };
            savePreferences(next);
            return next;
          });
        } else if (workspaceGateway.saveUIPreferences) {
          // One-time migration from WebView localStorage into <AppDataDir>/settings.json.
          try {
            if (window.localStorage.getItem("braindump.preferences")) {
              void workspaceGateway.saveUIPreferences(loadPreferences()).catch(() => {});
            }
          } catch {
            // Ignore localStorage access errors.
          }
        }
        if (settings.lastPdfExportDir) {
          setLastPdfExportDir(settings.lastPdfExportDir);
        } else if (workspaceGateway.saveLastPDFExportDir) {
          try {
            const legacyDir = window.localStorage.getItem("braindump.lastPdfExportDir");
            if (legacyDir) {
              setLastPdfExportDir(legacyDir);
              void workspaceGateway.saveLastPDFExportDir(legacyDir).catch(() => {});
            }
          } catch {
            // Ignore localStorage access errors.
          }
        }
      })
      .catch((err: unknown) => {
        console.error("[App] Failed to load app settings:", err);
      });
    return () => {
      cancelled = true;
    };
  }, [workspaceGateway]);

  useEffect(() => {
    const mindId = workspace?.activeMind?.mindId;
    if (!mindId || !workspaceGateway?.getMindPreferences) return;
    let cancelled = false;
    workspaceGateway
      .getMindPreferences()
      .then((mindPrefs) => {
        if (cancelled || !mindPrefs) return;
        setPreferences((prev) => {
          const merged: UserPreferences = {
            ...prev,
            ...mindPrefs,
            themeMode: prev.themeMode,
            linkColor: mindPrefs.linkColor || prev.linkColor,
            fontSizes: {
              ...prev.fontSizes,
              ...(mindPrefs.fontSizes ?? {}),
            },
          };
          savePreferences(merged);
          return merged;
        });
      })
      .catch((err: unknown) => {
        console.error("[App] Failed to load mind preferences:", err);
      });
    return () => {
      cancelled = true;
    };
  }, [workspace?.activeMind?.mindId, workspaceGateway]);

  const handleChangePreferences = useCallback(
    (next: UserPreferences) => {
      const themeChanged = next.themeMode !== preferences.themeMode;
      setPreferences(next);
      savePreferences(next);
      if (themeChanged && workspaceGateway?.saveThemeMode) {
        void workspaceGateway.saveThemeMode(next.themeMode).catch((err: unknown) => {
          console.error("[App] Failed to persist global theme mode:", err);
        });
      }
      if (workspaceGateway?.saveMindPreferences) {
        void workspaceGateway.saveMindPreferences(next).catch((err: unknown) => {
          console.error("[App] Failed to persist mind preferences:", err);
        });
      } else if (workspaceGateway?.saveUIPreferences) {
        void workspaceGateway.saveUIPreferences(next).catch((err: unknown) => {
          console.error("[App] Failed to persist UI preferences:", err);
        });
      }
    },
    [preferences.themeMode, workspaceGateway],
  );

  const showLineNumbers = preferences.showLineNumbers;
  const eventTimeRounding = preferences.eventTimeRounding;

  const handleToggleLineNumbers = useCallback(
    (show: boolean) => {
      handleChangePreferences({ ...preferences, showLineNumbers: show });
    },
    [handleChangePreferences, preferences],
  );

  const afterSaveRef = useRef<(() => Promise<void> | void) | null>(null);
  const refreshBacklinksRef = useRef<((uri: string) => Promise<void>) | null>(null);
  const newlyCreatedEventsRef = useRef<Record<string, string>>({});
  const [virtualNotes, setVirtualNotes] = useState<string[]>([]);
  const openedVirtualRef = useRef<Set<string>>(new Set());
  const virtualNotesRef = useRef<string[]>([]);
  virtualNotesRef.current = virtualNotes;

  const {
    noteBuffers,
    setNoteBuffers,
    noteBuffersRef,
    loadedNotes,
    setLoadedNotes,
    loadedNotesRef,
    saveState,
    failedNotesRef,
    movedAwayPathsRef,
    pendingSavesRef,
    inFlightSavesRef,
    saveTimersRef,
    ensureNoteLoaded,
    handleNoteChange,
    resetNoteBuffers,
  } = useNoteBuffers({
    readNote: workspaceGateway?.readNote,
    saveNote: workspaceGateway?.saveNote,
    setDirtyBuffer: workspaceGateway?.setDirtyBuffer,
    onError: setError,
    onEventSaved: () => setDailyNotesByDate({}),
    onAfterSave: () => afterSaveRef.current?.(),
    isVirtualPath: (relPath) =>
      openedVirtualRef.current.has(relPath) || virtualNotesRef.current.includes(relPath),
    formatTitle: (relPath) => formatTabTitle(relPath),
  });
  const loadingDailyRef = useRef<Set<string>>(new Set());
  const tabScrollTopRef = useRef<Record<string, number>>({});
  const eventCardCacheRef = useRef<Record<string, DailyEventEntry>>({});
  const refreshSeqRef = useRef(0);
  const syncInFlightRef = useRef(false);
  const syncEventSeenRef = useRef(false);
  const semanticEventSeenRef = useRef(false);
  const activeMindIdRef = useRef<string | undefined>(undefined);
  activeMindIdRef.current = workspace?.activeMind?.mindId;
  const todosRef = useRef(todos);
  todosRef.current = todos;
  const todosBySourcePath = useMemo(() => {
    const map = new Map<string, ReturnType<typeof mapBackendTodoToItem>[]>();
    for (const t of todos) {
      const mapped = mapBackendTodoToItem(t);
      const list = map.get(t.sourcePath);
      if (list) {
        list.push(mapped);
      } else {
        map.set(t.sourcePath, [mapped]);
      }
    }
    return map;
  }, [todos]);
  const todosBySourcePathRef = useRef(todosBySourcePath);
  todosBySourcePathRef.current = todosBySourcePath;
  const openSeqRef = useRef(0);

  const ensureNoteLoadedRef = useRef<((relPath: string) => void) | null>(null);
  const queueOpenUri = useCallback((uri: string, title?: string) => {
    failedNotesRef.current.delete(uri);
    openSeqRef.current += 1;
    setRequestOpenUri({ uri, title, seq: openSeqRef.current });
    if (!uri.includes("://")) {
      setActiveNoteUri(uri);
      if (detectDocumentKind(uri) === "unsupported") {
        ensureNoteLoadedRef.current?.(uri);
      }
    }
  }, []);

  const queueRenameTab = useCallback((oldPath: string, newPath: string) => {
    openSeqRef.current += 1;
    setRequestRenameTab({ oldPath, newPath, seq: openSeqRef.current });
  }, []);

  const refreshWorkspaceFilesAndTodos = useCallback(async () => {
    if (!workspaceGateway) {
      return;
    }
    const seq = ++refreshSeqRef.current;
    const expectedMindId = activeMindIdRef.current;
    try {
      const openDailyDates = openTabUrisRef.current
        .filter((uri) => uri.startsWith("daily://"))
        .map((uri) => uri.slice("daily://".length))
        .filter((date) => /^\d{4}-\d{2}-\d{2}$/.test(date));
      const [files, todoList, vNotes, ...dailyResults] = await Promise.all([
        workspaceGateway.listFiles(),
        workspaceGateway.listTodos("all"),
        workspaceGateway.listVirtualNotes
          ? workspaceGateway.listVirtualNotes().catch(() => [] as string[])
          : Promise.resolve([] as string[]),
        ...openDailyDates.map((date) =>
          workspaceGateway.getDailyNote(date).catch((err: unknown) => {
            console.error(`Failed to refresh daily note ${date}:`, err);
            return null;
          }),
        ),
      ]);
      if (seq !== refreshSeqRef.current || activeMindIdRef.current !== expectedMindId) {
        return;
      }
      setWorkspace((prev) => (prev ? { ...prev, files: files ?? [] } : prev));
      setVirtualNotes(vNotes ?? []);
      setTodos(todoList ?? []);
      if (openDailyDates.length > 0) {
        setDailyNotesByDate((prev) => {
          const next = { ...prev };
          openDailyDates.forEach((date, idx) => {
            const daily = dailyResults[idx];
            if (daily) {
              next[date] = (daily.cards ?? []).map((c) => ({
                id: c.eventId,
                path: c.eventPath,
                title: c.title,
                createdAt: c.occurredAt,
                body: c.body,
              }));
            }
          });
          return next;
        });
      }
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : "Failed to refresh workspace");
    }
  }, [workspaceGateway]);

  const runSyncPass = useCallback(async () => {
    if (!workspaceGateway?.triggerSync || syncInFlightRef.current) {
      return;
    }
    syncInFlightRef.current = true;
    try {
      const pendingEntries = Object.entries(pendingSavesRef.current);
      if (pendingEntries.length > 0 && workspaceGateway.saveNote) {
        for (const [p] of pendingEntries) {
          if (saveTimersRef.current[p]) {
            clearTimeout(saveTimersRef.current[p]);
            delete saveTimersRef.current[p];
          }
        }
        await Promise.all(
          pendingEntries.map(async ([p, content]) => {
            if (content !== undefined) {
              const formatted = formatAllMarkdownTables(content);
              inFlightSavesRef.current[p] = formatted;
              try {
                await workspaceGateway.saveNote(p, formatted);
                if (pendingSavesRef.current[p] === content) {
                  delete pendingSavesRef.current[p];
                }
              } finally {
                if (inFlightSavesRef.current[p] === formatted) {
                  delete inFlightSavesRef.current[p];
                }
              }
            }
          }),
        );
      }
      const res = await workspaceGateway.triggerSync();
      setSyncStatus(mapBackendSyncStatus(res.status));
      const conflicts = res.conflicts ?? [];
      setSyncConflicts(conflicts);
      if (conflicts.length > 0) {
        setConflictModalOpen(true);
      }
      await refreshWorkspaceFilesAndTodos();
      if (conflicts.length === 0) {
        setDailyNotesByDate({});
        const latestFiles = workspaceGateway.listFiles ? await workspaceGateway.listFiles() : null;
        const existingPaths = latestFiles ? new Set(latestFiles.filter((f) => !f.isDir).map((f) => f.path)) : null;
        if (existingPaths) {
          const deletedTabs = openTabUrisRef.current.filter(
            (p) =>
              !p.startsWith("daily://") &&
              !p.startsWith("todos://") &&
              !existingPaths.has(p) &&
              pendingSavesRef.current[p] === undefined,
          );
          if (deletedTabs.length > 0) {
            setOpenTabUris((prev) => prev.filter((u) => !deletedTabs.includes(u)));
          }
        }
        const cleanOpenPaths = openTabUrisRef.current.filter(
          (p) =>
            !p.startsWith("daily://") &&
            !p.startsWith("todos://") &&
            (!existingPaths || existingPaths.has(p)) &&
            loadedNotesRef.current[p] &&
            pendingSavesRef.current[p] === undefined &&
            inFlightSavesRef.current[p] === undefined &&
            saveTimersRef.current[p] === undefined,
        );
        await Promise.all(
          cleanOpenPaths.map(async (p) => {
            const bufferBeforeRead = noteBuffersRef.current[p];
            try {
              const doc = await workspaceGateway.readNote(p);
              if (
                doc?.content !== undefined &&
                pendingSavesRef.current[p] === undefined &&
                inFlightSavesRef.current[p] === undefined &&
                saveTimersRef.current[p] === undefined &&
                noteBuffersRef.current[p] === bufferBeforeRead
              ) {
                setNoteBuffers((prev) =>
                  prev[p] === doc.content ? prev : { ...prev, [p]: doc.content },
                );
              }
              await refreshBacklinksRef.current?.(p);
            } catch (err: unknown) {
              console.warn(`[App] Failed to reload note ${p} after sync:`, err);
            }
          }),
        );
      }
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : "Sync failed";
      setSyncStatus({
        state: "error",
        label: "Sync Error",
        errorMessage: msg,
      });
      setError(msg);
    } finally {
      syncInFlightRef.current = false;
    }
  }, [refreshWorkspaceFilesAndTodos, workspaceGateway]);

  const autoSyncEnabled = Boolean(
    workspaceGateway?.triggerSync &&
      workspace?.activeMind?.mindId &&
      syncSettings.provider !== "" &&
      syncStatus.state !== "disabled" &&
      syncStatus.state !== "conflict",
  );
  const { scheduleAutoSync } = useAutoSync({
    enabled: autoSyncEnabled,
    syncKey: workspace?.activeMind?.mindId,
    onSync: runSyncPass,
  });
  const refreshBacklinksAndHistory = useCallback(
    async (uri: string) => {
      if (
        !workspaceGateway ||
        !uri ||
        uri.startsWith("daily://") ||
        uri.startsWith("todos://")
      ) {
        return;
      }
      if (workspaceGateway.getBacklinks) {
        try {
          const links = await workspaceGateway.getBacklinks(uri);
          if (Array.isArray(links)) {
            setBacklinksByUri((prev) => ({ ...prev, [uri]: links }));
          }
        } catch {
          // Non-fatal: backlinks drawer stays empty if index is unavailable.
        }
      }
      if (workspaceGateway.listFileHistory) {
        try {
          const snaps = await workspaceGateway.listFileHistory(uri);
          if (Array.isArray(snaps)) {
            setHistoryByUri((prev) => ({ ...prev, [uri]: snaps }));
          }
        } catch {
          // Non-fatal: history drawer stays empty if unavailable.
        }
      }
    },
    [workspaceGateway],
  );
  refreshBacklinksRef.current = refreshBacklinksAndHistory;

  useEffect(() => {
    for (const uri of openTabUris) {
      void refreshBacklinksAndHistory(uri);
    }
  }, [openTabUris, refreshBacklinksAndHistory]);

  const handleOpenTrash = useCallback(async () => {
    setTrashOpen(true);
    if (!workspaceGateway?.listTrash) return;
    setTrashLoading(true);
    try {
      const items = await workspaceGateway.listTrash();
      setTrashItems(Array.isArray(items) ? items : []);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load trash");
    } finally {
      setTrashLoading(false);
    }
  }, [workspaceGateway]);

  const refreshMindHealth = useCallback(async () => {
    if (!workspaceGateway?.runMindHealthChecks) return;
    setMindHealthLoading(true);
    setMindHealthError(null);
    try {
      const report = await workspaceGateway.runMindHealthChecks();
      setMindHealthReport(report);
    } catch (err) {
      setMindHealthError(err instanceof Error ? err.message : "Failed to run Mind health checks");
    } finally {
      setMindHealthLoading(false);
    }
  }, [workspaceGateway]);

  const handleOpenMindHealth = useCallback(async () => {
    setMindHealthOpen(true);
    await refreshMindHealth();
  }, [refreshMindHealth]);

  const handleApplyMindHealthFix = useCallback(
    async (fix: MindHealthFix) => {
      if (fix.kind === "merge_note") {
        if (!workspaceGateway?.mergeNotes) {
          throw new Error("Merge notes is unavailable");
        }
        await workspaceGateway.mergeNotes(fix.sourcePath, fix.targetPath);
      } else if (fix.kind === "rewrite_link_target") {
        if (!workspaceGateway?.rewriteLinkTarget) {
          throw new Error("Rewrite link target is unavailable");
        }
        await workspaceGateway.rewriteLinkTarget(fix.sourcePath, fix.targetPath);
      }
      await refreshWorkspaceFilesAndTodos();
      await refreshMindHealth();
    },
    [refreshMindHealth, refreshWorkspaceFilesAndTodos, workspaceGateway],
  );

  const handleRestoreTrashItem = useCallback(
    async (trashId: string) => {
      if (!workspaceGateway?.restoreFromTrash) return;
      try {
        const restoredPath = await workspaceGateway.restoreFromTrash(trashId);
        if (workspaceGateway.listTrash) {
          const items = await workspaceGateway.listTrash();
          setTrashItems(Array.isArray(items) ? items : []);
        }
        await refreshWorkspaceFilesAndTodos();
        if (restoredPath && restoredPath.toLowerCase().endsWith(".md")) {
          queueOpenUri(restoredPath, formatTabTitle(restoredPath));
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : "Failed to restore item from trash");
      }
    },
    [queueOpenUri, refreshWorkspaceFilesAndTodos, workspaceGateway],
  );

  const handleRestoreHistorySnapshot = useCallback(
    async (uri: string, snapshotId: string) => {
      if (!workspaceGateway?.restoreFileHistory) return;
      try {
        const restored = await workspaceGateway.restoreFileHistory(uri, snapshotId);
        setLoadedNotes((prev) => ({ ...prev, [uri]: true }));
        setNoteBuffers((prev) => ({ ...prev, [uri]: restored }));
        await refreshBacklinksAndHistory(uri);
        await refreshWorkspaceFilesAndTodos();
      } catch (err) {
        setError(err instanceof Error ? err.message : "Failed to restore snapshot");
      }
    },
    [refreshBacklinksAndHistory, refreshWorkspaceFilesAndTodos, workspaceGateway],
  );

  afterSaveRef.current = () => {
    scheduleAutoSync();
    for (const uri of openTabUris) {
      void refreshBacklinksAndHistory(uri);
    }
    return refreshWorkspaceFilesAndTodos();
  };

  useEffect(() => {
    if (!workspaceGateway || !workspace?.activeMind?.mindId || typeof window === "undefined") {
      return;
    }
    const handleFocus = () => {
      void refreshWorkspaceFilesAndTodos();
      scheduleAutoSync();
    };
    window.addEventListener("focus", handleFocus);
    return () => {
      window.removeEventListener("focus", handleFocus);
    };
  }, [refreshWorkspaceFilesAndTodos, scheduleAutoSync, workspace?.activeMind?.mindId, workspaceGateway]);

  useEffect(() => {
    let active = true;
    gateway
      .getHealthStatus()
      .then((report) => {
        if (active) {
          setHealth(report);
        }
      })
      .catch((err: unknown) => {
        if (active) {
          setError(err instanceof Error ? err.message : "Backend unavailable");
        }
      });
  return () => {
      active = false;
    };
  }, [gateway]);

  useEffect(() => {
    let active = true;
    const applyStatus = (status: UpdateStatusEvent | null | undefined) => {
      if (!active || !status) return;
      const normalizedVersion = (status.latestVersion ?? "").replace(/^v/, "");
      if (status.state === "downloading") {
        setSignedUpdateReady(null);
        setSignedUpdateProgress({ state: "downloading", version: normalizedVersion });
      } else if (status.state === "ready_to_apply" && status.latestVersion) {
        setSignedUpdateProgress((prev) => (prev?.state === "reloading" ? prev : null));
        setSignedUpdateReady({
          version: normalizedVersion,
          verified: true,
        });
      } else if (status.state === "up_to_date") {
        setSignedUpdateReady(null);
        setSignedUpdateProgress((prev) => (prev?.state === "downloading" ? null : prev));
      } else if (status.state === "error") {
        setSignedUpdateProgress((prev) => (prev?.state === "downloading" ? null : prev));
      }
    };
    if (gateway.getUpdateStatus) {
      void gateway
        .getUpdateStatus()
        .then(applyStatus)
        .catch((err: unknown) => {
          console.error("Failed to fetch update status:", err);
        });
    }
    const unsubscribe = gateway.subscribeUpdateStatus?.(applyStatus);
    return () => {
      active = false;
      unsubscribe?.();
    };
  }, [gateway]);

  const loadSavedSessionForMind = useCallback(
    async (mindPath: string) => {
      if (!workspaceGateway?.loadWorkspaceSession || !mindPath.trim()) {
        return null;
      }
      try {
        return await workspaceGateway.loadWorkspaceSession(mindPath, windowId);
      } catch (err: unknown) {
        console.warn("[App] failed to load saved workspace session", err);
        return null;
      }
    },
    [windowId, workspaceGateway],
  );

  useEffect(() => {
    if (!workspaceGateway) {
      return;
    }
    let active = true;
    workspaceGateway
      .getWorkspaceState()
      .then(async (state) => {
        if (!active) {
          return;
        }
        if (state.activeMind?.rootDir && !initialPanes) {
          const saved = await loadSavedSessionForMind(state.activeMind.rootDir);
          if (!active) {
            return;
          }
          if (saved) {
            setActiveInitialPanes(saved.panes && saved.panes.length > 0 ? saved.panes : undefined);
            setActiveInitialLayout(saved.dockviewLayout);
            setActiveInitialToolPanel(saved.toolPanel);
          }
        }
        setWorkspace(state);
        setWorkspaceLoaded(true);
        if (state.activeMind) {
          const [todoList, vNotes] = await Promise.all([
            workspaceGateway.listTodos("all"),
            workspaceGateway.listVirtualNotes
              ? workspaceGateway.listVirtualNotes().catch(() => [] as string[])
              : Promise.resolve([] as string[]),
          ]);
          if (active) {
            setTodos(todoList ?? []);
            setVirtualNotes(vNotes ?? []);
          }
        }
      })
      .catch((err: unknown) => {
        if (active) {
          setError(err instanceof Error ? err.message : "Failed to load Mind");
          setWorkspaceLoaded(true);
        }
      });
  return () => {
      active = false;
    };
  }, [initialPanes, loadSavedSessionForMind, workspaceGateway]);

  useEffect(() => {
    if (!migrationOpen || !workspaceGateway?.subscribeMigrationProgress) {
      setMigrationProgress(null);
      return;
    }
    return workspaceGateway.subscribeMigrationProgress((ev) => {
      setMigrationProgress(ev);
    });
  }, [migrationOpen, workspaceGateway]);

  useEffect(() => {
    if (!workspaceGateway?.subscribeSyncStatus) {
      return;
    }
    return workspaceGateway.subscribeSyncStatus((ev) => {
      syncEventSeenRef.current = true;
      setSyncStatus(mapBackendSyncStatus(ev));
      if (ev.state === "synced") {
        setSyncConflicts([]);
        eventCardCacheRef.current = {};
        setDailyNotesByDate({});
        void refreshWorkspaceFilesAndTodos();
      }
    });
  }, [refreshWorkspaceFilesAndTodos, workspaceGateway]);

  useEffect(() => {
    if (!workspaceGateway?.subscribeAppActivity) {
      return;
    }
    return workspaceGateway.subscribeAppActivity((ev) => {
      setBackgroundActivity(ev.active && ev.message ? ev.message : null);
    });
  }, [workspaceGateway]);

  useEffect(() => {
    if (!workspaceGateway?.subscribeRecorderSilencePrompt) {
      return;
    }
    return workspaceGateway.subscribeRecorderSilencePrompt((ev) => {
      if (ev.active) {
        setSilencePrompt({
          active: true,
          remainingSeconds: ev.remainingSeconds ?? 60,
          silenceMinutes: ev.silenceMinutes ?? 5,
        });
      } else {
        setSilencePrompt(null);
      }
    });
  }, [workspaceGateway]);

  useEffect(() => {
    if (!silencePrompt?.active) {
      return;
    }
    const timer = window.setInterval(() => {
      setSilencePrompt((prev) => {
        if (!prev || !prev.active) return prev;
        if (prev.remainingSeconds <= 1) {
          return { ...prev, remainingSeconds: 0 };
        }
        return { ...prev, remainingSeconds: prev.remainingSeconds - 1 };
      });
    }, 1000);
    return () => window.clearInterval(timer);
  }, [silencePrompt?.active]);

  useEffect(() => {
    if (!workspaceGateway?.subscribeRecorderAutoStopped) {
      return;
    }
    return workspaceGateway.subscribeRecorderAutoStopped((ev) => {
      setSilencePrompt(null);
      setRecorderStatus({ recording: false, elapsedSeconds: 0 });
      if (ev.message) {
        setRecorderAutoStopNotice(ev.message);
      }
      if (ev.result?.assetPath) {
        const backendDurationSec =
          typeof ev.result.duration === "number" && ev.result.duration > 0
            ? ev.result.duration >= 1_000_000
              ? Math.round(ev.result.duration / 1_000_000_000)
              : Math.round(ev.result.duration)
            : 0;
        setLastRecordingResult({
          audioPath: ev.result.assetPath,
          eventPath: ev.result.eventPath ?? "",
          durationSeconds: backendDurationSec,
        });
        if (ev.result.eventPath && workspaceGateway.readNote) {
          void workspaceGateway
            .readNote(ev.result.eventPath)
            .then((updated) => {
              setNoteBuffers((prev) => ({ ...prev, [ev.result!.eventPath!]: updated.content }));
            })
            .catch(() => {});
        }
      }
      void refreshWorkspaceFilesAndTodos();
    });
  }, [refreshWorkspaceFilesAndTodos, setNoteBuffers, workspaceGateway]);

  useEffect(() => {
    let cancelled = false;
    if (workspaceGateway?.getStartupWarnings) {
      void workspaceGateway
        .getStartupWarnings()
        .then((report) => {
          if (!cancelled && report?.issues?.length) {
            setStartupWarnings(report.issues);
          }
        })
        .catch(() => {
          // Non-fatal: startup warnings are advisory only.
        });
    }
    const unsub = workspaceGateway?.subscribeStartupWarnings?.((report) => {
      if (!cancelled && report?.issues?.length) {
        setStartupWarnings(report.issues);
      }
    });
    return () => {
      cancelled = true;
      unsub?.();
    };
  }, [workspaceGateway]);

  useEffect(() => {
    if (!workspaceGateway?.subscribeIndexDelta) {
      return;
    }
    return workspaceGateway.subscribeIndexDelta((ev) => {
      if (ev?.path && ev.path.startsWith("events/")) {
        delete eventCardCacheRef.current[ev.path];
      } else {
        eventCardCacheRef.current = {};
      }
      setDailyNotesByDate({});
      void refreshWorkspaceFilesAndTodos();
      scheduleQueryRefresh();
      for (const uri of openTabUrisRef.current) {
        void refreshBacklinksRef.current?.(uri);
      }
      if (ev?.path && typeof window !== "undefined") {
        window.dispatchEvent(new CustomEvent("braindump:asset-updated", { detail: { path: ev.path } }));
      }
    });
  }, [refreshWorkspaceFilesAndTodos, workspaceGateway]);

  useEffect(() => {
    const mindId = workspace?.activeMind?.mindId;
    syncEventSeenRef.current = false;
    if (!workspaceGateway?.getSyncSettings || !mindId) {
      setSyncStatus({ state: "disabled", label: "Local Only" });
      setSyncConflicts([]);
      return;
    }
    let active = true;
    workspaceGateway
      .getSyncSettings()
      .then((cfg) => {
        if (!active) return;
        setSyncSettings(cfg);
        if (!syncEventSeenRef.current) {
          if (!cfg.provider) {
            setSyncStatus({ state: "disabled", label: "Local Only" });
          } else {
            setSyncStatus({ state: "synced", label: "Sync Ready" });
          }
        }
      })
      .catch((err: unknown) => {
        if (!active) return;
        setSyncStatus({
          state: "error",
          label: "Auth / Config Error",
          errorMessage: err instanceof Error ? err.message : "Failed to load sync config",
        });
      });
  return () => {
      active = false;
    };
  }, [workspace?.activeMind?.mindId, workspaceGateway]);

  const refreshMindPlugins = useCallback(async () => {
    if (!workspaceGateway?.listPlugins) {
      return;
    }
    try {
      const list = await workspaceGateway.listPlugins();
      setMindPlugins(list ?? []);
    } catch (err: unknown) {
      console.error("Failed to list mind plugins:", err);
      setMindPlugins([]);
    }
  }, [workspaceGateway]);

  useEffect(() => {
    void refreshMindPlugins();
  }, [refreshMindPlugins, workspace?.activeMind?.mindId]);

  useEffect(() => {
    if (!workspaceGateway?.getRecordingStatus) {
      return;
    }
    let active = true;
    void workspaceGateway
      .getRecordingStatus()
      .then((st) => {
        if (!active) {
          return;
        }
        const startedMs = st.startedAt ? Date.parse(st.startedAt) : NaN;
        const elapsedSeconds =
          st.active && !Number.isNaN(startedMs)
            ? Math.max(0, Math.floor((Date.now() - startedMs) / 1000))
            : 0;
        setRecorderStatus({
          recording: st.active,
          elapsedSeconds,
          audioPath: st.assetPath,
          eventPath: st.eventPath,
        });
      })
      .catch((err: unknown) => {
        console.error("Failed to fetch recording status:", err);
      });
  return () => {
      active = false;
    };
  }, [workspace?.activeMind?.mindId, workspaceGateway]);

  useEffect(() => {
    if (!recorderStatus.recording || recorderStatus.paused) {
      return;
    }
    const timer = setInterval(() => {
      setRecorderStatus((prev) =>
        prev.recording && !prev.paused
          ? { ...prev, elapsedSeconds: prev.elapsedSeconds + 1 }
          : prev,
      );
    }, 1000);
    return () => clearInterval(timer);
  }, [recorderStatus.paused, recorderStatus.recording]);

function readFileAsArrayBuffer(file: File): Promise<ArrayBuffer> {
  if (typeof file.arrayBuffer === "function") {
    return file.arrayBuffer();
  }
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      if (reader.result instanceof ArrayBuffer) {
        resolve(reader.result);
      } else {
        reject(new Error("Failed to read file bytes"));
      }
    };
    reader.onerror = () => reject(reader.error ?? new Error("Failed to read file"));
    reader.readAsArrayBuffer(file);
  });
}

function arrayBufferToBase64(buffer: ArrayBuffer): string {
  const bytes = new Uint8Array(buffer);
  const chunkSize = 0x8000;
  let binary = "";
  for (let i = 0; i < bytes.length; i += chunkSize) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunkSize));
  }
  return btoa(binary);
}

function base64ToArrayBuffer(b64: string): ArrayBuffer {
  const binary = atob(b64);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i += 1) {
    bytes[i] = binary.charCodeAt(i);
  }
  return bytes.buffer;
}

  const viewerDeps = useMemo(
    () => ({
      ...createViewerDeps(async (relPath) => {
        if (!workspaceGateway?.readAssetBase64) {
          return new ArrayBuffer(0);
        }
        const b64 = await workspaceGateway.readAssetBase64(relPath);
        return base64ToArrayBuffer(b64);
      }),
      getHtmlEmbedUrl: workspaceGateway?.readAssetBase64
        ? (relPath: string) => `/__mind_html__?path=${encodeURIComponent(relPath)}`
        : undefined,
    }),
    [workspaceGateway],
  );

  useEffect(() => {
    const preventFileNavigation = (ev: DragEvent) => {
      if (ev.defaultPrevented) return;
      const types = Array.from(ev.dataTransfer?.types ?? []);
      if (!types.includes("Files") && (ev.dataTransfer?.files?.length ?? 0) === 0) return;
      ev.preventDefault();
      if (ev.type === "dragover" && ev.dataTransfer) {
        ev.dataTransfer.dropEffect = "none";
      }
    };
    window.addEventListener("dragover", preventFileNavigation);
    window.addEventListener("drop", preventFileNavigation);
    return () => {
      window.removeEventListener("dragover", preventFileNavigation);
      window.removeEventListener("drop", preventFileNavigation);
    };
  }, []);

  useEffect(() => {
    if (!workspaceGateway?.subscribeFilesDropped) {
      return undefined;
    }
    return workspaceGateway.subscribeFilesDropped((ev) => {
      const currentWindowId = new URLSearchParams(window.location.search).get("windowId") || "main";
      if (ev.windowId !== currentWindowId) return;
      if (ev.error) {
        setError(ev.error);
        return;
      }
      if (ev.links.length === 0) return;
      void refreshWorkspaceFilesAndTodos();
      const hit =
        typeof document.elementFromPoint === "function"
          ? document.elementFromPoint(ev.x, ev.y)
          : null;
      const paneHit = hit?.closest('[data-testid^="workspace-pane-"]');
      const target =
        hit?.closest('[data-file-drop-target="true"]') ??
        paneHit?.querySelector('[data-file-drop-target="true"]') ??
        document.querySelector('[data-file-drop-target="true"]');
      const formattedLinks = ev.links.map(formatDroppedAssetLink);
      target?.dispatchEvent(
        new CustomEvent("braindump:files-dropped", {
          bubbles: true,
          detail: { x: ev.x, y: ev.y, links: formattedLinks },
        }),
      );
    });
  }, [refreshWorkspaceFilesAndTodos, workspaceGateway]);

  ensureNoteLoadedRef.current = ensureNoteLoaded;

  const ensureDailyLoaded = useCallback(
    (date: string) => {
      if (!workspaceGateway || dailyNotesByDate[date] || loadingDailyRef.current.has(date)) {
        return;
      }
      loadingDailyRef.current.add(date);
      workspaceGateway
        .getDailyNote(date)
        .then((daily) => {
          const entries: DailyEventEntry[] = (daily.cards ?? []).map((c) => ({
            id: c.eventId,
            path: c.eventPath,
            title: c.title,
            category: c.category,
            createdAt: c.occurredAt,
            body: c.body,
          }));
          setDailyNotesByDate((prev) => ({ ...prev, [date]: entries }));
        })
        .catch((err: unknown) => {
          setError(err instanceof Error ? err.message : `Failed to load daily note ${date}`);
        })
        .finally(() => {
          loadingDailyRef.current.delete(date);
        });
    },
    [dailyNotesByDate, workspaceGateway],
  );

  const loadEventCard = useCallback(
    async (eventPath: string): Promise<DailyEventEntry | null> => {
      const liveContent = noteBuffersRef.current[eventPath];
      const hasLive = typeof liveContent === "string";
      if (!hasLive) {
        const cached = eventCardCacheRef.current[eventPath];
        if (cached) {
          return cached;
        }
      }
      if (workspaceGateway?.getEventCard) {
        try {
          const card = await workspaceGateway.getEventCard(eventPath, hasLive ? liveContent : "");
          const eventTodos = todosBySourcePathRef.current.get(eventPath);
          const entry: DailyEventEntry = {
            id: card.id || eventPath,
            path: card.path || eventPath,
            title: card.title || eventPath,
            category: card.category,
            createdAt: card.createdAt,
            body: card.body,
            todos: eventTodos && eventTodos.length > 0 ? eventTodos : undefined,
          };
          if (!hasLive) {
            eventCardCacheRef.current[eventPath] = entry;
          }
          return entry;
        } catch (err: unknown) {
          console.error(`Failed to load event card for ${eventPath}:`, err);
          return null;
        }
      }
      let content = hasLive ? liveContent : undefined;
      if (content === undefined) {
        if (!workspaceGateway) {
          return null;
        }
        try {
          const doc = await workspaceGateway.readNote(eventPath);
          if (!doc || typeof doc.content !== "string") {
            return null;
          }
          content = doc.content;
        } catch {
          return null;
        }
      }
      const fm = parseFrontmatter(content);
      const categoryEntry = fm.entries.find((e) => e.key.toLowerCase() === "category");
      const withoutFrontmatter = content.replace(/^---\r?\n[\s\S]*?\r?\n---(?:\r?\n)?/, "");
      const titleMatch = /^#\s+(.+)$/m.exec(withoutFrontmatter);
      const body = withoutFrontmatter.replace(/^#\s+.+(?:\r?\n)?/, "").trim();
      const tsMatch = /events\/(\d{4}-\d{2}-\d{2})T(\d{2})-(\d{2})(?:-(\d{2}))?/.exec(eventPath);
      const createdAt = tsMatch ? `${tsMatch[1]}T${tsMatch[2]}:${tsMatch[3]}:${tsMatch[4] ?? "00"}` : "";
      const eventTodos = todosBySourcePathRef.current.get(eventPath);
      const entry: DailyEventEntry = {
        id: eventPath,
        path: eventPath,
        title: titleMatch?.[1]?.trim() || eventPath,
        category: categoryEntry?.value,
        createdAt,
        body,
        todos: eventTodos && eventTodos.length > 0 ? eventTodos : undefined,
      };
      if (!hasLive) {
        eventCardCacheRef.current[eventPath] = entry;
      }
      return entry;
    },
    [workspaceGateway],
  );

  useEffect(() => {
    if (!workspaceGateway || !workspace?.activeMind) {
      return;
    }
    for (const uri of openTabUris) {
      if (uri.startsWith("daily://")) {
        const rawDate = uri.slice("daily://".length);
        const date = /^\d{4}-\d{2}-\d{2}$/.test(rawDate)
          ? rawDate
          : new Date().toISOString().slice(0, 10);
        ensureDailyLoaded(date);
        continue;
      }
      if (uri === "todos://board" || uri === "todos://") {
        continue;
      }
      if (detectDocumentKind(uri) !== "unsupported") {
        continue;
      }
      ensureNoteLoaded(uri);
    }
  }, [ensureDailyLoaded, ensureNoteLoaded, openTabUris, workspace?.activeMind, workspaceGateway]);

  const activateMindState = useCallback(
    async (nextState: WorkspaceState) => {
      resetNoteBuffers();
      tabScrollTopRef.current = {};
      eventCardCacheRef.current = {};
      setDailyNotesByDate({});
      setOpenTabUris([]);
      setRequestOpenUri(null);
      setRequestRenameTab(null);
      const saved = nextState.activeMind?.rootDir
        ? await loadSavedSessionForMind(nextState.activeMind.rootDir)
        : null;
      setActiveInitialPanes(saved?.panes && saved.panes.length > 0 ? saved.panes : undefined);
      setActiveInitialLayout(saved?.dockviewLayout);
      setActiveInitialToolPanel(saved?.toolPanel);
      setTodos([]);
      setLastTranscript(null);
      setLastRecordingResult(null);
      setError(null);
      if (!nextState.activeMind) {
        setSyncSettings({
          provider: "",
          bucketOrRepo: "",
          regionOrBranch: "",
          prefix: "",
          e2eeEnabled: false,
          hasSavedPassphrase: false,
        });
        setSyncStatus({ state: "disabled", label: "Local Only" });
        setSyncConflicts([]);
      }
      setWorkspace(nextState);
      if (workspaceGateway && nextState.activeMind) {
        const [todoList, vNotes] = await Promise.all([
          workspaceGateway.listTodos("all"),
          workspaceGateway.listVirtualNotes
            ? workspaceGateway.listVirtualNotes().catch(() => [] as string[])
            : Promise.resolve([] as string[]),
        ]);
        setTodos(todoList ?? []);
        setVirtualNotes(vNotes ?? []);
      } else {
        setVirtualNotes([]);
      }
    },
    [loadSavedSessionForMind, resetNoteBuffers, workspaceGateway],
  );
  ensureNoteLoadedRef.current = ensureNoteLoaded;

  const handleSwitchMind = useCallback(
    async (mindId: string) => {
      if (!workspaceGateway || !mindId || mindId === workspace?.activeMind?.mindId) {
        return;
      }
      try {
        const nextState = await workspaceGateway.switchMind(mindId);
        await activateMindState(nextState);
      } catch (err: unknown) {
        setError(err instanceof Error ? err.message : "Failed to switch Mind");
      }
    },
    [activateMindState, workspace?.activeMind?.mindId, workspaceGateway],
  );

  const handleRenameMind = useCallback(
    async (mindId: string, newName: string) => {
      const trimmed = newName.trim();
      if (!workspaceGateway?.renameMind || !mindId || !trimmed) {
        return;
      }
      setCreatingMind(true);
      try {
        const nextState = await workspaceGateway.renameMind(mindId, trimmed);
        setWorkspace(nextState);
        setError(null);
      } catch (err: unknown) {
        setError(err instanceof Error ? err.message : "Failed to rename Mind");
      } finally {
        setCreatingMind(false);
      }
    },
    [workspaceGateway],
  );

  const handleDeleteMind = useCallback(
    async (mindId: string) => {
      if (!workspaceGateway?.deleteMind || !mindId) {
        return;
      }
      const deletedActive = mindId === workspace?.activeMind?.mindId;
      const deletedRoot = workspace?.minds.find((m) => m.mindId === mindId)?.rootDir;
      setCreatingMind(true);
      try {
        if (deletedActive) {
          resetNoteBuffers();
          tabScrollTopRef.current = {};
          eventCardCacheRef.current = {};
          setDailyNotesByDate({});
          setOpenTabUris([]);
          setRequestOpenUri(null);
          setRequestRenameTab(null);
          setActiveInitialPanes(undefined);
          setActiveInitialLayout(undefined);
          setActiveInitialToolPanel(undefined);
        }
        const nextState = await workspaceGateway.deleteMind(mindId);
        if (deletedRoot) {
          try {
            globalThis.localStorage?.removeItem(`braindump.workspaceLayout.${windowId}.${deletedRoot}`);
            globalThis.localStorage?.removeItem(`braindump.toolPanel.${windowId}.${deletedRoot}`);
          } catch {
            // ignore storage failures
          }
        }
        setMindManagerOpen(false);
        if (deletedActive) {
          await activateMindState(nextState);
        } else {
          setWorkspace(nextState);
          setError(null);
        }
      } catch (err: unknown) {
        setError(err instanceof Error ? err.message : "Failed to delete Mind");
      } finally {
        setCreatingMind(false);
      }
    },
    [activateMindState, resetNoteBuffers, windowId, workspace?.activeMind?.mindId, workspace?.minds, workspaceGateway],
  );

  const handleCreateMind = async (e: FormEvent) => {
    e.preventDefault();
    if (!workspaceGateway || !newMindName.trim()) {
      return;
    }
    setCreatingMind(true);
    try {
      const targetDir = firstRunMindsDir.trim();
      if (
        targetDir &&
        targetDir !== (workspace?.mindsDir ?? "") &&
        workspaceGateway.setMindsDir
      ) {
        await workspaceGateway.setMindsDir(targetDir, false);
      }
      const next = await workspaceGateway.createMind(newMindName.trim());
      await activateMindState(next);
      setMindManagerOpen(false);
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : "Failed to create Mind");
    } finally {
      setCreatingMind(false);
    }
  };

  const handleCreateNote = useCallback(
    async (relPath: string) => {
      if (!workspaceGateway) {
        return;
      }
      try {
        const doc = await workspaceGateway.createNote(relPath);
        failedNotesRef.current.delete(doc.relPath);
        loadedNotesRef.current[doc.relPath] = true;
        setLoadedNotes((prev) => ({ ...prev, [doc.relPath]: true }));
        setNoteBuffers((prev) => ({ ...prev, [doc.relPath]: doc.content }));
        await refreshWorkspaceFilesAndTodos();
        queueOpenUri(doc.relPath, doc.title);
        scheduleAutoSync();
      } catch (err: unknown) {
        setError(err instanceof Error ? err.message : `Failed to create ${relPath}`);
      }
    },
    [queueOpenUri, refreshWorkspaceFilesAndTodos, scheduleAutoSync, workspaceGateway],
  );

  const syncMutatedTodoSource = useCallback(
    async (sourcePath: string) => {
      if (
        workspaceGateway &&
        loadedNotesRef.current[sourcePath] &&
        pendingSavesRef.current[sourcePath] === undefined
      ) {
        const updatedDoc = await workspaceGateway.readNote(sourcePath);
        if (
          updatedDoc?.content !== undefined &&
          pendingSavesRef.current[sourcePath] === undefined
        ) {
          setNoteBuffers((prev) => ({ ...prev, [sourcePath]: updatedDoc.content }));
        }
      }
      if (sourcePath.startsWith("events/")) {
        setDailyNotesByDate({});
      }
      await refreshWorkspaceFilesAndTodos();
      scheduleAutoSync();
    },
    [refreshWorkspaceFilesAndTodos, scheduleAutoSync, workspaceGateway],
  );

  const handleToggleTodo = useCallback(
    async (todoId: string, completed: boolean) => {
      if (!workspaceGateway) {
        return;
      }
      const target = todos.find((t) => t.todoId === todoId);
      if (!target) {
        return;
      }
      try {
        await workspaceGateway.toggleTodo(
          target.sourcePath,
          target.lineNumber,
          target.lineFingerprint,
          completed,
        );
        await syncMutatedTodoSource(target.sourcePath);
      } catch (err: unknown) {
        console.error("[App] Failed to toggle todo:", err);
        throw err;
      }
    },
    [syncMutatedTodoSource, todos, workspaceGateway],
  );

  const handleUpdateTodoProperties = useCallback(
    async (
      todoId: string,
      patch: { priority?: string; category?: string; due?: string },
    ) => {
      if (!workspaceGateway?.updateTodoProperties) {
        throw new Error("Update todo properties is unavailable");
      }
      const target = todos.find((t) => t.todoId === todoId);
      if (!target) {
        return;
      }
      const setProps: Record<string, string> = {};
      const removeKeys: string[] = [];
      for (const [key, val] of [
        ["priority", patch.priority],
        ["category", patch.category],
        ["due", patch.due],
      ] as const) {
        if (val === undefined) continue;
        const trimmed = val.trim();
        if (trimmed) {
          setProps[key] = trimmed;
        } else {
          removeKeys.push(key);
        }
      }
      await workspaceGateway.updateTodoProperties(
        target.sourcePath,
        target.lineNumber,
        target.lineFingerprint,
        setProps,
        removeKeys,
      );
      await syncMutatedTodoSource(target.sourcePath);
    },
    [syncMutatedTodoSource, todos, workspaceGateway],
  );

  const handleCreateStandaloneTodo = useCallback(
    async (input: { text: string; category?: string; priority?: string; due?: string }) => {
      if (!workspaceGateway?.createStandaloneTodo) {
        throw new Error("Create standalone todo is unavailable");
      }
      const created = await workspaceGateway.createStandaloneTodo(
        input.text,
        input.category ?? "",
        input.priority ?? "",
        input.due ?? "",
      );
      await syncMutatedTodoSource(created.sourcePath || "todos.md");
    },
    [syncMutatedTodoSource, workspaceGateway],
  );

  const handleOpenExternalUrl = useCallback(
    (url: string) => {
      if (gateway.openExternalUrl) {
        void Promise.resolve(gateway.openExternalUrl(url)).catch((err: unknown) => {
          setError(err instanceof Error ? err.message : "Failed to open external link");
        });
      } else if (typeof window !== "undefined") {
        window.open(url, "_blank", "noopener,noreferrer");
      }
    },
    [gateway],
  );

  const handleOpenAssetInExternalApp = useCallback(
    (relPath: string) => {
      if (!workspaceGateway?.openAssetInExternalApp) {
        setError("Open in external app is not available in this environment.");
        return;
      }
      void workspaceGateway.openAssetInExternalApp(relPath).catch((err: unknown) => {
        const msg =
          err instanceof Error
            ? err.message
            : typeof err === "string" && err.trim()
              ? err
              : "Failed to open file in external app";
        setError(msg);
      });
    },
    [workspaceGateway],
  );

  const effectiveCodeBlockRegistry = useMemo(() => {
    if (!workspaceGateway) return codeBlockRegistry;
    const base = codeBlockRegistry ?? createDefaultCodeBlockRegistry();
    const reg = new CodeBlockRegistry((props) => {
      const Renderer = base.resolveRenderer(props.language);
      return <Renderer {...props} />;
    });
    for (const lang of base.getRegisteredLanguages()) {
      reg.registerCodeBlockRenderer(lang, base.resolveRenderer(lang));
    }
    const queryProvider: QueryDataProvider = {
      executeQuery: async (code, language) => {
        if (!workspaceGateway.executeQueryBlock) {
          throw new Error("Live query provider is not connected.");
        }
        const res = await workspaceGateway.executeQueryBlock(code, language);
        return {
          spec: res.spec,
          todos: (res.todos ?? []).map(mapBackendTodoToItem),
          notes: res.notes ?? [],
        };
      },
      toggleTodo: (todoId, completed) => handleToggleTodo(todoId, completed),
      openUri: (uri, title) => queueOpenUri(uri, title),
      subscribeRefresh: (listener) => {
        queryRefreshListenersRef.current.add(listener);
        return () => {
          queryRefreshListenersRef.current.delete(listener);
        };
      },
    };
    const QueryRenderer = (props: CodeBlockRendererProps) => (
      <QueryBlock {...props} provider={queryProvider} />
    );
    reg.registerCodeBlockRenderer("query", QueryRenderer);
    reg.registerCodeBlockRenderer("tasks", QueryRenderer);
    return reg;
  }, [codeBlockRegistry, handleToggleTodo, queueOpenUri, workspaceGateway]);

  const handleCreateNewEvent = useCallback(async () => {
    if (!workspaceGateway) {
      return;
    }
    try {
      const ev =
        eventTimeRounding > 0 && workspaceGateway.createEvent
          ? await workspaceGateway.createEvent(
              "New Event",
              roundDateToMinutes(new Date(), eventTimeRounding).toISOString(),
              [],
              "",
            )
          : await workspaceGateway.quickCapture("New Event", []);
      const dateKey = ev.occurredAt.slice(0, 10);
      setDailyNotesByDate((prev) => {
        const copy = { ...prev };
        delete copy[dateKey];
        return copy;
      });
      await refreshWorkspaceFilesAndTodos();
      newlyCreatedEventsRef.current[ev.relPath] = ev.rawMarkdown;
      queueOpenUri(ev.relPath, formatTabTitle(ev.relPath));
      scheduleAutoSync();
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : "Failed to create event");
    }
  }, [eventTimeRounding, queueOpenUri, refreshWorkspaceFilesAndTodos, scheduleAutoSync, workspaceGateway]);

  const handleDeleteFile = useCallback(
    async (relPath: string) => {
      if (!workspaceGateway?.deleteFile) {
        return;
      }
      try {
        await workspaceGateway.deleteFile(relPath);
        setNoteBuffers((prev) => {
          const copy = { ...prev };
          delete copy[relPath];
          return copy;
        });
        if (relPath.startsWith("events/")) {
          setDailyNotesByDate({});
        }
        const remainingPaths = openTabUris.filter(
          (p) =>
            p !== relPath &&
            !p.startsWith("daily://") &&
            !p.startsWith("todos://") &&
            pendingSavesRef.current[p] === undefined,
        );
        void refreshWorkspaceFilesAndTodos();
        scheduleAutoSync();
        void Promise.all(
          remainingPaths.map(async (p) => {
            try {
              const doc = await workspaceGateway.readNote(p);
              if (doc?.content !== undefined && pendingSavesRef.current[p] === undefined) {
                setNoteBuffers((prev) => ({ ...prev, [p]: doc.content }));
              }
            } catch (err: unknown) {
              console.error(`[App] Failed to refresh open note ${p} after delete:`, err);
            }
          }),
        );
      } catch (err: unknown) {
        setError(err instanceof Error ? err.message : "Failed to delete file");
      }
    },
    [openTabUris, refreshWorkspaceFilesAndTodos, workspaceGateway],
  );

  useEffect(() => {
    if (!workspaceGateway?.subscribeNoteSaved) {
      return;
    }
    const activeMindId = workspace?.activeMind?.mindId;
    return workspaceGateway.subscribeNoteSaved((ev) => {
      if (ev.mindId && activeMindId && ev.mindId !== activeMindId) {
        return;
      }
      if (
        pendingSavesRef.current[ev.relPath] !== undefined ||
        inFlightSavesRef.current[ev.relPath] !== undefined ||
        saveTimersRef.current[ev.relPath] !== undefined
      ) {
        return;
      }
      if (noteBuffersRef.current[ev.relPath] === ev.content) {
        return;
      }
      if (ev.relPath.startsWith("events/")) {
        delete eventCardCacheRef.current[ev.relPath];
      }
      setLoadedNotes((prev) => ({ ...prev, [ev.relPath]: true }));
      setNoteBuffers((prev) => ({ ...prev, [ev.relPath]: ev.content }));
      void refreshBacklinksAndHistory(ev.relPath);
      void refreshWorkspaceFilesAndTodos();
    });
  }, [
    refreshBacklinksAndHistory,
    refreshWorkspaceFilesAndTodos,
    setLoadedNotes,
    setNoteBuffers,
    workspace?.activeMind?.mindId,
    workspaceGateway,
  ]);

  useEffect(() => {
    if (!workspaceGateway?.subscribeFilesChanged) {
      return;
    }
    const activeMindId = workspace?.activeMind?.mindId;
    return workspaceGateway.subscribeFilesChanged((ev) => {
      if (ev?.mindId && activeMindId && ev.mindId !== activeMindId) {
        return;
      }
      void refreshWorkspaceFilesAndTodos();
    });
  }, [refreshWorkspaceFilesAndTodos, workspace?.activeMind?.mindId, workspaceGateway]);

  useEffect(() => {
    if (!workspaceGateway?.subscribeRefactorMoved) {
      return;
    }
    return workspaceGateway.subscribeRefactorMoved(({ oldPath, newPath }) => {
      movedAwayPathsRef.current.add(oldPath);
      movedAwayPathsRef.current.delete(newPath);
      if (saveTimersRef.current[oldPath]) {
        clearTimeout(saveTimersRef.current[oldPath]);
        delete saveTimersRef.current[oldPath];
      }
      if (pendingSavesRef.current[oldPath] !== undefined) {
        pendingSavesRef.current[newPath] = pendingSavesRef.current[oldPath];
        delete pendingSavesRef.current[oldPath];
      }
      setOpenTabUris((prev) => prev.map((u) => (u === oldPath ? newPath : u)));
      setNoteBuffers((prev) => {
        if (prev[oldPath] === undefined) return prev;
        const copy = { ...prev, [newPath]: prev[oldPath] };
        delete copy[oldPath];
        return copy;
      });
      setLoadedNotes((prev) => {
        if (!prev[oldPath]) return prev;
        const copy = { ...prev, [newPath]: true };
        delete copy[oldPath];
        return copy;
      });
      setDailyNotesByDate({});
      void refreshWorkspaceFilesAndTodos();
      scheduleQueryRefresh();
      const otherLoaded = Object.keys(loadedNotesRef.current).filter(
        (p) => p !== oldPath && p !== newPath && pendingSavesRef.current[p] === undefined,
      );
      void Promise.all(
        otherLoaded.map(async (notePath) => {
          try {
            const updatedDoc = await workspaceGateway?.readNote(notePath);
            if (
              updatedDoc?.content !== undefined &&
              pendingSavesRef.current[notePath] === undefined
            ) {
              setNoteBuffers((prev) => ({ ...prev, [notePath]: updatedDoc.content }));
            }
          } catch (err: unknown) {
            console.error(`Failed to reload background note ${notePath} after refactor:`, err);
          }
        }),
      );
    });
  }, [refreshWorkspaceFilesAndTodos, workspaceGateway]);

  const handleRenameFile = useCallback(
    async (oldPath: string, newPath: string) => {
      const mover = workspaceGateway?.moveFile ?? workspaceGateway?.renameNote;
      if (!mover) {
        return;
      }
      if (saveTimersRef.current[oldPath]) {
        clearTimeout(saveTimersRef.current[oldPath]);
        delete saveTimersRef.current[oldPath];
      }
      await mover(oldPath, newPath);
      movedAwayPathsRef.current.add(oldPath);
      movedAwayPathsRef.current.delete(newPath);
      if (pendingSavesRef.current[oldPath] !== undefined) {
        pendingSavesRef.current[newPath] = pendingSavesRef.current[oldPath];
        delete pendingSavesRef.current[oldPath];
      }
      setOpenTabUris((prev) => prev.map((u) => (u === oldPath ? newPath : u)));
      setNoteBuffers((prev) => {
        if (prev[oldPath] === undefined) return prev;
        const copy = { ...prev, [newPath]: prev[oldPath] };
        delete copy[oldPath];
        return copy;
      });
      setLoadedNotes((prev) => {
        if (!prev[oldPath]) return prev;
        const copy = { ...prev, [newPath]: true };
        delete copy[oldPath];
        return copy;
      });
      setDailyNotesByDate({});
      await refreshWorkspaceFilesAndTodos();
      const otherLoaded = Object.keys(loadedNotesRef.current).filter(
        (p) => p !== oldPath && p !== newPath && pendingSavesRef.current[p] === undefined,
      );
      await Promise.all(
        otherLoaded.map(async (notePath) => {
          try {
            const updatedDoc = await workspaceGateway?.readNote(notePath);
            if (
              updatedDoc?.content !== undefined &&
              pendingSavesRef.current[notePath] === undefined
            ) {
              setNoteBuffers((prev) => ({ ...prev, [notePath]: updatedDoc.content }));
            }
          } catch (err: unknown) {
            console.error(`Failed to reload background note ${notePath} after refactor:`, err);
          }
        }),
      );
    },
    [refreshWorkspaceFilesAndTodos, scheduleQueryRefresh, workspaceGateway],
  );

  const handleCreateFolder = useCallback(
    async (relDir: string) => {
      if (!workspaceGateway?.createFolder) {
        return;
      }
      await workspaceGateway.createFolder(relDir);
      await refreshWorkspaceFilesAndTodos();
    },
    [refreshWorkspaceFilesAndTodos, scheduleQueryRefresh, workspaceGateway],
  );

  const handleDeleteFolder = useCallback(
    async (relDir: string) => {
      if (!workspaceGateway?.deleteFolder) {
        return;
      }
      await workspaceGateway.deleteFolder(relDir);
      const prefix = `${relDir.replace(/\/+$/, "")}/`;
      setOpenTabUris((prev) => prev.filter((u) => !u.startsWith(prefix)));
      setNoteBuffers((prev) => {
        const next = { ...prev };
        for (const key of Object.keys(next)) {
          if (key.startsWith(prefix)) delete next[key];
        }
        return next;
      });
      setLoadedNotes((prev) => {
        const next = { ...prev };
        for (const key of Object.keys(next)) {
          if (key.startsWith(prefix)) delete next[key];
        }
        return next;
      });
      setDailyNotesByDate({});
      await refreshWorkspaceFilesAndTodos();
    },
    [refreshWorkspaceFilesAndTodos, scheduleQueryRefresh, workspaceGateway],
  );

  const handleMergeNotes = useCallback(
    async (sourcePath: string, targetPath: string) => {
      if (!workspaceGateway?.mergeNotes) {
        throw new Error("Merge notes is unavailable");
      }
      await workspaceGateway.mergeNotes(sourcePath, targetPath);
      await refreshWorkspaceFilesAndTodos();
    },
    [refreshWorkspaceFilesAndTodos, scheduleQueryRefresh, workspaceGateway],
  );

/** Prepends `!` to dropped `[[asset]]` links when a renderer exists for the file type. */
function formatDroppedAssetLink(rawLink: string): string {
  if (rawLink.startsWith("![[")) return rawLink;
  if (rawLink.startsWith("[[") && rawLink.endsWith("]]")) {
    const target = rawLink.slice(2, -2);
    if (detectDocumentKind(target) !== "unsupported") {
      return `!${rawLink}`;
    }
  }
  return rawLink;
}

function resolveAssetTargetPath(rawTarget: string, files: ExplorerItem[]) {
  const parsed = parseDocumentTarget(rawTarget);
  const kind = detectDocumentKind(parsed.relPath);
  if (kind === "unsupported") {
    return { relPath: parsed.relPath, kind, page: parsed.page, width: parsed.width };
  }
  const exact = files.find((f) => !f.isDir && f.path === parsed.relPath);
  const suffix = exact ?? files.find((f) => !f.isDir && f.path.endsWith(`/${parsed.relPath}`));
  return {
    relPath: suffix?.path ?? parsed.relPath,
    kind,
    page: parsed.page,
    width: parsed.width,
  };
}

  const handleOpenWikiLink = useCallback(
    async (target: string) => {
      try {
        const asset = resolveAssetTargetPath(target, workspace?.files ?? []);
        if (asset.kind !== "unsupported") {
          queueOpenUri(asset.relPath, formatTabTitle(asset.relPath));
          return;
        }
        if (!workspaceGateway) {
          queueOpenUri(target, target);
          return;
        }
        const resolvedPath = workspaceGateway.resolveWikiLink
          ? await workspaceGateway.resolveWikiLink(target)
          : target.endsWith(".md")
            ? target
            : `${target}.md`;
        const existing = (workspace?.files ?? []).some((f) => f.path === resolvedPath);
        if (!existing && !resolvedPath.startsWith("events/")) {
          openedVirtualRef.current.add(resolvedPath);
          setVirtualNotes((prev) => (prev.includes(resolvedPath) ? prev : [...prev, resolvedPath]));
          queueOpenUri(resolvedPath, formatTabTitle(resolvedPath));
          return;
        }
        queueOpenUri(resolvedPath, formatTabTitle(resolvedPath));
      } catch (err: unknown) {
        setError(err instanceof Error ? err.message : "Failed to open link");
      }
    },
    [queueOpenUri, workspace?.files, workspaceGateway],
  );

  const availableWikiTargets = useMemo(() => {
    const seen = new Set<string>();
    const targets: Array<{ path: string; aliases?: string[] }> = [];
    for (const f of workspace?.files ?? []) {
      if (f.isDir || !f.path.endsWith(".md") || f.path.startsWith("events/")) continue;
      seen.add(f.path);
      targets.push({ path: f.path.replace(/\.md$/i, ""), aliases: f.aliases });
    }
    for (const vPath of virtualNotes) {
      if (seen.has(vPath) || !vPath.endsWith(".md") || vPath.startsWith("events/")) continue;
      seen.add(vPath);
      targets.push({ path: vPath.replace(/\.md$/i, "") });
    }
    return targets;
  }, [virtualNotes, workspace?.files]);

  const availableTodoCategories = useMemo(
    () =>
      Array.from(
        new Set(todos.map((t) => t.category?.trim()).filter((c): c is string => Boolean(c))),
      ).sort((a, b) => a.localeCompare(b)),
    [todos],
  );

  const hasHighPriorityTodos = useMemo(
    () => todos.some((t) => !t.completed && t.priority?.trim().toLowerCase() === "high"),
    [todos],
  );

  const workspaceLayoutGateway = useMemo(
    () =>
      workspaceGateway?.undockPaneToNewWindow ||
      workspaceGateway?.redockWindowToMain ||
      workspaceGateway?.mergeWindows ||
      workspaceGateway?.moveTabToWindow ||
      workspaceGateway?.listOpenWindows ||
      workspaceGateway?.saveWorkspaceSession ||
      workspaceGateway?.subscribeRefactorMoved ||
      workspaceGateway?.subscribeWindowRedocked ||
      workspaceGateway?.subscribeWindowsChanged
        ? {
            undockPaneToNewWindow: async (params: {
              sourceWindowId: string;
              sourcePaneId: string;
              tabs: WorkspaceTab[];
            }) => {
              if (!workspaceGateway.undockPaneToNewWindow) {
                throw new Error("Undock window service is unavailable");
              }
              return workspaceGateway.undockPaneToNewWindow({
                sourceWindowId: params.sourceWindowId,
                sourcePaneId: params.sourcePaneId,
                tabIds: params.tabs.map((t) => t.tabId),
              });
            },
            redockWindowToMain: async (undockedWindowId: string) => {
              if (!workspaceGateway.redockWindowToMain) {
                throw new Error("Redock window service is unavailable");
              }
              return workspaceGateway.redockWindowToMain(undockedWindowId);
            },
            mergeWindows: workspaceGateway.mergeWindows
              ? (sourceWindowId: string, targetWindowId: string) =>
                  workspaceGateway.mergeWindows!(sourceWindowId, targetWindowId)
              : undefined,
            moveTabToWindow: workspaceGateway.moveTabToWindow
              ? (
                  sourceWindowId: string,
                  sourcePaneId: string,
                  tabId: string,
                  targetWindowId: string,
                ) =>
                  workspaceGateway.moveTabToWindow!(
                    sourceWindowId,
                    sourcePaneId,
                    tabId,
                    targetWindowId,
                  )
              : undefined,
            listOpenWindows: workspaceGateway.listOpenWindows,
            saveWorkspaceSession: workspaceGateway.saveWorkspaceSession,
            subscribeRefactorMoved: workspaceGateway.subscribeRefactorMoved,
            subscribeWindowRedocked: workspaceGateway.subscribeWindowRedocked,
            subscribeWindowsChanged: workspaceGateway.subscribeWindowsChanged,
          }
        : undefined,
    [workspaceGateway],
  );

  const handleImportClipboardAsset = useCallback(
    async (file: File) => {
      if (!workspaceGateway?.importAsset) {
        throw new Error("Asset import is unavailable");
      }
      const buffer = await readFileAsArrayBuffer(file);
      const base64 = arrayBufferToBase64(buffer);
      const imported = await workspaceGateway.importAsset(file.name || "attachment", base64);
      void refreshWorkspaceFilesAndTodos();
      return {
        assetPath: imported.relPath,
        mode: detectDocumentKind(imported.relPath) !== "unsupported" ? ("embed" as const) : ("link" as const),
      };
    },
    [refreshWorkspaceFilesAndTodos, scheduleQueryRefresh, workspaceGateway],
  );

  const handleClipboardError = useCallback((err: unknown) => {
    setError(err instanceof Error ? err.message : String(err));
  }, []);

  const handleRescheduleEvent = useCallback(
    async (eventPath: string, newIso: string) => {
      if (!workspaceGateway?.rescheduleEvent) return;
      const res = await workspaceGateway.rescheduleEvent(eventPath, newIso);
      setDailyNotesByDate({});
      await refreshWorkspaceFilesAndTodos();
      if (res.newPath && res.newPath !== eventPath) {
        movedAwayPathsRef.current.add(eventPath);
        movedAwayPathsRef.current.delete(res.newPath);
        setNoteBuffers((prev) => {
          const next = { ...prev };
          if (next[eventPath] !== undefined) {
            next[res.newPath] = next[eventPath];
            delete next[eventPath];
          }
          return next;
        });
        setLoadedNotes((prev) => ({ ...prev, [res.newPath]: true }));
        queueRenameTab(eventPath, res.newPath);
      }
    },
    [queueRenameTab, refreshWorkspaceFilesAndTodos, workspaceGateway],
  );

  const renderInlineEmbed = useCallback(
    (embed: { kind: string; target: string; title?: string; width?: number }) => {
      if (embed.kind === "internal-asset") {
        const asset = resolveAssetTargetPath(embed.target, workspace?.files ?? []);
        if (asset.kind !== "unsupported") {
          const mount = document.createElement("div") as HTMLDivElement & { __bdCleanup?: () => void };
          mount.style.margin = "4px 0";
          const root = createRoot(mount);
          root.render(
            <DocumentViewport
              relPath={asset.relPath}
              mode="embed"
              deps={viewerDeps}
              width={embed.width ?? asset.width}
              page={asset.page}
              onOpenInNewTab={(p) => queueOpenUri(p, formatTabTitle(p))}
              onOpenInExternalApp={handleOpenAssetInExternalApp}
              onViewerStateChange={() => undefined}
            />,
          );
          mount.__bdCleanup = () => queueMicrotask(() => root.unmount());
          return mount;
        }
      }

      const box = document.createElement("div");
      box.style.cssText =
        "border-left: 3px solid var(--bd-link-color, #61afef); background: var(--bd-bg-elevated, #1e2127); border: 1px solid var(--bd-border, #282c34); padding: 8px 12px; border-radius: 4px; margin: 4px 0; white-space: pre-wrap; font-size: 13px;";

      const header = document.createElement("button");
      header.type = "button";
      header.replaceChildren(
        createThemeIconElement("fileNote", 12),
        document.createTextNode(` ${embed.title || embed.target}`),
      );
      header.style.cssText =
        "background: transparent; border: none; color: var(--bd-link-color, #61afef); font-weight: 600; cursor: pointer; padding: 0 0 4px 0; font-size: 12px; display: block;";
      header.onclick = () => void handleOpenWikiLink(embed.target);

      const body = document.createElement("div");
      body.style.cssText = "color: var(--bd-text, #dcdfe4);";
      body.textContent = "Loading...";

      box.appendChild(header);
      box.appendChild(body);

      if (embed.kind === "internal-asset" && workspaceGateway) {
        const load = async () => {
          try {
            const resolved = workspaceGateway.resolveWikiLink
              ? await workspaceGateway.resolveWikiLink(embed.target)
              : embed.target.endsWith(".md")
                ? embed.target
                : `${embed.target}.md`;
            const doc = await workspaceGateway.readNote(resolved);
            const stripped = doc.content.replace(/^---\r?\n[\s\S]*?\r?\n---(?:\r?\n)*/, "").trim();
            body.textContent = stripped || "(Empty note)";
          } catch {
            body.textContent = `(Unresolved embed: ${embed.target})`;
          }
        };
        void load();
      } else {
        body.textContent = embed.target;
      }
      return box;
    },
    [handleOpenAssetInExternalApp, handleOpenWikiLink, queueOpenUri, viewerDeps, workspace?.files, workspaceGateway],
  );

  const handleStartRecording = useCallback(
    async (eventPath: string) => {
      if (!workspaceGateway?.startRecording) return;
      try {
        const st = await workspaceGateway.startRecording(eventPath);
        setLastTranscript(null);
        setRecorderStatus({
          recording: st.active,
          elapsedSeconds: 0,
          audioPath: st.assetPath,
          eventPath: st.eventPath,
        });
      } catch (err) {
        const msg = formatUserError(err, "Failed to start recording");
        throw new Error(msg, { cause: err });
      }
    },
    [workspaceGateway],
  );

  const handleStopRecording = useCallback(async () => {
    if (!workspaceGateway?.stopRecording) return;
    setSilencePrompt(null);
    const elapsedBeforeStop = recorderStatus.elapsedSeconds;
    setRecorderStatus({ recording: false, paused: false, elapsedSeconds: 0 });
    try {
      const res = await workspaceGateway.stopRecording();
      const backendDurationSec =
        typeof res.duration === "number" && res.duration > 0
          ? res.duration >= 1_000_000
            ? Math.round(res.duration / 1_000_000_000)
            : Math.round(res.duration)
          : elapsedBeforeStop;
      setLastRecordingResult({
        audioPath: res.assetPath,
        eventPath: res.eventPath ?? "",
        durationSeconds: backendDurationSec,
      });
      if (res.eventPath && workspaceGateway.readNote) {
        try {
          const updated = await workspaceGateway.readNote(res.eventPath);
          setNoteBuffers((prev) => ({ ...prev, [res.eventPath!]: updated.content }));
        } catch {
          // Ignore if event file was closed or moved.
        }
      }
      await refreshWorkspaceFilesAndTodos();
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Failed to stop recording";
      setError(msg);
    }
  }, [recorderStatus.elapsedSeconds, refreshWorkspaceFilesAndTodos, setNoteBuffers, workspaceGateway]);

  const handlePauseRecording = useCallback(async () => {
    if (!workspaceGateway?.pauseRecording) return;
    try {
      const st = await workspaceGateway.pauseRecording();
      setSilencePrompt(null);
      setRecorderStatus((prev) => ({
        ...prev,
        recording: st.active,
        paused: st.paused ?? true,
      }));
    } catch (err) {
      const msg = formatUserError(err, "Failed to pause recording");
      throw new Error(msg, { cause: err });
    }
  }, [workspaceGateway]);

  const handleResumeRecording = useCallback(async () => {
    if (!workspaceGateway?.resumeRecording) return;
    try {
      const st = await workspaceGateway.resumeRecording();
      setRecorderStatus((prev) => ({
        ...prev,
        recording: st.active,
        paused: st.paused ?? false,
      }));
    } catch (err) {
      const msg = formatUserError(err, "Failed to resume recording");
      throw new Error(msg, { cause: err });
    }
  }, [workspaceGateway]);

  const handleLoadAudioUrl = useCallback(
    async (audioPath: string): Promise<string> => {
      const cleanPath = audioPath.trim().replace(/^\/+/, "");
      if (!cleanPath) {
        throw new Error("Audio path is missing.");
      }
      const ext = (cleanPath.split(".").pop() ?? "flac").toLowerCase();
      const mimeMap: Record<string, string> = {
        flac: "audio/flac",
        wav: "audio/wav",
        mp3: "audio/mpeg",
        ogg: "audio/ogg",
        opus: "audio/ogg",
        m4a: "audio/mp4",
        aac: "audio/aac",
        webm: "audio/webm",
      };
      const mime = mimeMap[ext] ?? "audio/flac";

      if (typeof fetch === "function") {
        try {
          const res = await fetch(`/__mind_audio__?path=${encodeURIComponent(cleanPath)}`);
          if (res.ok && res.headers.get("content-type")?.startsWith("audio/")) {
            const buf = await res.arrayBuffer();
            return URL.createObjectURL(new Blob([buf], { type: mime }));
          }
        } catch {
          // Fall through to readAssetBase64 fallback.
        }
      }

      if (!workspaceGateway?.readAssetBase64) {
        throw new Error("Audio playback is unavailable.");
      }
      const b64 = await workspaceGateway.readAssetBase64(cleanPath);
      return URL.createObjectURL(new Blob([base64ToArrayBuffer(b64)], { type: mime }));
    },
    [workspaceGateway],
  );

  const handleExportAudio = useCallback(
    async (audioPath: string, format: string) => {
      if (!workspaceGateway?.exportAudio || !gateway.saveFile) return;
      const base = audioPath.split("/").pop() ?? "recording";
      const stem = base.replace(/\.[^.]+$/, "");
      const ext = format.toLowerCase();
      const destPath = await gateway.saveFile(
        `Export Audio as ${ext.toUpperCase()}`,
        `${stem}.${ext}`,
        "",
        `${ext.toUpperCase()} Audio`,
        `*.${ext}`,
      );
      if (!destPath) return;
      await workspaceGateway.exportAudio(audioPath, destPath, ext);
    },
    [gateway, workspaceGateway],
  );

  const handleTranscribeRecording = useCallback(
    async (audioPath: string, eventPath: string) => {
      if (!workspaceGateway?.transcribeRecording) return;
      try {
        const tr = await workspaceGateway.transcribeRecording(audioPath, eventPath);
        setLastTranscript({ text: tr.text, provider: tr.provider });
        if (eventPath && workspaceGateway.readNote) {
          try {
            const updated = await workspaceGateway.readNote(eventPath);
            setNoteBuffers((prev) => ({ ...prev, [eventPath]: updated.content }));
          } catch {
            // Ignore if event file was closed or moved.
          }
        }
        await refreshWorkspaceFilesAndTodos();
      } catch (err) {
        const msg = err instanceof Error ? err.message : "Failed to transcribe recording";
        setError(msg);
      }
    },
    [refreshWorkspaceFilesAndTodos, setNoteBuffers, workspaceGateway],
  );

  const handleSummarizeTranscript = useCallback(
    async (transcriptText: string, eventPath: string) => {
      if (!workspaceGateway?.aiSummarize) return;
      const res = await workspaceGateway.aiSummarize(transcriptText, true);
      const rawSummary =
        res.summary ?? (res as unknown as { Summary?: string }).Summary ?? "";
      const summary = rawSummary.trim();
      if (!summary) {
        throw new Error("AI summarize returned an empty summary");
      }
      const current =
        noteBuffersRef.current[eventPath] ??
        noteBuffers[eventPath] ??
        (workspaceGateway.readNote ? (await workspaceGateway.readNote(eventPath)).content : "");
      let nextMarkdown = workspaceGateway.upsertEventSummary
        ? await workspaceGateway.upsertEventSummary(current, summary)
        : upsertEventSummary(current, summary);
      const latestAfterAwait = noteBuffersRef.current[eventPath];
      if (
        workspaceGateway.upsertEventSummary &&
        typeof latestAfterAwait === "string" &&
        latestAfterAwait !== current
      ) {
        nextMarkdown = await workspaceGateway.upsertEventSummary(latestAfterAwait, summary);
      }
      if (nextMarkdown !== (latestAfterAwait ?? current)) {
        handleNoteChange(eventPath, nextMarkdown);
      }
    },
    [handleNoteChange, noteBuffers, workspaceGateway],
  );

  const handleDeleteEventRecording = useCallback(
    async (audioPath: string, eventPath: string) => {
      if (!workspaceGateway?.deleteEventRecording) return;
      try {
        await workspaceGateway.deleteEventRecording(audioPath, eventPath);
        if (eventPath && workspaceGateway.readNote) {
          try {
            const updated = await workspaceGateway.readNote(eventPath);
            setNoteBuffers((prev) => ({ ...prev, [eventPath]: updated.content }));
          } catch {
            // Ignore if event file was closed or moved.
          }
        }
        await refreshWorkspaceFilesAndTodos();
      } catch (err) {
        const msg = err instanceof Error ? err.message : "Failed to delete recording";
        setError(msg);
      }
    },
    [refreshWorkspaceFilesAndTodos, setNoteBuffers, workspaceGateway],
  );

  const renderTabContent = useCallback(
    (
      tab: WorkspaceTab,
      helpers?: {
        openUri: (uri: string, title?: string) => void;
        initialCursor?: { line: number; column: number };
        onCursorChange?: (cursor: { line: number; column: number }) => void;
      },
    ) => {
      const openUri = helpers?.openUri ?? queueOpenUri;
      if (tab.uri.startsWith("daily://")) {
        const rawDate = tab.uri.slice("daily://".length);
        const date = /^\d{4}-\d{2}-\d{2}$/.test(rawDate)
          ? rawDate
          : new Date().toISOString().slice(0, 10);
        const liveDailyEvents = (dailyNotesByDate[date] ?? []).map((ev) => {
          const liveContent = noteBuffers[ev.path];
          if (typeof liveContent !== "string") {
            return ev;
          }
          const fm = parseFrontmatter(liveContent);
          const category = fm.entries.find((e) => e.key.toLowerCase() === "category")?.value;
          const withoutFrontmatter = liveContent.replace(/^---\r?\n[\s\S]*?\r?\n---(?:\r?\n)?/, "");
          const titleMatch = /^#\s+(.+)$/m.exec(withoutFrontmatter);
          const body = withoutFrontmatter.replace(/^#\s+.+(?:\r?\n)?/, "").trim();
          return {
            ...ev,
            title: titleMatch?.[1]?.trim() || ev.title,
            category: category ?? ev.category,
            body,
          };
        });
  return (
          <MarkdownPreviewProvider
            value={{
              onOpenOrCreateWikiLink: (target) => void handleOpenWikiLink(target),
              onOpenExternalUrl: handleOpenExternalUrl,
              renderEmbedWidget: workspaceGateway ? renderInlineEmbed : undefined,
              themeMode: effectiveTheme,
              timeFormat: preferences.timeFormat,
              codeBlockRegistry: effectiveCodeBlockRegistry,
              availableWikiTargets,
              availableTodoCategories,
            }}
          >
            <DailyNoteView
              date={date}
              events={liveDailyEvents}
              sortOrder={preferences.dailyNoteSortOrder}
              onNavigateDate={(nextDate) => openUri(`daily://${nextDate}`, nextDate)}
              onOpenEvent={(eventPath) => openUri(eventPath, eventPath.split("/").pop())}
              onToggleTodo={handleToggleTodo}
              onPrint={() =>
                setPrintTarget({
                  kind: "daily",
                  date,
                  events: liveDailyEvents,
                  sortOrder: preferences.dailyNoteSortOrder,
                })
              }
            />
          </MarkdownPreviewProvider>
        );
      }
      if (tab.uri === "todos://board" || tab.uri === "todos://") {
        const mindLabel = workspace?.activeMind?.name ?? "Work Mind";
  return (
          <TodoBoardView
            title={`${mindLabel} Todos`}
            todos={todos.map(mapBackendTodoToItem)}
            availableCategories={availableTodoCategories}
            onToggleTodo={handleToggleTodo}
            onUpdateTodo={workspaceGateway?.updateTodoProperties ? handleUpdateTodoProperties : undefined}
            onCreateTodo={workspaceGateway?.createStandaloneTodo ? handleCreateStandaloneTodo : undefined}
            onOpenSource={(sourcePath) => openUri(sourcePath, sourcePath.split("/").pop())}
            resolvePropertyRenderer={(key) => pluginRegistry?.getTodoPropertyRenderer(key)}
          />
        );
      }
      const kind = detectDocumentKind(tab.uri);
      if (kind !== "unsupported") {
  return (
          <DocumentViewport
            relPath={tab.uri}
            mode="tab"
            deps={viewerDeps}
            onOpenInNewTab={() => undefined}
            onOpenInExternalApp={handleOpenAssetInExternalApp}
            onViewerStateChange={() => undefined}
          />
        );
      }
      if (loadedNotes[tab.uri] === false) {
        return (
          <div
            style={{
              padding: "16px",
              display: "flex",
              flexDirection: "column",
              gap: "10px",
              alignItems: "flex-start",
            }}
          >
            <span style={{ color: "var(--bd-text-muted, #abb2bf)", fontSize: "13px" }}>
              Could not load <strong>{tab.uri}</strong>. The file may have been moved or deleted.
            </span>
            <button
              type="button"
              className="bd-btn bd-btn-primary"
              onClick={() => {
                failedNotesRef.current.delete(tab.uri);
                ensureNoteLoaded(tab.uri);
              }}
            >
              Retry
            </button>
          </div>
        );
      }
      if (loadedNotes[tab.uri] !== true && noteBuffers[tab.uri] === undefined) {
        return (
          <div
            data-testid="note-loading-indicator"
            style={{
              padding: "16px",
              color: "var(--bd-text-muted, #abb2bf)",
              fontSize: "13px",
            }}
          >
            Loading {tab.title}...
          </div>
        );
      }
      const value = noteBuffers[tab.uri] ?? `# ${tab.title}\n`;
      const isEventTab = tab.uri.startsWith("events/");
      const eventFm = isEventTab ? parseFrontmatter(value) : null;
      const eventCategory = eventFm?.entries.find((e) => e.key.toLowerCase() === "category")?.value;
      return (
        <MarkdownLiveEditor
          key={tab.tabId}
          value={value}
          initialScrollTop={tabScrollTopRef.current[tab.tabId] ?? tab.scrollTop ?? 0}
          onScrollChange={(top) => {
            tabScrollTopRef.current[tab.tabId] = top;
          }}
          initialCursor={helpers?.initialCursor ?? tab.cursor}
          onCursorChange={helpers?.onCursorChange}
          showLineNumbers={showLineNumbers}
          timeFormat={preferences.timeFormat}
          noteEventsSortOrder={preferences.noteEventsSortOrder}
          onOpenProperties={() => setEditingPropertiesUri(tab.uri)}
          onPrint={(linkedEvents) => {
            if (isEventTab) {
              const createdAt =
                eventFm?.entries.find((e) => e.key.toLowerCase() === "created_at")?.value ?? "";
              setPrintTarget({
                kind: "event",
                path: tab.uri,
                title: formatTabTitle(tab.uri, preferences.timeFormat),
                markdown: value,
                createdAt,
                category: eventCategory,
              });
            } else {
              setPrintTarget({
                kind: "note",
                path: tab.uri,
                title: formatTabTitle(tab.uri, preferences.timeFormat),
                markdown: value,
                linkedEvents,
                sortOrder: preferences.noteEventsSortOrder,
              });
            }
          }}
          isEvent={isEventTab}
          recordingState={
            isEventTab
              ? recorderStatus.recording
                ? recorderStatus.eventPath === tab.uri
                  ? "this-event"
                  : "other-event"
                : "idle"
              : undefined
          }
          recordingPaused={
            isEventTab && recorderStatus.recording && recorderStatus.eventPath === tab.uri
              ? Boolean(recorderStatus.paused)
              : false
          }
          recordingElapsedSeconds={
            isEventTab && recorderStatus.recording && recorderStatus.eventPath === tab.uri
              ? recorderStatus.elapsedSeconds
              : 0
          }
          onToggleRecording={
            isEventTab && workspaceGateway?.startRecording && workspaceGateway?.stopRecording
              ? async () => {
                  if (recorderStatus.recording && recorderStatus.eventPath === tab.uri) {
                    await handleStopRecording();
                  } else if (!recorderStatus.recording) {
                    await handleStartRecording(tab.uri);
                  }
                }
              : undefined
          }
          onTogglePauseRecording={
            isEventTab && workspaceGateway?.pauseRecording && workspaceGateway?.resumeRecording
              ? async () => {
                  if (recorderStatus.recording && recorderStatus.eventPath === tab.uri) {
                    if (recorderStatus.paused) {
                      await handleResumeRecording();
                    } else {
                      await handlePauseRecording();
                    }
                  }
                }
              : undefined
          }
          onTranscribeRecording={
            isEventTab && workspaceGateway?.transcribeRecording
              ? (audioPath) => handleTranscribeRecording(audioPath, tab.uri)
              : undefined
          }
          onDeleteRecording={
            isEventTab && workspaceGateway?.deleteEventRecording
              ? (audioPath) => handleDeleteEventRecording(audioPath, tab.uri)
              : undefined
          }
          audioExportFormats={audioExportFormats}
          onLoadRecordingUrl={workspaceGateway?.readAssetBase64 ? handleLoadAudioUrl : undefined}
          onExportRecording={
            isEventTab && workspaceGateway?.exportAudio && gateway.saveFile
              ? handleExportAudio
              : undefined
          }
          onSummarizeTranscript={
            isEventTab && workspaceGateway?.aiSummarize
              ? (transcriptText) => handleSummarizeTranscript(transcriptText, tab.uri)
              : undefined
          }
          onRenameTranscriptSpeaker={
            isEventTab
              ? (oldName, newName) => {
                  const applyRename = async () => {
                    try {
                      let nextMarkdown = workspaceGateway?.renameTranscriptSpeaker
                        ? await workspaceGateway.renameTranscriptSpeaker(value, oldName, newName)
                        : renameTranscriptSpeaker(value, oldName, newName);
                      const latestAfterAwait = noteBuffersRef.current[tab.uri];
                      if (
                        workspaceGateway?.renameTranscriptSpeaker &&
                        typeof latestAfterAwait === "string" &&
                        latestAfterAwait !== value
                      ) {
                        nextMarkdown = await workspaceGateway.renameTranscriptSpeaker(
                          latestAfterAwait,
                          oldName,
                          newName,
                        );
                      }
                      if (nextMarkdown !== (latestAfterAwait ?? value)) {
                        handleNoteChange(tab.uri, nextMarkdown);
                      }
                    } catch (err: unknown) {
                      console.error(`Failed to rename transcript speaker for ${tab.uri}:`, err);
                      setError(
                        err instanceof Error
                          ? err.message
                          : `Failed to rename transcript speaker for ${tab.uri}`,
                      );
                    }
                  };
                  void applyRename();
                }
              : undefined
          }
          eventCategory={eventCategory}
          onChangeEventCategory={
            isEventTab && eventFm
              ? (nextCategory) => {
                  const applyCategory = async () => {
                    try {
                      const buildEntries = (md: string) => {
                        const baseEntries = (
                          md === value ? eventFm.entries : parseFrontmatter(md).entries
                        ).filter((e) => e.key.toLowerCase() !== "category");
                        const createdIdx = baseEntries.findIndex(
                          (e) => e.key.toLowerCase() === "created_at",
                        );
                        const catEntry = { key: "category", value: nextCategory };
                        if (createdIdx >= 0) {
                          baseEntries.splice(createdIdx + 1, 0, catEntry);
                        } else {
                          baseEntries.push(catEntry);
                        }
                        return baseEntries;
                      };
                      let nextMarkdown = workspaceGateway?.applyFrontmatter
                        ? await workspaceGateway.applyFrontmatter(value, buildEntries(value))
                        : applyFrontmatter(value, buildEntries(value));
                      const latestAfterAwait = noteBuffersRef.current[tab.uri];
                      if (
                        workspaceGateway?.applyFrontmatter &&
                        typeof latestAfterAwait === "string" &&
                        latestAfterAwait !== value
                      ) {
                        nextMarkdown = await workspaceGateway.applyFrontmatter(
                          latestAfterAwait,
                          buildEntries(latestAfterAwait),
                        );
                      }
                      delete eventCardCacheRef.current[tab.uri];
                      handleNoteChange(tab.uri, nextMarkdown);
                      if (workspaceGateway?.saveNote) {
                        await workspaceGateway.saveNote(tab.uri, nextMarkdown);
                        setDailyNotesByDate({});
                        await refreshWorkspaceFilesAndTodos();
                      }
                    } catch (err: unknown) {
                      console.error(`Failed to save event category for ${tab.uri}:`, err);
                      setError(err instanceof Error ? err.message : `Failed to save ${tab.uri}`);
                    }
                  };
                  void applyCategory();
                }
              : undefined
          }
          themeMode={effectiveTheme}
          availableWikiTargets={availableWikiTargets}
          availableTodoCategories={availableTodoCategories}
          codeBlockRegistry={effectiveCodeBlockRegistry}
          slashCommands={pluginSlashCommands}
          renderEmbedWidget={workspaceGateway ? renderInlineEmbed : undefined}
          onImportClipboardAsset={workspaceGateway?.importAsset ? handleImportClipboardAsset : undefined}
          nativeFileDropEnabled={Boolean(workspaceGateway?.subscribeFilesDropped)}
          onClipboardError={handleClipboardError}
          onChange={(next) => handleNoteChange(tab.uri, next)}
          onOpenOrCreateWikiLink={(target) => void handleOpenWikiLink(target)}
          onOpenExternalUrl={handleOpenExternalUrl}
          loadEventCard={workspaceGateway ? loadEventCard : undefined}
          onToggleEventTodo={handleToggleTodo}
        />
      );
    },
    [
      availableTodoCategories,
      availableWikiTargets,
      dailyNotesByDate,
      effectiveCodeBlockRegistry,
      ensureNoteLoaded,
      handleClipboardError,
      handleImportClipboardAsset,
      handleNoteChange,
      handleOpenExternalUrl,
      handleOpenWikiLink,
      handleStartRecording,
      handleStopRecording,
      handleToggleTodo,
      handleUpdateTodoProperties,
      handleCreateStandaloneTodo,
      handleTranscribeRecording,
      handleDeleteEventRecording,
      loadEventCard,
      loadedNotes,
      noteBuffers,
      effectiveTheme,
      preferences.dailyNoteSortOrder,
      preferences.noteEventsSortOrder,
      preferences.timeFormat,
      pluginRegistry,
      pluginSlashCommands,
      queueOpenUri,
      audioExportFormats,
      handleExportAudio,
      handleLoadAudioUrl,
      handlePauseRecording,
      handleResumeRecording,
      recorderStatus.elapsedSeconds,
      recorderStatus.eventPath,
      recorderStatus.paused,
      recorderStatus.recording,
      renderInlineEmbed,
      showLineNumbers,
      todos,
      viewerDeps,
      workspace?.activeMind?.name,
      workspaceGateway,
    ],
  );

  if (workspaceGateway && !workspaceLoaded) {
    return (
      <div
        role="status"
        aria-label="Loading Mind"
        style={{
          display: "flex",
          alignItems: "center",
          justifyContent: "center",
          height: "100vh",
          width: "100vw",
          background: "var(--bd-bg-app, #181a1f)",
          color: "var(--bd-text, #dcdfe4)",
        }}
      >
        <div
          style={{
            background: "var(--bd-bg-elevated, #21252b)",
            border: "1px solid var(--bd-border, #282c34)",
            borderRadius: "8px",
            padding: "20px 28px",
            fontSize: "15px",
            fontWeight: 600,
          }}
        >
          Loading Mind...
        </div>
      </div>
    );
  }

  if (workspaceGateway && workspaceLoaded && !workspace?.activeMind) {
  return (
      <div
        style={{
          display: "flex",
          alignItems: "center",
          justifyContent: "center",
          height: "100vh",
          width: "100vw",
          background: "var(--bd-bg-app, #181a1f)",
          color: "var(--bd-text, #dcdfe4)",
        }}
      >
        <form
          onSubmit={handleCreateMind}
          style={{
            background: "var(--bd-bg-elevated, #21252b)",
            border: "1px solid var(--bd-border, #282c34)",
            borderRadius: "8px",
            padding: "24px",
            width: "360px",
            display: "flex",
            flexDirection: "column",
            gap: "12px",
          }}
        >
          <h1 style={{ margin: 0, fontSize: "18px", color: "var(--bd-pill-text, #e5c07b)" }}>
            Create your first Mind
          </h1>
          <p style={{ margin: 0, fontSize: "13px", color: "var(--bd-text-muted, #9da5b4)" }}>
            A Mind is an isolated local workspace for your notes, events, and todos.
          </p>
          <label htmlFor="mind-name-input" style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
            Mind Name
          </label>
          <input
            id="mind-name-input"
            type="text"
            value={newMindName}
            onChange={(e) => setNewMindName(e.target.value)}
            style={{
              background: "var(--bd-bg-app, #181a1f)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "4px",
              padding: "8px 10px",
              fontSize: "14px",
            }}
          />
          {(workspace?.mindsDir || firstRunMindsDir) && (
            <>
              <label htmlFor="first-run-minds-dir" style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
                Minds Folder
              </label>
              <div style={{ display: "flex", gap: "6px", alignItems: "center" }}>
                <input
                  id="first-run-minds-dir"
                  type="text"
                  value={firstRunMindsDir || workspace?.mindsDir || ""}
                  onChange={(e) => setFirstRunMindsDir(e.target.value)}
                  style={{
                    flex: 1,
                    minWidth: 0,
                    background: "var(--bd-bg-app, #181a1f)",
                    color: "var(--bd-text, #dcdfe4)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    borderRadius: "4px",
                    padding: "8px 10px",
                    fontSize: "13px",
                  }}
                />
                {gateway.selectDirectory && (
                  <button
                    type="button"
                    onClick={() => {
                      void gateway.selectDirectory?.("Select Minds Folder").then((picked) => {
                        if (picked && picked.trim() !== "") {
                          setFirstRunMindsDir(picked.trim());
                        }
                      });
                    }}
                    style={{
                      background: "var(--bd-bg-control, #2c313c)",
                      color: "var(--bd-text, #dcdfe4)",
                      border: "1px solid var(--bd-border-strong, #3e4451)",
                      borderRadius: "4px",
                      padding: "8px 10px",
                      cursor: "pointer",
                      fontSize: "12px",
                      flexShrink: 0,
                    }}
                  >
                    Browse...
                  </button>
                )}
              </div>
            </>
          )}
          {workspace?.mindsDirMissing && (
            <div
              role="alert"
              style={{
                padding: "10px 12px",
                borderRadius: "6px",
                background: "var(--bd-warning-bg, #2c251d)",
                border: "1px solid var(--bd-warning-border, #5c4729)",
                color: "var(--bd-warning-text, #e5c07b)",
                fontSize: "12px",
                display: "flex",
                flexDirection: "column",
                gap: "8px",
              }}
            >
              <div>
                Minds folder not found at <strong>{workspace.mindsDir}</strong>. If you moved it, locate the folder to restore your Minds.
              </div>
              {gateway.selectDirectory && workspaceGateway.locateMindsDir && (
                <button
                  type="button"
                  onClick={() => {
                    void gateway.selectDirectory?.("Locate Minds Folder")
                      .then((picked) => {
                        if (!picked || !workspaceGateway.locateMindsDir) return;
                        return workspaceGateway
                          .locateMindsDir(picked)
                          .then((next) => activateMindState(next));
                      })
                      .catch((err: unknown) => {
                        setError(err instanceof Error ? err.message : "Failed to locate Minds folder");
                      });
                  }}
                  style={{
                    alignSelf: "flex-start",
                    background: "var(--bd-btn-primary-bg, #61afef)",
                    color: "var(--bd-btn-primary-text, #181a1f)",
                    border: "none",
                    borderRadius: "4px",
                    padding: "5px 10px",
                    fontWeight: 600,
                    cursor: "pointer",
                    fontSize: "12px",
                  }}
                >
                  Locate Folder...
                </button>
              )}
            </div>
          )}
          {backgroundActivity && (
        <div
          role="status"
          aria-live="polite"
          data-testid="background-activity-popup"
          style={{
            position: "fixed",
            right: "16px",
            bottom: "36px",
            zIndex: 950,
            background: "var(--bd-bg-surface, #282c34)",
            border: "1px solid var(--bd-border-strong, #3e4451)",
            borderRadius: "8px",
            padding: "10px 14px",
            color: "var(--bd-text, #dcdfe4)",
            boxShadow: "0 8px 24px rgba(0, 0, 0, 0.35)",
            display: "flex",
            alignItems: "center",
            gap: "8px",
            fontSize: "var(--bd-font-size-system, 13px)",
            maxWidth: "380px",
          }}
        >
          <span
            aria-hidden="true"
            style={{
              width: "8px",
              height: "8px",
              borderRadius: "50%",
              background: "var(--bd-link-color, #61afef)",
              flexShrink: 0,
            }}
          />
          <span>{backgroundActivity}</span>
        </div>
      )}
      {silencePrompt?.active && (
        <div
          role="alertdialog"
          aria-label="Recording silence check"
          style={{
            position: "fixed",
            right: "16px",
            bottom: "36px",
            zIndex: 970,
            background: "var(--bd-warning-bg, #2c251d)",
            border: "1px solid var(--bd-warning-border, #5c4729)",
            borderRadius: "8px",
            padding: "12px 14px",
            color: "var(--bd-text, #dcdfe4)",
            fontSize: "12px",
            display: "flex",
            flexDirection: "column",
            gap: "8px",
            maxWidth: "340px",
            boxShadow: "0 8px 24px rgba(0, 0, 0, 0.4)",
          }}
        >
          <div style={{ fontWeight: 600 }}>
            No audio detected for {silencePrompt.silenceMinutes} min — stopping in{" "}
            {silencePrompt.remainingSeconds}s
          </div>
          <div style={{ display: "flex", gap: "8px", justifyContent: "flex-end" }}>
            <button
              type="button"
              onClick={() => {
                setSilencePrompt(null);
                void workspaceGateway?.keepRecording?.().catch(() => {});
              }}
              style={{
                background: "var(--bd-btn-primary-bg, #61afef)",
                color: "var(--bd-btn-primary-text, #181a1f)",
                border: "none",
                borderRadius: "4px",
                padding: "5px 10px",
                fontWeight: 600,
                cursor: "pointer",
                fontSize: "12px",
              }}
            >
              Keep Recording
            </button>
            <button
              type="button"
              onClick={() => {
                setSilencePrompt(null);
                void handleStopRecording();
              }}
              style={{
                background: "var(--bd-bg-control, #2c313c)",
                color: "var(--bd-text, #dcdfe4)",
                border: "1px solid var(--bd-border-strong, #3e4451)",
                borderRadius: "4px",
                padding: "5px 10px",
                cursor: "pointer",
                fontSize: "12px",
              }}
            >
              Stop Now
            </button>
          </div>
        </div>
      )}
      {recorderAutoStopNotice && (
        <div
          role="status"
          aria-live="polite"
          style={{
            position: "fixed",
            right: "16px",
            bottom: silencePrompt?.active ? "132px" : "36px",
            zIndex: 965,
            background: "var(--bd-bg-elevated, #21252b)",
            border: "1px solid var(--bd-border-strong, #3e4451)",
            borderRadius: "8px",
            padding: "10px 12px",
            color: "var(--bd-text, #dcdfe4)",
            fontSize: "12px",
            display: "flex",
            alignItems: "center",
            gap: "10px",
            maxWidth: "360px",
            boxShadow: "0 8px 24px rgba(0, 0, 0, 0.35)",
          }}
        >
          <span>{recorderAutoStopNotice}</span>
          <button
            type="button"
            aria-label="Dismiss recording notice"
            onClick={() => setRecorderAutoStopNotice(null)}
            style={{
              background: "transparent",
              border: "none",
              color: "var(--bd-text-muted, #9da5b4)",
              cursor: "pointer",
              fontSize: "12px",
              padding: "2px 4px",
            }}
          >
            Dismiss
          </button>
        </div>
      )}
      {startupWarnings.length > 0 && (
        <div
          role="status"
          aria-live="polite"
          data-testid="startup-warnings-banner"
          style={{
            position: "fixed",
            right: "16px",
            bottom: backgroundActivity ? "92px" : "36px",
            zIndex: 960,
            background: "var(--bd-warning-bg, #2c251d)",
            border: "1px solid var(--bd-warning-border, #5c4729)",
            borderRadius: "8px",
            padding: "12px 14px",
            color: "var(--bd-warning-text, #e5c07b)",
            boxShadow: "0 8px 24px rgba(0, 0, 0, 0.35)",
            display: "flex",
            flexDirection: "column",
            gap: "8px",
            fontSize: "var(--bd-font-size-system, 13px)",
            maxWidth: "440px",
          }}
        >
          <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: "12px" }}>
            <strong>Startup Check Warnings ({startupWarnings.length})</strong>
            <button
              type="button"
              onClick={() => setStartupWarnings([])}
              style={{
                background: "transparent",
                color: "var(--bd-warning-text, #e5c07b)",
                border: "1px solid var(--bd-warning-border, #5c4729)",
                borderRadius: "4px",
                padding: "2px 8px",
                cursor: "pointer",
                fontSize: "12px",
              }}
            >
              Dismiss
            </button>
          </div>
          <ul style={{ margin: 0, paddingLeft: "18px", display: "flex", flexDirection: "column", gap: "6px" }}>
            {startupWarnings.map((w, idx) => (
              <li key={`${w.code}:${w.path ?? idx}`} style={{ lineHeight: 1.4 }}>
                <div>
                  <strong>{w.title}:</strong> {w.message}
                </div>
                {w.path && (
                  <div style={{ fontSize: "11px", opacity: 0.85, wordBreak: "break-all" }}>{w.path}</div>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
      {error && (
            <div
              role="alert"
              style={{
                display: "flex",
                alignItems: "center",
                justifyContent: "space-between",
                gap: "8px",
                color: "var(--bd-danger-text, #e06c75)",
                fontSize: "12px",
              }}
            >
              <span>{formatUserError(error)}</span>
              <button
                type="button"
                aria-label="Dismiss error"
                onClick={() => setError(null)}
                style={{
                  background: "transparent",
                  border: "none",
                  color: "inherit",
                  cursor: "pointer",
                  fontSize: "14px",
                  lineHeight: 1,
                }}
              >
                ×
              </button>
            </div>
          )}
          <button
            type="submit"
            disabled={creatingMind}
            style={{
              background: "var(--bd-link-color, #61afef)",
              color: "var(--bd-btn-primary-text, #181a1f)",
              border: "none",
              borderRadius: "4px",
              padding: "8px 12px",
              fontWeight: 600,
              cursor: "pointer",
            }}
          >
            {creatingMind ? "Creating..." : "Create Mind"}
          </button>
        </form>
      </div>
    );
  }

  const activeMindName = workspace?.activeMind?.name ?? "Work Mind";
  const activeMindPath = workspace?.activeMind?.rootDir ?? "~/BrainDumpMinds/Work";
  const openTodoCount = todos.filter((t) => !t.completed).length;

  const renderPluginsSection =
    workspaceGateway?.listPlugins &&
    workspaceGateway?.setPluginEnabled &&
    workspaceGateway?.grantPluginCapabilities &&
    workspaceGateway?.invokePlugin
      ? () => (
          <PluginsPanel
            plugins={mindPlugins}
            onToggleEnabled={async (pluginId, enabled) => {
              await workspaceGateway.setPluginEnabled!(pluginId, enabled);
              await refreshMindPlugins();
            }}
            onGrantCapabilities={async (pluginId, capabilities) => {
              await workspaceGateway.grantPluginCapabilities!(pluginId, capabilities);
              await refreshMindPlugins();
            }}
            onInvokePlugin={(pluginId, fnName, payload) =>
              workspaceGateway.invokePlugin!(pluginId, fnName, payload)
            }
          />
        )
      : undefined;

  return (
    <>
      <WorkspaceLayout
        key={workspace?.activeMind?.mindId ?? "default"}
        windowId={windowId}
        isDetachedWindow={isDetachedWindow}
        mindName={activeMindName}
        onOpenMindManager={
          workspaceGateway
            ? () => {
                setNewMindName("");
                setMindManagerOpen(true);
              }
            : undefined
        }
        mindPath={activeMindPath}
        files={workspace?.files ?? []}
        virtualNotes={virtualNotes}
        initialPanes={activeInitialPanes}
        initialLayout={activeInitialLayout}
        initialToolPanel={activeInitialToolPanel}
        backlinksByUri={backlinksByUri}
        historyByUri={historyByUri}
        onRestoreHistorySnapshot={(uri, snapshotId) => {
          void handleRestoreHistorySnapshot(uri, snapshotId);
        }}
        requestOpenUri={requestOpenUri}
        requestRenameTab={requestRenameTab}
        onOpenTabsChange={setOpenTabUris}
        onTabClosed={(uri) => {
          const initialMarkdown = newlyCreatedEventsRef.current[uri];
          if (initialMarkdown !== undefined) {
            delete newlyCreatedEventsRef.current[uri];
            const currentMarkdown = noteBuffersRef.current[uri];
            if (currentMarkdown === undefined || currentMarkdown === initialMarkdown) {
              void handleDeleteFile(uri);
            }
          }
        }}
        gateway={workspaceLayoutGateway}
        onCreateNote={workspaceGateway ? handleCreateNote : undefined}
        onCreateFolder={workspaceGateway?.createFolder ? handleCreateFolder : undefined}
        onDeleteFolder={workspaceGateway?.deleteFolder ? handleDeleteFolder : undefined}
        onRenameFile={workspaceGateway?.moveFile || workspaceGateway?.renameNote ? handleRenameFile : undefined}
        onRescheduleEvent={workspaceGateway?.rescheduleEvent ? handleRescheduleEvent : undefined}
        onDeleteFile={workspaceGateway?.deleteFile ? handleDeleteFile : undefined}
        onMergeFile={workspaceGateway?.mergeNotes ? handleMergeNotes : undefined}
        onOpenLink={workspaceGateway ? handleOpenWikiLink : undefined}
        onOpenQuickCapture={workspaceGateway ? handleCreateNewEvent : undefined}
        onSearch={
          workspaceGateway
            ? async (q) => {
                try {
                  return await workspaceGateway.searchNotes(q);
                } catch (err: unknown) {
                  setError(err instanceof Error ? err.message : "Search failed");
                  return [];
                }
              }
            : undefined
        }
        showLineNumbers={showLineNumbers}
        timeFormat={preferences.timeFormat}
        onToggleLineNumbers={handleToggleLineNumbers}
        onOpenPreferences={() => {
          setPreferencesInitialGroup("global-general");
          setPreferencesOpen(true);
        }}
        onOpenTrash={workspaceGateway?.listTrash ? () => void handleOpenTrash() : undefined}
        onOpenMindHealth={workspaceGateway?.runMindHealthChecks ? () => void handleOpenMindHealth() : undefined}
        onRefreshCalendar={workspaceGateway ? () => void refreshWorkspaceFilesAndTodos() : undefined}
        onOpenMigrationWizard={
          workspaceGateway?.previewObsidianMigration && workspaceGateway?.executeObsidianMigration
            ? () => setMigrationOpen(true)
            : undefined
        }
        onOpenSyncSettings={
          workspaceGateway?.saveSyncSettings
            ? async () => {
                if (workspaceGateway.getSyncSettings) {
                  try {
                    const current = await workspaceGateway.getSyncSettings();
                    setSyncSettings(current);
                  } catch (err: unknown) {
                    setError(err instanceof Error ? err.message : "Failed to load sync settings");
                  }
                }
                setPreferencesInitialGroup("sync");
                setPreferencesOpen(true);
              }
            : undefined
        }
        hasHighPriorityTodos={hasHighPriorityTodos}
        renderTodosPanel={(todoFilterState, onChangeTodoFilterState) => (
          <TodoBoardView
            todos={todos.map(mapBackendTodoToItem)}
            availableCategories={availableTodoCategories}
            initialGroupBy={(todoFilterState.groupBy as TodoGroupBy) || "category"}
            initialFilter={(todoFilterState.filterMode as TodoStatusFilter) || "open"}
            initialSearch={todoFilterState.searchQuery || ""}
            onViewChange={(view) =>
              onChangeTodoFilterState({
                ...todoFilterState,
                groupBy: view.groupBy,
                filterMode: view.filter,
                searchQuery: view.search,
              })
            }
            onToggleTodo={handleToggleTodo}
            onUpdateTodo={workspaceGateway?.updateTodoProperties ? handleUpdateTodoProperties : undefined}
            onCreateTodo={workspaceGateway?.createStandaloneTodo ? handleCreateStandaloneTodo : undefined}
            onOpenSource={(sourcePath) => queueOpenUri(sourcePath, formatTabTitle(sourcePath))}
          />
        )}
        renderRecorderPanel={
          workspaceGateway?.startRecording && workspaceGateway?.stopRecording
            ? () => (
                <RecorderPanel
                  status={recorderStatus}
                  lastResult={lastRecordingResult}
                  transcript={lastTranscript}
                  exportFormats={audioExportFormats}
                  onStart={handleStartRecording}
                  onStop={handleStopRecording}
                  onPause={workspaceGateway.pauseRecording ? handlePauseRecording : undefined}
                  onResume={workspaceGateway.resumeRecording ? handleResumeRecording : undefined}
                  onExportAudio={
                    workspaceGateway.exportAudio && gateway.saveFile ? handleExportAudio : undefined
                  }
                  onLoadAudioUrl={workspaceGateway.readAssetBase64 ? handleLoadAudioUrl : undefined}
                  onTranscribe={
                    workspaceGateway.transcribeRecording
                      ? handleTranscribeRecording
                      : undefined
                  }
                />
              )
            : undefined
        }
        renderAIPanel={
          workspaceGateway?.aiRewrite &&
          workspaceGateway?.aiSummarize &&
          workspaceGateway?.aiResearch
            ? () => {
                const activeUri =
                  (activeNoteUri && openTabUris.includes(activeNoteUri) ? activeNoteUri : undefined) ??
                  openTabUris.find((u) => !u.includes("://"));
                const activeText = activeUri ? noteBuffers[activeUri] ?? "" : "";
  return (
                  <AIAssistantPanel
                    selectedText={activeText}
                    activeNotePath={activeUri}
                    onRewrite={(text, instruction) =>
                      workspaceGateway.aiRewrite!(text, instruction)
                    }
                    onApplyRewrite={
                      activeUri
                        ? (rewritten) => handleNoteChange(activeUri, rewritten)
                        : undefined
                    }
                    onSummarize={(text, extractTodos) =>
                      workspaceGateway.aiSummarize!(text, extractTodos)
                    }
                    onResearch={async (prompt, targetPath): Promise<ResearchResult> => {
                      const res = await workspaceGateway.aiResearch!(prompt, targetPath, []);
                      await refreshWorkspaceFilesAndTodos();
                      return { notePath: res.targetNotePath, content: res.content };
                    }}
                    onOpenNote={(notePath) => queueOpenUri(notePath, formatTabTitle(notePath))}
                  />
                );
              }
            : undefined
        }
        renderPluginsPanel={renderPluginsSection}
        pluginRailPanels={pluginRailPanels}
        renderTabContent={renderTabContent}
        statusBar={{
          saveState: health !== null && !health.ready ? "saving" : saveState,
          onPluginError: (itemId, err) =>
            setError(`Plugin "${itemId}" failed: ${formatUserError(err)}`),
          walActive: true,
          appVersion: health?.version,
          signedUpdateReady,
          signedUpdateStatus: signedUpdateProgress,
          semanticIndexState,
          semanticIndexProgress,
          onApplySignedUpdate: gateway.applySignedUpdate
            ? (version: string) => {
                setSignedUpdateReady(null);
                setSignedUpdateProgress({ state: "reloading", version });
                void gateway
                  .applySignedUpdate!()
                  .catch((err: unknown) => {
                    setSignedUpdateProgress(null);
                    setError(err instanceof Error ? err.message : "Failed to apply update");
                  });
              }
            : undefined,
          pluginItems: pluginStatusItems,
          recordingTimer: recorderStatus.recording
            ? formatDuration(recorderStatus.elapsedSeconds)
            : null,
          syncStatus,
          onOpenConflictModal:
            syncConflicts.length > 0 ? () => setConflictModalOpen(true) : undefined,
          onTriggerSync: workspaceGateway?.triggerSync
            ? () => {
                void runSyncPass();
              }
            : undefined,
          openTodoCount,
          assetTrashSummary: "Assets: Clean",
        }}
      />
      <FrontmatterModal
        isOpen={editingPropertiesUri !== null}
        title={
          editingPropertiesUri
            ? formatTabTitle(editingPropertiesUri, preferences.timeFormat)
            : ""
        }
        markdown={editingPropertiesUri ? (noteBuffers[editingPropertiesUri] ?? "") : ""}
        onSave={(nextMarkdown) => {
          if (editingPropertiesUri) {
            const targetUri = editingPropertiesUri;
            handleNoteChange(targetUri, nextMarkdown);
            if (workspaceGateway?.saveNote) {
              void workspaceGateway
                .saveNote(targetUri, nextMarkdown)
                .then(() => {
                  if (targetUri.startsWith("events/")) {
                    setDailyNotesByDate({});
                  }
                  return refreshWorkspaceFilesAndTodos();
                })
                .catch((err: unknown) => {
                  console.error(`Failed to save frontmatter for ${targetUri}:`, err);
                  setError(err instanceof Error ? err.message : `Failed to save ${targetUri}`);
                });
            }
          }
        }}
        onClose={() => setEditingPropertiesUri(null)}
      />

      <MarkdownPreviewProvider
        value={{
          onOpenOrCreateWikiLink: (target) => void handleOpenWikiLink(target),
          onOpenExternalUrl: handleOpenExternalUrl,
          renderEmbedWidget: workspaceGateway ? renderInlineEmbed : undefined,
          themeMode: "light",
          timeFormat: preferences.timeFormat,
          codeBlockRegistry: effectiveCodeBlockRegistry,
          availableWikiTargets,
          availableTodoCategories,
        }}
      >
        <PrintDocumentModal
          open={printTarget !== null}
          target={printTarget}
          onClose={() => setPrintTarget(null)}
          onExportPDF={gateway?.exportPDF}
          lastExportDir={lastPdfExportDir}
          onChangeLastExportDir={(dir) => {
            setLastPdfExportDir(dir);
            if (workspaceGateway?.saveLastPDFExportDir) {
              void workspaceGateway.saveLastPDFExportDir(dir).catch((err: unknown) => {
                console.error("[App] Failed to persist PDF export dir:", err);
              });
            }
          }}
        />
      </MarkdownPreviewProvider>

      {backgroundActivity && (
        <div
          role="status"
          aria-live="polite"
          data-testid="background-activity-popup"
          style={{
            position: "fixed",
            right: "16px",
            bottom: "36px",
            zIndex: 950,
            background: "var(--bd-bg-surface, #282c34)",
            border: "1px solid var(--bd-border-strong, #3e4451)",
            borderRadius: "8px",
            padding: "10px 14px",
            color: "var(--bd-text, #dcdfe4)",
            boxShadow: "0 8px 24px rgba(0, 0, 0, 0.35)",
            display: "flex",
            alignItems: "center",
            gap: "8px",
            fontSize: "var(--bd-font-size-system, 13px)",
            maxWidth: "380px",
          }}
        >
          <span
            aria-hidden="true"
            style={{
              width: "8px",
              height: "8px",
              borderRadius: "50%",
              background: "var(--bd-link-color, #61afef)",
              flexShrink: 0,
            }}
          />
          <span>{backgroundActivity}</span>
        </div>
      )}
      {silencePrompt?.active && (
        <div
          role="alertdialog"
          aria-label="Recording silence check"
          style={{
            position: "fixed",
            right: "16px",
            bottom: "36px",
            zIndex: 970,
            background: "var(--bd-warning-bg, #2c251d)",
            border: "1px solid var(--bd-warning-border, #5c4729)",
            borderRadius: "8px",
            padding: "12px 14px",
            color: "var(--bd-text, #dcdfe4)",
            fontSize: "12px",
            display: "flex",
            flexDirection: "column",
            gap: "8px",
            maxWidth: "340px",
            boxShadow: "0 8px 24px rgba(0, 0, 0, 0.4)",
          }}
        >
          <div style={{ fontWeight: 600 }}>
            No audio detected for {silencePrompt.silenceMinutes} min — stopping in{" "}
            {silencePrompt.remainingSeconds}s
          </div>
          <div style={{ display: "flex", gap: "8px", justifyContent: "flex-end" }}>
            <button
              type="button"
              onClick={() => {
                setSilencePrompt(null);
                void workspaceGateway?.keepRecording?.().catch(() => {});
              }}
              style={{
                background: "var(--bd-btn-primary-bg, #61afef)",
                color: "var(--bd-btn-primary-text, #181a1f)",
                border: "none",
                borderRadius: "4px",
                padding: "5px 10px",
                fontWeight: 600,
                cursor: "pointer",
                fontSize: "12px",
              }}
            >
              Keep Recording
            </button>
            <button
              type="button"
              onClick={() => {
                setSilencePrompt(null);
                void handleStopRecording();
              }}
              style={{
                background: "var(--bd-bg-control, #2c313c)",
                color: "var(--bd-text, #dcdfe4)",
                border: "1px solid var(--bd-border-strong, #3e4451)",
                borderRadius: "4px",
                padding: "5px 10px",
                cursor: "pointer",
                fontSize: "12px",
              }}
            >
              Stop Now
            </button>
          </div>
        </div>
      )}
      {recorderAutoStopNotice && (
        <div
          role="status"
          aria-live="polite"
          style={{
            position: "fixed",
            right: "16px",
            bottom: silencePrompt?.active ? "132px" : "36px",
            zIndex: 965,
            background: "var(--bd-bg-elevated, #21252b)",
            border: "1px solid var(--bd-border-strong, #3e4451)",
            borderRadius: "8px",
            padding: "10px 12px",
            color: "var(--bd-text, #dcdfe4)",
            fontSize: "12px",
            display: "flex",
            alignItems: "center",
            gap: "10px",
            maxWidth: "360px",
            boxShadow: "0 8px 24px rgba(0, 0, 0, 0.35)",
          }}
        >
          <span>{recorderAutoStopNotice}</span>
          <button
            type="button"
            aria-label="Dismiss recording notice"
            onClick={() => setRecorderAutoStopNotice(null)}
            style={{
              background: "transparent",
              border: "none",
              color: "var(--bd-text-muted, #9da5b4)",
              cursor: "pointer",
              fontSize: "12px",
              padding: "2px 4px",
            }}
          >
            Dismiss
          </button>
        </div>
      )}
      {startupWarnings.length > 0 && (
        <div
          role="status"
          aria-live="polite"
          data-testid="startup-warnings-banner"
          style={{
            position: "fixed",
            right: "16px",
            bottom: backgroundActivity ? "92px" : "36px",
            zIndex: 960,
            background: "var(--bd-warning-bg, #2c251d)",
            border: "1px solid var(--bd-warning-border, #5c4729)",
            borderRadius: "8px",
            padding: "12px 14px",
            color: "var(--bd-warning-text, #e5c07b)",
            boxShadow: "0 8px 24px rgba(0, 0, 0, 0.35)",
            display: "flex",
            flexDirection: "column",
            gap: "8px",
            fontSize: "var(--bd-font-size-system, 13px)",
            maxWidth: "440px",
          }}
        >
          <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: "12px" }}>
            <strong>Startup Check Warnings ({startupWarnings.length})</strong>
            <button
              type="button"
              onClick={() => setStartupWarnings([])}
              style={{
                background: "transparent",
                color: "var(--bd-warning-text, #e5c07b)",
                border: "1px solid var(--bd-warning-border, #5c4729)",
                borderRadius: "4px",
                padding: "2px 8px",
                cursor: "pointer",
                fontSize: "12px",
              }}
            >
              Dismiss
            </button>
          </div>
          <ul style={{ margin: 0, paddingLeft: "18px", display: "flex", flexDirection: "column", gap: "6px" }}>
            {startupWarnings.map((w, idx) => (
              <li key={`${w.code}:${w.path ?? idx}`} style={{ lineHeight: 1.4 }}>
                <div>
                  <strong>{w.title}:</strong> {w.message}
                </div>
                {w.path && (
                  <div style={{ fontSize: "11px", opacity: 0.85, wordBreak: "break-all" }}>{w.path}</div>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
      {error && (
        <div
          role="alertdialog"
          aria-modal="true"
          aria-label="Error"
          style={{
            position: "fixed",
            inset: 0,
            zIndex: 1200,
            background: "rgba(0, 0, 0, 0.45)",
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            padding: "16px",
          }}
        >
          <div
            style={{
              width: "100%",
              maxWidth: "380px",
              background: "var(--bd-bg-panel, #21252b)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-danger-border, #e06c75)",
              borderRadius: "8px",
              padding: "14px 16px",
              boxShadow: "0 10px 28px rgba(0, 0, 0, 0.45)",
              display: "flex",
              flexDirection: "column",
              gap: "12px",
              fontSize: "var(--bd-font-size-system, 13px)",
            }}
          >
            <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
              <strong style={{ color: "var(--bd-danger-text, #e06c75)" }}>Error</strong>
              <button
                type="button"
                aria-label="Dismiss error"
                onClick={() => setError(null)}
                style={{
                  background: "transparent",
                  border: "none",
                  color: "var(--bd-text-muted, #9da5b4)",
                  cursor: "pointer",
                  fontSize: "14px",
                }}
              >
                ×
              </button>
            </div>
            <div style={{ lineHeight: 1.45 }}>{formatUserError(error)}</div>
            <div style={{ display: "flex", justifyContent: "flex-end" }}>
              <button
                type="button"
                onClick={() => setError(null)}
                style={{
                  background: "var(--bd-bg-control, #2c313c)",
                  color: "var(--bd-text, #dcdfe4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "5px 12px",
                  cursor: "pointer",
                  fontSize: "inherit",
                }}
              >
                OK
              </button>
            </div>
          </div>
        </div>
      )}
      <PreferencesModal
        isOpen={preferencesOpen}
        initialGroup={preferencesInitialGroup}
        activeMindName={workspace?.activeMind?.name}
        preferences={preferences}
        onChangePreferences={handleChangePreferences}
        onBrowseExternalApp={
          gateway.selectFile
            ? (label) => gateway.selectFile!(`Select application for ${label}`)
            : undefined
        }
        onListInstalledApps={workspaceGateway?.listInstalledExternalApps}
        renderSyncPanel={
          workspaceGateway?.getSyncSettings && workspaceGateway?.saveSyncSettings
            ? () => (
                <SyncSettingsPanel
                  initialConfig={syncSettings}
                  defaultMindName={workspace?.activeMind?.name}
                  hasSavedPassphrase={Boolean(syncSettings.hasSavedPassphrase)}
                  onTestConnection={workspaceGateway.testSyncConnection}
                  onVerifySync={workspaceGateway.verifySyncIntegrity}
                  onDetectS3Region={workspaceGateway.detectS3BucketRegion}
                  onSaved={() => setPreferencesOpen(false)}
                  onSave={async (cfg, creds) => {
                    const nextStatus = await workspaceGateway.saveSyncSettings!(cfg, creds);
                    if (cfg.provider === "") {
                      setSyncSettings({
                        ...cfg,
                        hasSavedPassphrase: false,
                        maskedAccessKey: undefined,
                        maskedSecretKey: undefined,
                      });
                    } else if (workspaceGateway.getSyncSettings) {
                      try {
                        const refreshed = await workspaceGateway.getSyncSettings();
                        setSyncSettings(refreshed);
                      } catch {
                        setSyncSettings({ ...cfg, hasSavedPassphrase: cfg.e2eeEnabled });
                      }
                    } else {
                      setSyncSettings({ ...cfg, hasSavedPassphrase: cfg.e2eeEnabled });
                    }
                    setSyncStatus(mapBackendSyncStatus(nextStatus));
                    if (cfg.provider !== "") {
                      scheduleAutoSync();
                    }
                  }}
                />
              )
            : undefined
        }
        semanticStatus={semanticStatus}
        onInstallSemanticModel={
          workspaceGateway?.installSemanticModel ? handleInstallSemanticModel : undefined
        }
        onSelectSemanticModel={
          workspaceGateway?.selectSemanticModel ? handleSelectSemanticModel : undefined
        }
        onRemoveSemanticModel={
          workspaceGateway?.removeSemanticModel ? handleRemoveSemanticModel : undefined
        }
        onRebuildSemanticIndex={
          workspaceGateway?.rebuildSemanticIndex ? handleRebuildSemanticIndex : undefined
        }
        sttStatus={sttStatus}
        aiSettings={aiSettings}
        aiProfiles={aiProfiles}
        onSaveAIProfile={
          workspaceGateway?.saveAIProfile
            ? async (profile, apiKey) => {
                const saved = await workspaceGateway.saveAIProfile!(profile, apiKey);
                if (workspaceGateway.listAIProfiles) {
                  const refreshed = await workspaceGateway.listAIProfiles();
                  setAiProfiles(refreshed);
                }
                return saved;
              }
            : undefined
        }
        onDeleteAIProfile={
          workspaceGateway?.deleteAIProfile
            ? async (profileId) => {
                await workspaceGateway.deleteAIProfile!(profileId);
                if (workspaceGateway.listAIProfiles) {
                  const refreshed = await workspaceGateway.listAIProfiles();
                  setAiProfiles(refreshed);
                }
                if (workspaceGateway.getAISettings) {
                  const refreshedAi = await workspaceGateway.getAISettings();
                  setAiSettings(refreshedAi);
                }
              }
            : undefined
        }
        onSelectMindAIProfile={
          workspaceGateway?.selectMindAIProfile
            ? async (profileId) => {
                await workspaceGateway.selectMindAIProfile!(profileId);
                if (workspaceGateway.getAISettings) {
                  const refreshed = await workspaceGateway.getAISettings();
                  setAiSettings(refreshed);
                }
              }
            : undefined
        }
        onSaveAISettings={
          workspaceGateway?.saveAISettings
            ? async (nextCfg, apiKey) => {
                await workspaceGateway.saveAISettings!(nextCfg, apiKey);
                if (workspaceGateway.getAISettings) {
                  const refreshed = await workspaceGateway.getAISettings();
                  setAiSettings(refreshed);
                }
              }
            : undefined
        }
        onSaveSTTSettings={
          workspaceGateway?.saveSTTSettings
            ? async (sttProvider, apiKey, sttModel) => {
                const next = await workspaceGateway.saveSTTSettings!(sttProvider, apiKey, sttModel);
                setSttStatus(next);
              }
            : undefined
        }
        audioSettings={audioSettings}
        onSaveAudioSettings={
          workspaceGateway?.saveAudioSettings
            ? async (nextOpts) => {
                const next = await workspaceGateway.saveAudioSettings!(nextOpts);
                setAudioSettings(next);
              }
            : undefined
        }
        onInstallWhisperModel={
          workspaceGateway?.installWhisperModel
            ? async (modelId) => {
                const next = await workspaceGateway.installWhisperModel!(modelId);
                setSttStatus(next);
              }
            : undefined
        }
        onSelectWhisperModel={
          workspaceGateway?.selectWhisperModel
            ? async (modelId) => {
                const next = await workspaceGateway.selectWhisperModel!(modelId);
                setSttStatus(next);
              }
            : undefined
        }
        onRemoveWhisperModel={
          workspaceGateway?.removeWhisperModel
            ? async (modelId) => {
                const next = await workspaceGateway.removeWhisperModel!(modelId);
                setSttStatus(next);
              }
            : undefined
        }
        mindsDir={workspace?.mindsDir}
        hasExistingMinds={(workspace?.minds.length ?? 0) > 0}
        onBrowseMindsDir={
          gateway.selectDirectory
            ? () => gateway.selectDirectory!("Select Minds Folder")
            : undefined
        }
        onChangeMindsDir={
          workspaceGateway?.setMindsDir
            ? async (nextDir, moveExisting) => {
                const next = await workspaceGateway.setMindsDir!(nextDir, moveExisting);
                failedNotesRef.current.clear();
                if (next.activeMind?.mindId !== workspace?.activeMind?.mindId) {
                  await activateMindState(next);
                } else {
                  setWorkspace(next);
                  await refreshWorkspaceFilesAndTodos();
                }
              }
            : undefined
        }
        onClose={() => setPreferencesOpen(false)}
      />
      <TrashModal
        open={trashOpen}
        loading={trashLoading}
        items={trashItems}
        onRestore={(id) => void handleRestoreTrashItem(id)}
        onClose={() => setTrashOpen(false)}
      />
      <MindHealthModal
        open={mindHealthOpen}
        report={mindHealthReport}
        loading={mindHealthLoading}
        error={mindHealthError}
        onRefresh={() => void refreshMindHealth()}
        onApplyFix={handleApplyMindHealthFix}
        onOpenNote={(relPath) => {
          setMindHealthOpen(false);
          queueOpenUri(relPath, formatTabTitle(relPath));
        }}
        onClose={() => setMindHealthOpen(false)}
      />
      <MindManagerModal
        isOpen={mindManagerOpen}
        minds={workspace?.minds ?? []}
        activeMindId={workspace?.activeMind?.mindId}
        creatingMind={creatingMind}
        newMindName={newMindName}
        canRename={Boolean(workspaceGateway?.renameMind)}
        canDelete={Boolean(workspaceGateway?.deleteMind)}
        canImportObsidian={Boolean(
          workspaceGateway?.previewObsidianMigration && workspaceGateway?.executeObsidianMigration,
        )}
        onClose={() => setMindManagerOpen(false)}
        onSwitchMind={handleSwitchMind}
        onRenameMind={handleRenameMind}
        onDeleteMind={handleDeleteMind}
        onCreateMind={handleCreateMind}
        onChangeNewMindName={setNewMindName}
        onOpenImportObsidian={() => setMigrationOpen(true)}
      />
      {workspaceGateway?.previewObsidianMigration && workspaceGateway?.executeObsidianMigration ? (
        <MigrationWizardModal
          isOpen={migrationOpen}
          onClose={() => {
            setMigrationProgress(null);
            setMigrationOpen(false);
          }}
          onBrowseDirectory={
            gateway.selectDirectory
              ? () => gateway.selectDirectory!("Select Obsidian Vault Directory")
              : undefined
          }
          onPreview={workspaceGateway.previewObsidianMigration}
          onExecute={async (sourceDir, mindName, scratchDecisions) => {
            setMigrationProgress(null);
            return workspaceGateway.executeObsidianMigration!(
              sourceDir,
              mindName,
              scratchDecisions,
            );
          }}
          progress={migrationProgress}
          onOpenMind={async (targetMindName) => {
            let state = await workspaceGateway.getWorkspaceState();
            if (state.activeMind?.name !== targetMindName) {
              const target = state.minds.find((m) => m.name === targetMindName);
              if (target) {
                state = await workspaceGateway.switchMind(target.mindId);
              }
            }
            if (state.activeMind?.rootDir) {
              try {
                globalThis.localStorage?.removeItem(
                  `braindump.workspaceLayout.${windowId}.${state.activeMind.rootDir}`,
                );
                globalThis.localStorage?.removeItem(
                  `braindump.toolPanel.${windowId}.${state.activeMind.rootDir}`,
                );
              } catch {
                // ignore storage failures
              }
            }
            await activateMindState(state);
            setMigrationProgress(null);
            setMigrationOpen(false);
          }}
        />
      ) : null}
      {workspaceGateway?.resolveSyncConflicts ? (
        <ConflictResolutionModal
          isOpen={conflictModalOpen}
          conflicts={syncConflicts}
          onClose={() => setConflictModalOpen(false)}
          onResolve={async (resolutions, mergedContents) => {
            const res = mergedContents
              ? await workspaceGateway.resolveSyncConflicts!(resolutions, mergedContents)
              : await workspaceGateway.resolveSyncConflicts!(resolutions);
            const remaining = res.conflicts ?? [];
            setSyncConflicts(remaining);
            setSyncStatus(mapBackendSyncStatus(res.status));
            if (remaining.length === 0) {
              setConflictModalOpen(false);
              void refreshWorkspaceFilesAndTodos();
              const cleanOpenPaths = openTabUrisRef.current.filter(
                (p) =>
                  !p.startsWith("daily://") &&
                  !p.startsWith("todos://") &&
                  loadedNotesRef.current[p] &&
                  pendingSavesRef.current[p] === undefined &&
                  inFlightSavesRef.current[p] === undefined &&
                  saveTimersRef.current[p] === undefined,
              );
              void Promise.all(
                cleanOpenPaths.map(async (p) => {
                  const bufferBeforeRead = noteBuffersRef.current[p];
                  try {
                    const fresh = await workspaceGateway.readNote(p);
                    if (
                      pendingSavesRef.current[p] === undefined &&
                      inFlightSavesRef.current[p] === undefined &&
                      saveTimersRef.current[p] === undefined &&
                      noteBuffersRef.current[p] === bufferBeforeRead
                    ) {
                      setNoteBuffers((prev) => ({ ...prev, [p]: fresh.content }));
                    }
                  } catch {
                    // File may have been deleted on remote.
                  }
                }),
              );
            } else {
              await refreshWorkspaceFilesAndTodos();
              throw new Error(`${remaining.length} sync conflict(s) still remain.`);
            }
          }}
        />
      ) : null}
      {signedUpdateProgress?.state === "reloading" && (
        <div
          data-testid="update-reloading-overlay"
          role="dialog"
          aria-modal="true"
          aria-label="Updating Brain Dump"
          style={{
            position: "fixed",
            inset: 0,
            zIndex: 1300,
            background: "rgba(0, 0, 0, 0.72)",
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            padding: "20px",
          }}
        >
          <div
            style={{
              width: "min(420px, 92vw)",
              background: "var(--bd-bg-elevated, #21252b)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "8px",
              padding: "20px",
              display: "flex",
              flexDirection: "column",
              gap: "10px",
              fontSize: "var(--bd-font-size-system, 13px)",
            }}
          >
            <h3 style={{ margin: 0, fontSize: "1.1em", color: "var(--bd-text-strong, #ffffff)" }}>
              Reloading Brain Dump{signedUpdateProgress.version ? ` (v${signedUpdateProgress.version})` : ""}…
            </h3>
            <p style={{ margin: 0, lineHeight: 1.5, color: "var(--bd-text-muted, #9da5b4)" }}>
              The update has been downloaded and verified. Restarting now — first startup of a new
              release may take a moment while your system verifies the application.
            </p>
          </div>
        </div>
      )}
    </>
  );
}
