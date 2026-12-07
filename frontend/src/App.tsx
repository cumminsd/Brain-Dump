import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type FormEvent } from "react";
import { createRoot } from "react-dom/client";
import { MarkdownLiveEditor } from "./editor";
import {
  AIAssistantPanel,
  ConflictResolutionModal,
  DailyNoteView,
  FrontmatterModal,
  MigrationWizardModal,
  PreferencesModal,
  RecorderPanel,
  SyncSettingsPanel,
  TodoBoardView,
  useAutoSync,
  applyPreferencesToDocument,
  loadPreferences,
  resolveThemeMode,
  roundDateToMinutes,
  savePreferences,
  type ConflictResolutionChoice,
  type DailyEventEntry,
  type MigrationExecutionResult,
  type MigrationProgress,
  type SemanticSearchStatus,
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
import type { CodeBlockRegistry } from "./blocks/registry";
import { DocumentViewport, createViewerDeps, detectDocumentKind, parseDocumentTarget } from "./viewers";
import {
  WorkspaceLayout,
  type ExplorerItem,
  type LeftPanelSearchHit,
  type PaneTabState,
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
}

export interface NoteDocument {
  relPath: string;
  title: string;
  content: string;
  isEvent: boolean;
}

export interface DailyNoteCard {
  eventPath: string;
  eventId: string;
  title: string;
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
  listFiles(): Promise<ExplorerItem[]>;
  readNote(relPath: string): Promise<NoteDocument>;
  createNote(relPath: string): Promise<NoteDocument>;
  saveNote(relPath: string, content: string): Promise<void>;
  importAsset?: (filename: string, base64Data: string) => Promise<ImportedAssetResult>;
  readAssetBase64?: (relPath: string) => Promise<string>;
  renameNote?: (oldPath: string, newPath: string) => Promise<void>;
  moveFile?: (oldPath: string, newPath: string) => Promise<void>;
  createFolder?: (relDir: string) => Promise<void>;
  deleteFolder?: (relDir: string) => Promise<void>;
  deleteFile?: (relPath: string) => Promise<void>;
  subscribeRefactorMoved?: (handler: (event: { oldPath: string; newPath: string }) => void) => () => void;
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
  toggleTodo(
    relPath: string,
    lineNumber: number,
    lineFingerprint: string,
    checked: boolean,
  ): Promise<BackendTodo>;
  searchNotes(query: string): Promise<LeftPanelSearchHit[]>;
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
  subscribeSemanticIndexStatus?: (
    handler: (ev: {
      state: "disabled" | "indexing" | "indexed";
      modelId?: string;
      completed?: number;
      total?: number;
    }) => void,
  ) => () => void;
  subscribeSyncStatus?: (
    handler: (ev: { state: string; label: string; pendingCount?: number; errorMessage?: string }) => void,
  ) => () => void;
  startRecording?: (eventRelPath: string) => Promise<{ active: boolean; assetPath?: string; eventPath?: string }>;
  stopRecording?: () => Promise<{ assetPath: string; eventPath?: string; duration?: number }>;
  getRecordingStatus?: () => Promise<{ active: boolean; assetPath?: string; eventPath?: string; startedAt?: string }>;
  transcribeRecording?: (
    audioRelPath: string,
    eventRelPath: string,
  ) => Promise<{ text: string; provider: string }>;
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
  const [health, setHealth] = useState<HealthReport | null>(null);
  const [signedUpdateReady, setSignedUpdateReady] = useState<{ version: string; verified: boolean } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [workspace, setWorkspace] = useState<WorkspaceState | null>(null);
  const [workspaceLoaded, setWorkspaceLoaded] = useState(!workspaceGateway);
  const [newMindName, setNewMindName] = useState("Personal");
  const [creatingMind, setCreatingMind] = useState(false);
  const [mindManagerOpen, setMindManagerOpen] = useState(false);
  const [renamingMindId, setRenamingMindId] = useState<string | null>(null);
  const [renameMindValue, setRenameMindValue] = useState("");
  const [confirmDeleteMindId, setConfirmDeleteMindId] = useState<string | null>(null);

  const [noteBuffers, setNoteBuffers] = useState<Record<string, string>>({});
  const [loadedNotes, setLoadedNotes] = useState<Record<string, boolean>>({});
  const [saveState, setSaveState] = useState<"saved" | "saving" | "unsaved">("saved");

  const [dailyNotesByDate, setDailyNotesByDate] = useState<Record<string, DailyEventEntry[]>>({});
  const [todos, setTodos] = useState<BackendTodo[]>([]);
  const loadedNotesRef = useRef<Record<string, boolean>>({});
  loadedNotesRef.current = loadedNotes;
  const failedNotesRef = useRef<Set<string>>(new Set());
  const [migrationOpen, setMigrationOpen] = useState(false);
  const [migrationProgress, setMigrationProgress] = useState<MigrationProgress | null>(null);
  const [activeInitialPanes, setActiveInitialPanes] = useState<PaneTabState[] | undefined>(initialPanes);
  const [preferencesInitialGroup, setPreferencesInitialGroup] = useState<"general" | "sync">("general");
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
  const [preferences, setPreferences] = useState<UserPreferences>(() => loadPreferences());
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
  const [preferencesOpen, setPreferencesOpen] = useState(false);
  const [semanticStatus, setSemanticStatus] = useState<SemanticSearchStatus | null>(null);
  const [semanticIndexState, setSemanticIndexState] = useState<"disabled" | "indexing" | "indexed">("disabled");
  const [semanticIndexProgress, setSemanticIndexProgress] = useState<{
    completed: number;
    total: number;
  } | null>(null);

  useEffect(() => {
    if (!workspaceGateway?.subscribeSemanticIndexStatus) return;
    return workspaceGateway.subscribeSemanticIndexStatus((ev) => {
      if (ev.state === "indexing" || ev.state === "indexed" || ev.state === "disabled") {
        setSemanticIndexState(ev.state);
        if (ev.state === "indexing" && typeof ev.total === "number" && ev.total > 0) {
          setSemanticIndexProgress({
            completed: typeof ev.completed === "number" ? ev.completed : 0,
            total: ev.total,
          });
        } else if (ev.state !== "indexing") {
          setSemanticIndexProgress(null);
        }
      }
    });
  }, [workspaceGateway]);

  useEffect(() => {
    if (!workspaceGateway?.getSemanticSearchStatus) return;
    let cancelled = false;
    workspaceGateway
      .getSemanticSearchStatus()
      .then((status) => {
        if (!cancelled) {
          setSemanticStatus(status);
          setSemanticIndexState(
            !status.activeModelId ? "disabled" : status.indexing ? "indexing" : "indexed",
          );
        }
      })
      .catch(() => {
        // Leave default if backend gateway does not support semantic search status
      });
    return () => {
      cancelled = true;
    };
  }, [workspace?.activeMind?.mindId, workspaceGateway]);

  useEffect(() => {
    if (!preferencesOpen || !workspaceGateway?.getSemanticSearchStatus) return;
    let cancelled = false;
    workspaceGateway
      .getSemanticSearchStatus()
      .then((status) => {
        if (!cancelled) {
          setSemanticStatus(status);
        }
      })
      .catch(() => {
        // Leave null if backend gateway does not support semantic search status
      });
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

  useEffect(() => {
    applyPreferencesToDocument(preferences);
  }, [preferences, effectiveTheme]);

  const handleChangePreferences = useCallback((next: UserPreferences) => {
    setPreferences(next);
    savePreferences(next);
  }, []);

  const showLineNumbers = preferences.showLineNumbers;
  const eventTimeRounding = preferences.eventTimeRounding;

  const handleToggleLineNumbers = useCallback(
    (show: boolean) => {
      handleChangePreferences({ ...preferences, showLineNumbers: show });
    },
    [handleChangePreferences, preferences],
  );

  const saveTimersRef = useRef<Record<string, ReturnType<typeof setTimeout>>>({});
  const pendingSavesRef = useRef<Record<string, string>>({});
  const loadingNotesRef = useRef<Set<string>>(new Set());
  const movedAwayPathsRef = useRef<Set<string>>(new Set());
  const loadingDailyRef = useRef<Set<string>>(new Set());
  const tabScrollTopRef = useRef<Record<string, number>>({});
  const eventCardCacheRef = useRef<Record<string, DailyEventEntry>>({});
  const noteBuffersRef = useRef(noteBuffers);
  noteBuffersRef.current = noteBuffers;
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
    try {
      const openDailyDates = openTabUrisRef.current
        .filter((uri) => uri.startsWith("daily://"))
        .map((uri) => uri.slice("daily://".length))
        .filter((date) => /^\d{4}-\d{2}-\d{2}$/.test(date));
      const [files, todoList, ...dailyResults] = await Promise.all([
        workspaceGateway.listFiles(),
        workspaceGateway.listTodos("all"),
        ...openDailyDates.map((date) => workspaceGateway.getDailyNote(date).catch(() => null)),
      ]);
      setWorkspace((prev) => (prev ? { ...prev, files: files ?? [] } : prev));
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
    if (!workspaceGateway?.triggerSync) {
      return;
    }
    try {
      const res = await workspaceGateway.triggerSync();
      setSyncStatus(mapBackendSyncStatus(res.status));
      const conflicts = res.conflicts ?? [];
      setSyncConflicts(conflicts);
      if (conflicts.length > 0) {
        setConflictModalOpen(true);
      }
      await refreshWorkspaceFilesAndTodos();
      if (conflicts.length === 0) {
        const cleanOpenPaths = openTabUrisRef.current.filter(
          (p) =>
            !p.startsWith("daily://") &&
            !p.startsWith("todos://") &&
            loadedNotesRef.current[p] &&
            pendingSavesRef.current[p] === undefined &&
            saveTimersRef.current[p] === undefined,
        );
        await Promise.all(
          cleanOpenPaths.map(async (p) => {
            try {
              const doc = await workspaceGateway.readNote(p);
              if (doc?.content !== undefined && pendingSavesRef.current[p] === undefined) {
                setNoteBuffers((prev) =>
                  prev[p] === doc.content ? prev : { ...prev, [p]: doc.content },
                );
              }
            } catch {
              // Ignore transient read errors if remote deleted the file.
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
    }
  }, [refreshWorkspaceFilesAndTodos, workspaceGateway]);

  const autoSyncEnabled = Boolean(
    workspaceGateway?.triggerSync &&
      workspace?.activeMind?.mindId &&
      syncSettings.provider !== "" &&
      syncStatus.state !== "disabled" &&
      syncStatus.state !== "conflict" &&
      syncStatus.state !== "error",
  );
  const { scheduleAutoSync } = useAutoSync({
    enabled: autoSyncEnabled,
    syncKey: workspace?.activeMind?.mindId,
    onSync: runSyncPass,
  });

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
      if (status.state === "ready_to_apply" && status.latestVersion) {
        setSignedUpdateReady({
          version: status.latestVersion.replace(/^v/, ""),
          verified: true,
        });
      } else if (status.state === "up_to_date") {
        setSignedUpdateReady(null);
      }
    };
    if (gateway.getUpdateStatus) {
      void gateway
        .getUpdateStatus()
        .then(applyStatus)
        .catch(() => undefined);
    }
    const unsubscribe = gateway.subscribeUpdateStatus?.(applyStatus);
    return () => {
      active = false;
      unsubscribe?.();
    };
  }, [gateway]);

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
        setWorkspace(state);
        setWorkspaceLoaded(true);
        if (state.activeMind) {
          const todoList = await workspaceGateway.listTodos("all");
          if (active) {
            setTodos(todoList ?? []);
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
  }, [workspaceGateway]);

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
      setSyncStatus(mapBackendSyncStatus(ev));
    });
  }, [workspaceGateway]);

  useEffect(() => {
    const mindId = workspace?.activeMind?.mindId;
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
        if (!cfg.provider) {
          setSyncStatus({ state: "disabled", label: "Local Only" });
        } else {
          setSyncStatus({ state: "synced", label: "Sync Ready" });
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
    } catch {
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
      .catch(() => {
        // Ignore transient status hydration errors on startup.
      });
  return () => {
      active = false;
    };
  }, [workspace?.activeMind?.mindId, workspaceGateway]);

  useEffect(() => {
    if (!recorderStatus.recording) {
      return;
    }
    const timer = setInterval(() => {
      setRecorderStatus((prev) =>
        prev.recording ? { ...prev, elapsedSeconds: prev.elapsedSeconds + 1 } : prev,
      );
    }, 1000);
  return () => clearInterval(timer);
  }, [recorderStatus.recording]);

  useEffect(() => {
    const flushPendingSaves = () => {
      const timers = saveTimersRef.current;
      for (const timer of Object.values(timers)) {
        clearTimeout(timer);
      }
      saveTimersRef.current = {};
      if (!workspaceGateway) {
        return;
      }
      const pending = pendingSavesRef.current;
      const entries = Object.entries(pending);
      pendingSavesRef.current = {};
      for (const [relPath, content] of entries) {
        void workspaceGateway.saveNote(relPath, content).catch((err: unknown) => {
          setError(err instanceof Error ? err.message : `Failed to save ${relPath}`);
        });
      }
    };
    window.addEventListener("beforeunload", flushPendingSaves);
  return () => {
      window.removeEventListener("beforeunload", flushPendingSaves);
      flushPendingSaves();
    };
  }, [workspaceGateway]);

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
    () =>
      createViewerDeps(async (relPath) => {
        if (!workspaceGateway?.readAssetBase64) {
          return new ArrayBuffer(0);
        }
        const b64 = await workspaceGateway.readAssetBase64(relPath);
        return base64ToArrayBuffer(b64);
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
      target?.dispatchEvent(
        new CustomEvent("braindump:files-dropped", {
          bubbles: true,
          detail: { x: ev.x, y: ev.y, links: ev.links },
        }),
      );
    });
  }, [refreshWorkspaceFilesAndTodos, workspaceGateway]);

  const ensureNoteLoaded = useCallback(
    (relPath: string) => {
      if (
        !workspaceGateway ||
        loadedNotesRef.current[relPath] ||
        failedNotesRef.current.has(relPath) ||
        loadingNotesRef.current.has(relPath) ||
        movedAwayPathsRef.current.has(relPath)
      ) {
        return;
      }
      loadingNotesRef.current.add(relPath);
      workspaceGateway
        .readNote(relPath)
        .then((doc) => {
          failedNotesRef.current.delete(relPath);
          loadedNotesRef.current[relPath] = true;
          setLoadedNotes((prev) => ({ ...prev, [relPath]: true }));
          setNoteBuffers((prev) => ({ ...prev, [relPath]: doc.content }));
        })
        .catch((err: unknown) => {
          failedNotesRef.current.add(relPath);
          loadedNotesRef.current[relPath] = false;
          setLoadedNotes((prev) => ({ ...prev, [relPath]: false }));
          const msg = err instanceof Error ? err.message : String(err);
          setError(msg ? `Failed to open ${relPath}: ${msg}` : `Failed to open ${relPath}`);
        })
        .finally(() => {
          loadingNotesRef.current.delete(relPath);
        });
    },
    [workspaceGateway],
  );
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
      let content = typeof liveContent === "string" ? liveContent : undefined;
      if (content === undefined) {
        const cached = eventCardCacheRef.current[eventPath];
        if (cached) {
          return cached;
        }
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
        createdAt,
        body,
        todos: eventTodos && eventTodos.length > 0 ? eventTodos : undefined,
      };
      eventCardCacheRef.current[eventPath] = entry;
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
      for (const timer of Object.values(saveTimersRef.current)) {
        clearTimeout(timer);
      }
      saveTimersRef.current = {};
      pendingSavesRef.current = {};
      loadedNotesRef.current = {};
      failedNotesRef.current.clear();
      tabScrollTopRef.current = {};
      eventCardCacheRef.current = {};
      setLoadedNotes({});
      setNoteBuffers({});
      setDailyNotesByDate({});
      setOpenTabUris([]);
      setRequestOpenUri(null);
      setRequestRenameTab(null);
      setActiveInitialPanes(undefined);
      setTodos([]);
      setLastTranscript(null);
      setLastRecordingResult(null);
      setSaveState("saved");
      setError(null);
      setWorkspace(nextState);
      if (workspaceGateway) {
        const todoList = await workspaceGateway.listTodos("all");
        setTodos(todoList ?? []);
      }
    },
    [workspaceGateway],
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
        setRenamingMindId(null);
        setRenameMindValue("");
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
        const nextState = await workspaceGateway.deleteMind(mindId);
        if (deletedRoot) {
          try {
            globalThis.localStorage?.removeItem(`braindump.workspaceLayout.${windowId}.${deletedRoot}`);
            globalThis.localStorage?.removeItem(`braindump.toolPanel.${windowId}.${deletedRoot}`);
          } catch {
            // ignore storage failures
          }
        }
        setConfirmDeleteMindId(null);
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
    [activateMindState, workspace?.activeMind?.mindId, workspaceGateway],
  );

  const handleCreateMind = async (e: FormEvent) => {
    e.preventDefault();
    if (!workspaceGateway || !newMindName.trim()) {
      return;
    }
    setCreatingMind(true);
    try {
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

  const handleNoteChange = useCallback(
    (relPath: string, next: string) => {
      setNoteBuffers((prev) => ({ ...prev, [relPath]: next }));
      if (!workspaceGateway) {
        return;
      }
      pendingSavesRef.current[relPath] = next;
      setSaveState("unsaved");
      if (saveTimersRef.current[relPath]) {
        clearTimeout(saveTimersRef.current[relPath]);
      }
      saveTimersRef.current[relPath] = setTimeout(() => {
        delete saveTimersRef.current[relPath];
        delete pendingSavesRef.current[relPath];
        setSaveState("saving");
        workspaceGateway
          .saveNote(relPath, next)
          .then(async () => {
            setSaveState("saved");
            if (relPath.startsWith("events/")) {
              setDailyNotesByDate({});
              const openNotes = Object.keys(loadedNotesRef.current).filter(
                (p) => !p.startsWith("events/") && pendingSavesRef.current[p] === undefined,
              );
              await Promise.all(
                openNotes.map(async (notePath) => {
                  try {
                    const updatedDoc = await workspaceGateway?.readNote(notePath);
                    if (pendingSavesRef.current[notePath] === undefined) {
                      setNoteBuffers((prev) => ({ ...prev, [notePath]: updatedDoc.content }));
                    }
                  } catch {
                    // Ignore transient read errors for closed/deleted notes.
                  }
                }),
              );
            }
            scheduleAutoSync();
            return refreshWorkspaceFilesAndTodos();
          })
          .catch(async (err: unknown) => {
            const msg = err instanceof Error ? err.message : `Failed to save ${relPath}`;
            setError(msg);
            if (/already exists/i.test(msg)) {
              try {
                const doc = await workspaceGateway.readNote(relPath);
                if (doc?.content !== undefined) {
                  setNoteBuffers((prev) => ({ ...prev, [relPath]: doc.content }));
                  setSaveState("saved");
                  return;
                }
              } catch {
                // Keep unsaved state if reload fails
              }
            }
            setSaveState("unsaved");
          });
      }, 500);
    },
    [refreshWorkspaceFilesAndTodos, workspaceGateway],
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
        if (
          loadedNotesRef.current[target.sourcePath] &&
          pendingSavesRef.current[target.sourcePath] === undefined
        ) {
          const updatedDoc = await workspaceGateway.readNote(target.sourcePath);
          if (
            updatedDoc?.content !== undefined &&
            pendingSavesRef.current[target.sourcePath] === undefined
          ) {
            setNoteBuffers((prev) => ({ ...prev, [target.sourcePath]: updatedDoc.content }));
          }
        }
        if (target.sourcePath.startsWith("events/")) {
          setDailyNotesByDate({});
        }
        await refreshWorkspaceFilesAndTodos();
        scheduleAutoSync();
      } catch (err: unknown) {
        setError(err instanceof Error ? err.message : "Failed to toggle todo");
      }
    },
    [refreshWorkspaceFilesAndTodos, scheduleAutoSync, todos, workspaceGateway],
  );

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
      await workspaceGateway.deleteFile(relPath);
      setNoteBuffers((prev) => {
        const copy = { ...prev };
        delete copy[relPath];
        return copy;
      });
      if (relPath.startsWith("events/")) {
        setDailyNotesByDate({});
      }
      await refreshWorkspaceFilesAndTodos();
      scheduleAutoSync();
      const remainingPaths = openTabUris.filter(
        (p) =>
          p !== relPath &&
          !p.startsWith("daily://") &&
          !p.startsWith("todos://") &&
          pendingSavesRef.current[p] === undefined,
      );
      await Promise.all(
        remainingPaths.map(async (p) => {
          try {
            const doc = await workspaceGateway.readNote(p);
            if (doc?.content !== undefined && pendingSavesRef.current[p] === undefined) {
              setNoteBuffers((prev) => ({ ...prev, [p]: doc.content }));
            }
          } catch {
            // Ignore refresh failures for individual open tabs
          }
        }),
      );
    },
    [openTabUris, refreshWorkspaceFilesAndTodos, workspaceGateway],
  );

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
          } catch {
            // Ignore transient reload failures for background tabs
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
          } catch {
            // Ignore transient reload failures for background tabs
          }
        }),
      );
    },
    [refreshWorkspaceFilesAndTodos, workspaceGateway],
  );

  const handleCreateFolder = useCallback(
    async (relDir: string) => {
      if (!workspaceGateway?.createFolder) {
        return;
      }
      await workspaceGateway.createFolder(relDir);
      await refreshWorkspaceFilesAndTodos();
    },
    [refreshWorkspaceFilesAndTodos, workspaceGateway],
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
    [refreshWorkspaceFilesAndTodos, workspaceGateway],
  );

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
        await handleCreateNote(resolvedPath);
        return;
      }
      queueOpenUri(resolvedPath, formatTabTitle(resolvedPath));
    },
    [handleCreateNote, queueOpenUri, workspace?.files, workspaceGateway],
  );

  const availableWikiTargets = useMemo(
    () =>
      (workspace?.files ?? [])
        .filter((f) => !f.isDir && f.path.endsWith(".md") && !f.path.startsWith("events/"))
        .map((f) => ({
          path: f.path.replace(/\.md$/i, ""),
          aliases: f.aliases,
        })),
    [workspace?.files],
  );

  const availableTodoCategories = useMemo(
    () =>
      Array.from(
        new Set(todos.map((t) => t.category?.trim()).filter((c): c is string => Boolean(c))),
      ).sort((a, b) => a.localeCompare(b)),
    [todos],
  );

  const workspaceLayoutGateway = useMemo(
    () =>
      workspaceGateway?.subscribeRefactorMoved
        ? {
            undockPaneToNewWindow: async () => ({ windowId: "main" }),
            redockWindowToMain: async () => {},
            subscribeRefactorMoved: workspaceGateway.subscribeRefactorMoved,
          }
        : undefined,
    [workspaceGateway?.subscribeRefactorMoved],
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
      return { assetPath: imported.relPath, mode: "link" as const };
    },
    [refreshWorkspaceFilesAndTodos, workspaceGateway],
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
          const mount = document.createElement("div");
          mount.style.margin = "4px 0";
          createRoot(mount).render(
            <DocumentViewport
              relPath={asset.relPath}
              mode="embed"
              deps={viewerDeps}
              width={embed.width ?? asset.width}
              page={asset.page}
              onOpenInNewTab={(p) => queueOpenUri(p, formatTabTitle(p))}
              onOpenInExternalApp={() => undefined}
              onViewerStateChange={() => undefined}
            />,
          );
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
    [handleOpenWikiLink, queueOpenUri, viewerDeps, workspace?.files, workspaceGateway],
  );

  const renderTabContent = useCallback(
    (tab: WorkspaceTab, helpers?: { openUri: (uri: string, title?: string) => void }) => {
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
          const withoutFrontmatter = liveContent.replace(/^---\r?\n[\s\S]*?\r?\n---(?:\r?\n)?/, "");
          const titleMatch = /^#\s+(.+)$/m.exec(withoutFrontmatter);
          const body = withoutFrontmatter.replace(/^#\s+.+(?:\r?\n)?/, "").trim();
          return {
            ...ev,
            title: titleMatch?.[1]?.trim() || ev.title,
            body,
          };
        });
  return (
          <DailyNoteView
            date={date}
            events={liveDailyEvents}
            onNavigateDate={(nextDate) => openUri(`daily://${nextDate}`, nextDate)}
            onOpenEvent={(eventPath) => openUri(eventPath, eventPath.split("/").pop())}
            onToggleTodo={handleToggleTodo}
          />
        );
      }
      if (tab.uri === "todos://board" || tab.uri === "todos://") {
        const mindLabel = workspace?.activeMind?.name ?? "Work Mind";
  return (
          <TodoBoardView
            title={`${mindLabel} Todos`}
            todos={todos.map(mapBackendTodoToItem)}
            onToggleTodo={handleToggleTodo}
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
            onOpenInExternalApp={() => undefined}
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
      return (
        <MarkdownLiveEditor
          key={tab.tabId}
          value={value}
          initialScrollTop={tabScrollTopRef.current[tab.tabId] ?? 0}
          onScrollChange={(top) => {
            tabScrollTopRef.current[tab.tabId] = top;
          }}
          showLineNumbers={showLineNumbers}
          timeFormat={preferences.timeFormat}
          onOpenProperties={() => setEditingPropertiesUri(tab.uri)}
          isEvent={tab.uri.startsWith("events/")}
          themeMode={effectiveTheme}
          availableWikiTargets={availableWikiTargets}
          availableTodoCategories={availableTodoCategories}
          codeBlockRegistry={codeBlockRegistry}
          slashCommands={pluginSlashCommands}
          renderEmbedWidget={workspaceGateway ? renderInlineEmbed : undefined}
          onImportClipboardAsset={workspaceGateway?.importAsset ? handleImportClipboardAsset : undefined}
          onClipboardError={handleClipboardError}
          onChange={(next) => handleNoteChange(tab.uri, next)}
          onOpenOrCreateWikiLink={(target) => void handleOpenWikiLink(target)}
          loadEventCard={workspaceGateway ? loadEventCard : undefined}
          onToggleEventTodo={handleToggleTodo}
        />
      );
    },
    [
      availableTodoCategories,
      availableWikiTargets,
      codeBlockRegistry,
      dailyNotesByDate,
      ensureNoteLoaded,
      handleClipboardError,
      handleImportClipboardAsset,
      handleNoteChange,
      handleOpenWikiLink,
      handleToggleTodo,
      loadEventCard,
      loadedNotes,
      noteBuffers,
      effectiveTheme,
      preferences.timeFormat,
      pluginRegistry,
      pluginSlashCommands,
      queueOpenUri,
      renderInlineEmbed,
      showLineNumbers,
      todos,
      viewerDeps,
      workspace?.activeMind?.name,
      workspaceGateway,
    ],
  );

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
          {error && <div style={{ color: "var(--bd-danger-text, #e06c75)", fontSize: "12px" }}>{error}</div>}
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

  const params = new URLSearchParams(globalThis.location?.search ?? "");
  const windowId = params.get("windowId") || "main";
  const isDetachedWindow = windowId !== "main";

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
        initialPanes={activeInitialPanes}
        requestOpenUri={requestOpenUri}
        requestRenameTab={requestRenameTab}
        onOpenTabsChange={setOpenTabUris}
        gateway={workspaceLayoutGateway}
        onCreateNote={workspaceGateway ? handleCreateNote : undefined}
        onCreateFolder={workspaceGateway?.createFolder ? handleCreateFolder : undefined}
        onDeleteFolder={workspaceGateway?.deleteFolder ? handleDeleteFolder : undefined}
        onRenameFile={workspaceGateway?.moveFile || workspaceGateway?.renameNote ? handleRenameFile : undefined}
        onRescheduleEvent={workspaceGateway?.rescheduleEvent ? handleRescheduleEvent : undefined}
        onDeleteFile={workspaceGateway?.deleteFile ? handleDeleteFile : undefined}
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
          setPreferencesInitialGroup("general");
          setPreferencesOpen(true);
        }}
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
        renderTodosPanel={() => (
          <TodoBoardView
            todos={todos.map(mapBackendTodoToItem)}
            onToggleTodo={handleToggleTodo}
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
                  onStart={async (eventPath) => {
                    const st = await workspaceGateway.startRecording!(eventPath);
                    setLastTranscript(null);
                    setRecorderStatus({
                      recording: st.active,
                      elapsedSeconds: 0,
                      audioPath: st.assetPath,
                      eventPath: st.eventPath,
                    });
                  }}
                  onStop={async () => {
                    const res = await workspaceGateway.stopRecording!();
                    const backendDurationSec =
                      typeof res.duration === "number" && res.duration > 0
                        ? res.duration >= 1_000_000
                          ? Math.round(res.duration / 1_000_000_000)
                          : Math.round(res.duration)
                        : recorderStatus.elapsedSeconds;
                    setRecorderStatus({ recording: false, elapsedSeconds: 0 });
                    setLastRecordingResult({
                      audioPath: res.assetPath,
                      eventPath: res.eventPath ?? "",
                      durationSeconds: backendDurationSec,
                    });
                    await refreshWorkspaceFilesAndTodos();
                  }}
                  onTranscribe={
                    workspaceGateway.transcribeRecording
                      ? async (audioPath, eventPath) => {
                          const tr = await workspaceGateway.transcribeRecording!(
                            audioPath,
                            eventPath,
                          );
                          setLastTranscript({ text: tr.text, provider: tr.provider });
                          await refreshWorkspaceFilesAndTodos();
                        }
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
          saveState: error ? "unsaved" : !health?.ready ? "saving" : saveState,
          walActive: true,
          appVersion: health?.version,
          signedUpdateReady,
          semanticIndexState,
          semanticIndexProgress,
          onApplySignedUpdate: gateway.applySignedUpdate
            ? () => {
                void gateway
                  .applySignedUpdate!()
                  .then(() => {
                    setSignedUpdateReady(null);
                  })
                  .catch((err: unknown) => {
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
          formatStatus: {
            ok: true,
            message: "Format Verified",
          },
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
                .then(() => refreshWorkspaceFilesAndTodos())
                .catch(() => {
                  // Debounced save in handleNoteChange will surface persistent errors.
                });
            }
          }
        }}
        onClose={() => setEditingPropertiesUri(null)}
      />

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
            <div style={{ lineHeight: 1.45 }}>{error}</div>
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
        preferences={preferences}
        onChangePreferences={handleChangePreferences}
        renderSyncPanel={
          workspaceGateway?.getSyncSettings && workspaceGateway?.saveSyncSettings
            ? () => (
                <SyncSettingsPanel
                  initialConfig={syncSettings}
                  defaultMindName={workspace?.activeMind?.name}
                  hasSavedPassphrase={Boolean(syncSettings.hasSavedPassphrase)}
                  onTestConnection={workspaceGateway.testSyncConnection}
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
        renderPluginsPanel={renderPluginsSection}
        onClose={() => setPreferencesOpen(false)}
      />
      {mindManagerOpen && (
        <div
          className="bd-modal-backdrop"
          onKeyDown={(e) => {
            if (e.key === "Escape" && !creatingMind) {
              setMindManagerOpen(false);
            }
          }}
        >
          <div
            role="dialog"
            aria-modal="true"
            aria-label="Minds"
            className="bd-modal-dialog"
            style={{ width: "min(480px, 92vw)", maxHeight: "82vh", overflowY: "auto" }}
          >
            <div className="bd-daily-card-header">
              <span style={{ fontWeight: 600, fontSize: "14px", color: "var(--bd-text, #dcdfe4)" }}>
                Minds
              </span>
              <button
                type="button"
                className="bd-btn"
                aria-label="Close Minds"
                disabled={creatingMind}
                onClick={() => setMindManagerOpen(false)}
              >
                ×
              </button>
            </div>

            <div className="bd-todo-group" style={{ gap: "6px" }}>
              <span className="bd-todo-group-header">Select Mind</span>
              {(workspace?.minds ?? []).map((m) => {
                const isCurrent = m.mindId === workspace?.activeMind?.mindId;
                const isRenaming = renamingMindId === m.mindId;
                const isConfirmingDelete = confirmDeleteMindId === m.mindId;
                return (
                  <div
                    key={m.mindId}
                    className="bd-daily-card"
                    style={{
                      gap: "6px",
                      borderColor: isCurrent
                        ? "var(--bd-link-color, #61afef)"
                        : "var(--bd-border, #2c313a)",
                    }}
                  >
                    {isRenaming ? (
                      <div style={{ display: "flex", gap: "6px", alignItems: "center" }}>
                        <input
                          type="text"
                          className="bd-input"
                          aria-label={`Rename ${m.name} to`}
                          value={renameMindValue}
                          onChange={(e) => setRenameMindValue(e.target.value)}
                          disabled={creatingMind}
                          style={{ flex: 1 }}
                          autoFocus
                        />
                        <button
                          type="button"
                          className="bd-btn bd-btn-primary"
                          disabled={creatingMind || !renameMindValue.trim()}
                          onClick={() => void handleRenameMind(m.mindId, renameMindValue)}
                        >
                          Save
                        </button>
                        <button
                          type="button"
                          className="bd-btn"
                          disabled={creatingMind}
                          onClick={() => {
                            setRenamingMindId(null);
                            setRenameMindValue("");
                          }}
                        >
                          Cancel
                        </button>
                      </div>
                    ) : (
                      <div className="bd-daily-card-header" style={{ gap: "8px" }}>
                        <button
                          type="button"
                          disabled={creatingMind}
                          onClick={() => {
                            setMindManagerOpen(false);
                            if (!isCurrent) {
                              void handleSwitchMind(m.mindId);
                            }
                          }}
                          style={{
                            flex: 1,
                            textAlign: "left",
                            background: "transparent",
                            border: "none",
                            padding: 0,
                            cursor: "pointer",
                            display: "flex",
                            flexDirection: "column",
                            gap: "2px",
                          }}
                        >
                          <span style={{ display: "inline-flex", alignItems: "center", gap: "6px", fontWeight: 600, fontSize: "13px", color: "var(--bd-text, #dcdfe4)" }}>
                            <span>{m.name}</span>
                            {isCurrent && <span className="bd-pill">Active</span>}
                          </span>
                          <span style={{ fontSize: "11px", color: "var(--bd-text-muted, #7f848e)" }}>
                            {m.rootDir}
                          </span>
                        </button>
                        <div style={{ display: "flex", gap: "4px", flexShrink: 0 }}>
                          {workspaceGateway?.renameMind ? (
                            <button
                              type="button"
                              className="bd-btn"
                              aria-label={`Rename ${m.name}`}
                              disabled={creatingMind}
                              onClick={() => {
                                setConfirmDeleteMindId(null);
                                setRenamingMindId(m.mindId);
                                setRenameMindValue(m.name);
                              }}
                              style={{ fontSize: "11px", padding: "2px 6px" }}
                            >
                              Rename
                            </button>
                          ) : null}
                          {workspaceGateway?.deleteMind ? (
                            <button
                              type="button"
                              className="bd-btn"
                              aria-label={`Delete ${m.name}`}
                              disabled={creatingMind}
                              onClick={() => {
                                setRenamingMindId(null);
                                setConfirmDeleteMindId(m.mindId);
                              }}
                              style={{ fontSize: "11px", padding: "2px 6px" }}
                            >
                              Delete
                            </button>
                          ) : null}
                        </div>
                      </div>
                    )}
                    {isConfirmingDelete && (
                      <div
                        style={{
                          display: "flex",
                          justifyContent: "space-between",
                          alignItems: "center",
                          gap: "8px",
                          paddingTop: "6px",
                          borderTop: "1px solid var(--bd-border, #2c313a)",
                          fontSize: "12px",
                        }}
                      >
                        <span style={{ color: "var(--bd-danger-text, #e06c75)" }}>
                          Delete &ldquo;{m.name}&rdquo; and its files?
                        </span>
                        <div style={{ display: "flex", gap: "6px" }}>
                          <button
                            type="button"
                            className="bd-btn"
                            disabled={creatingMind}
                            onClick={() => setConfirmDeleteMindId(null)}
                          >
                            Cancel
                          </button>
                          <button
                            type="button"
                            className="bd-btn bd-btn-primary"
                            disabled={creatingMind}
                            onClick={() => void handleDeleteMind(m.mindId)}
                          >
                            Confirm Delete
                          </button>
                        </div>
                      </div>
                    )}
                  </div>
                );
              })}
            </div>

            <form
              onSubmit={handleCreateMind}
              className="bd-todo-group"
              style={{
                gap: "8px",
                borderTop: "1px solid var(--bd-border, #2c313a)",
                paddingTop: "12px",
              }}
            >
              <span className="bd-todo-group-header">Create New Mind</span>
              <label
                htmlFor="bd-create-mind-name"
                style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}
              >
                Mind Name
              </label>
              <div style={{ display: "flex", gap: "8px" }}>
                <input
                  id="bd-create-mind-name"
                  type="text"
                  className="bd-input"
                  style={{ flex: 1 }}
                  placeholder="Work"
                  value={newMindName}
                  onChange={(e) => setNewMindName(e.target.value)}
                  disabled={creatingMind}
                />
                <button
                  type="submit"
                  className="bd-btn bd-btn-primary"
                  disabled={creatingMind || !newMindName.trim()}
                >
                  {creatingMind ? "Creating..." : "Create Mind"}
                </button>
              </div>
            </form>
            {workspaceGateway?.previewObsidianMigration && workspaceGateway?.executeObsidianMigration && (
              <div
                style={{
                  display: "flex",
                  justifyContent: "flex-start",
                  borderTop: "1px solid var(--bd-border, #2c313a)",
                  paddingTop: "10px",
                }}
              >
                <button
                  type="button"
                  className="bd-btn"
                  disabled={creatingMind}
                  onClick={() => {
                    setMindManagerOpen(false);
                    setMigrationOpen(true);
                  }}
                >
                  Import Obsidian Vault...
                </button>
              </div>
            )}
          </div>
        </div>
      )}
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
            await refreshWorkspaceFilesAndTodos();
            if (remaining.length === 0) {
              setConflictModalOpen(false);
            }
          }}
        />
      ) : null}
    </>
  );
}
