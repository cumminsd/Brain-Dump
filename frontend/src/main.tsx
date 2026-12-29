import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { Browser, Call, Events } from "@wailsio/runtime";
import { App, type HealthReport, type SystemGateway, type UpdateStatusEvent, type WorkspaceGateway } from "./App";
import { ErrorBoundary, registerGlobalErrorHandlers } from "./ErrorBoundary";
import { createDefaultCodeBlockRegistry } from "./blocks/registry";
import "./blocks/blocks.css";
import { PluginRegistry } from "./plugins";
import "./styles.css";

const WORKSPACE_SVC = "github.com/darin/braindump/internal/bootstrap.WorkspaceService";

const SYSTEM_SVC = "github.com/darin/braindump/internal/bootstrap.SystemService";

const SESSION_SVC = "github.com/darin/braindump/internal/bootstrap.SessionAppService";

const wailsSystemGateway: SystemGateway = {
  async getHealthStatus(): Promise<HealthReport> {
    return await Call.ByName(`${SYSTEM_SVC}.HealthStatus`);
  },
  getUpdateStatus: () => Call.ByName(`${SYSTEM_SVC}.GetUpdateStatus`),
  checkForUpdates: () => Call.ByName(`${SYSTEM_SVC}.CheckForUpdates`),
  applySignedUpdate: () => Call.ByName(`${SYSTEM_SVC}.ApplySignedUpdate`),
  selectDirectory: async (title = "Select Folder"): Promise<string | null> => {
    const selected = (await Call.ByName(`${SYSTEM_SVC}.SelectDirectory`, title)) as string;
    return selected && selected.trim() ? selected : null;
  },
  selectFile: async (title = "Select File"): Promise<string | null> => {
    const selected = (await Call.ByName(`${SYSTEM_SVC}.SelectFile`, title)) as string;
    return selected && selected.trim() ? selected : null;
  },
  saveFile: async (
    title: string,
    defaultFilename: string,
    initialDir = "",
    filterDisplay = "",
    filterPattern = "",
  ): Promise<string | null> => {
    const selected = (await Call.ByName(
      `${SYSTEM_SVC}.SaveFile`,
      title,
      defaultFilename,
      initialDir,
      filterDisplay,
      filterPattern,
    )) as string;
    return selected && selected.trim() ? selected : null;
  },
  exportPDF: async (defaultFilename: string, initialDir = ""): Promise<string | null> => {
    const saved = (await Call.ByName(
      `${SYSTEM_SVC}.ExportPDF`,
      defaultFilename,
      initialDir,
    )) as string;
    return saved && saved.trim() ? saved : null;
  },
  openExternalUrl: (url: string) => Browser.OpenURL(url),
  subscribeUpdateStatus: (handler: (status: UpdateStatusEvent) => void) => {
    const cancel = Events.On("updater.status", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        handler(ev.data as UpdateStatusEvent);
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
};

const wailsWorkspaceGateway: WorkspaceGateway = {
  getWorkspaceState: () => Call.ByName(`${WORKSPACE_SVC}.GetWorkspaceState`),
  createMind: (name) => Call.ByName(`${WORKSPACE_SVC}.CreateMind`, name),
  switchMind: (mindId) => Call.ByName(`${WORKSPACE_SVC}.SwitchMind`, mindId),
  renameMind: (mindId, newName) => Call.ByName(`${WORKSPACE_SVC}.RenameMind`, mindId, newName),
  deleteMind: (mindId) => Call.ByName(`${WORKSPACE_SVC}.DeleteMind`, mindId),
  setMindsDir: (newDir, moveExisting) =>
    Call.ByName(`${WORKSPACE_SVC}.SetMindsDir`, newDir, moveExisting),
  locateMindsDir: (locatedDir) => Call.ByName(`${WORKSPACE_SVC}.LocateMindsDir`, locatedDir),
  listFiles: () => Call.ByName(`${WORKSPACE_SVC}.ListFiles`),
  listVirtualNotes: () => Call.ByName(`${WORKSPACE_SVC}.ListVirtualNotes`),
  readNote: (relPath) => Call.ByName(`${WORKSPACE_SVC}.ReadNote`, relPath),
  createNote: (relPath) => Call.ByName(`${WORKSPACE_SVC}.CreateNote`, relPath),
  mergeNotes: (sourcePath, targetPath) => Call.ByName(`${WORKSPACE_SVC}.MergeNotes`, sourcePath, targetPath),
  rewriteLinkTarget: (oldTargetPath, newTargetPath) =>
    Call.ByName(`${WORKSPACE_SVC}.RewriteLinkTarget`, oldTargetPath, newTargetPath),
  runMindHealthChecks: () => Call.ByName(`${WORKSPACE_SVC}.RunMindHealthChecks`),
  saveNote: (relPath, content) => Call.ByName(`${WORKSPACE_SVC}.SaveNote`, relPath, content),
  importAsset: (filename, base64Data) =>
    Call.ByName(`${WORKSPACE_SVC}.ImportAsset`, filename, base64Data),
  readAssetBase64: (relPath) => Call.ByName(`${WORKSPACE_SVC}.ReadAssetBase64`, relPath),
  openAssetInExternalApp: (relPath) => Call.ByName(`${WORKSPACE_SVC}.OpenAssetInExternalApp`, relPath),
  listInstalledExternalApps: () => Call.ByName(`${WORKSPACE_SVC}.ListInstalledExternalApps`),
  renameNote: (oldPath, newPath) => Call.ByName(`${WORKSPACE_SVC}.RenameNote`, oldPath, newPath),
  moveFile: (oldPath, newPath) => Call.ByName(`${WORKSPACE_SVC}.MoveFile`, oldPath, newPath),
  createFolder: (relDir) => Call.ByName(`${WORKSPACE_SVC}.CreateFolder`, relDir),
  deleteFolder: (relDir) => Call.ByName(`${WORKSPACE_SVC}.DeleteFolder`, relDir),
  deleteFile: (relPath) => Call.ByName(`${WORKSPACE_SVC}.DeleteFile`, relPath),
  quickCapture: (text, linkedNotes) =>
    Call.ByName(`${WORKSPACE_SVC}.QuickCapture`, text, linkedNotes),
  createEvent: (title, occurredAtISO, linkedNotes, body) =>
    Call.ByName(`${WORKSPACE_SVC}.CreateEvent`, title, occurredAtISO, linkedNotes, body),
  getDailyNote: (dateYYYYMMDD) => Call.ByName(`${WORKSPACE_SVC}.GetDailyNote`, dateYYYYMMDD),
  listTodos: (filterMode) => Call.ByName(`${WORKSPACE_SVC}.ListTodos`, filterMode),
  toggleTodo: (relPath, lineNumber, lineFingerprint, checked) =>
    Call.ByName(`${WORKSPACE_SVC}.ToggleTodo`, relPath, lineNumber, lineFingerprint, checked),
  updateTodoProperties: (relPath, lineNumber, lineFingerprint, setProps, removeKeys) =>
    Call.ByName(
      `${WORKSPACE_SVC}.UpdateTodoProperties`,
      relPath,
      lineNumber,
      lineFingerprint,
      setProps,
      removeKeys,
    ),
  createStandaloneTodo: (text, category, priority, dueDate) =>
    Call.ByName(`${WORKSPACE_SVC}.CreateStandaloneTodo`, text, category, priority, dueDate),
  searchNotes: (query) => Call.ByName(`${WORKSPACE_SVC}.SearchNotes`, query),
  executeQueryBlock: (code, language) =>
    Call.ByName(`${WORKSPACE_SVC}.ExecuteQueryBlock`, code, language),
  applyFrontmatter: (markdown, entries) =>
    Call.ByName(`${WORKSPACE_SVC}.ApplyFrontmatter`, markdown, entries),
  renameTranscriptSpeaker: (markdown, oldName, newName) =>
    Call.ByName(`${WORKSPACE_SVC}.RenameTranscriptSpeaker`, markdown, oldName, newName),
  upsertEventSummary: (markdown, summaryText) =>
    Call.ByName(`${WORKSPACE_SVC}.UpsertEventSummary`, markdown, summaryText),
  getEventCard: (eventPath, liveMarkdown = "") =>
    Call.ByName(`${WORKSPACE_SVC}.GetEventCard`, eventPath, liveMarkdown),
  setDirtyBuffer: (relPath, content, dirty) =>
    Call.ByName(`${WORKSPACE_SVC}.SetDirtyBuffer`, relPath, content, dirty),
  getBacklinks: (relPath) => Call.ByName(`${WORKSPACE_SVC}.GetBacklinks`, relPath),
  listFileHistory: (relPath) => Call.ByName(`${WORKSPACE_SVC}.ListFileHistory`, relPath),
  restoreFileHistory: (relPath, snapshotID) =>
    Call.ByName(`${WORKSPACE_SVC}.RestoreFileHistory`, relPath, snapshotID),
  listTrash: () => Call.ByName(`${WORKSPACE_SVC}.ListTrash`),
  restoreFromTrash: (trashID) => Call.ByName(`${WORKSPACE_SVC}.RestoreFromTrash`, trashID),
  rescheduleEvent: (oldEventPath, newOccurredAtISO) =>
    Call.ByName(`${WORKSPACE_SVC}.RescheduleEvent`, oldEventPath, newOccurredAtISO),
  resolveWikiLink: (target) => Call.ByName(`${WORKSPACE_SVC}.ResolveWikiLink`, target),
  previewObsidianMigration: (sourceDir, mindName) =>
    Call.ByName(`${WORKSPACE_SVC}.PreviewObsidianMigration`, sourceDir, mindName),
  executeObsidianMigration: (sourceDir, mindName, scratchDecisions) =>
    Call.ByName(`${WORKSPACE_SVC}.ExecuteObsidianMigration`, sourceDir, mindName, scratchDecisions),
  subscribeMigrationProgress: (handler) => {
    const cancel = Events.On("migration:progress", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        handler(
          ev.data as {
            phase: string;
            message: string;
            completed: number;
            total: number;
            percent: number;
          },
        );
      }
    });
    return () => {
      cancel?.();
    };
  },
  getSyncSettings: () => Call.ByName(`${WORKSPACE_SVC}.GetSyncSettings`),
  saveSyncSettings: (cfg, creds) => Call.ByName(`${WORKSPACE_SVC}.SaveSyncSettings`, cfg, creds),
  testSyncConnection: (cfg, creds) =>
    Call.ByName(`${WORKSPACE_SVC}.TestSyncConnection`, cfg, creds),
  detectS3BucketRegion: (bucketName) =>
    Call.ByName(`${WORKSPACE_SVC}.DetectS3BucketRegion`, bucketName),
  triggerSync: () => Call.ByName(`${WORKSPACE_SVC}.TriggerSync`),
  verifySyncIntegrity: () => Call.ByName(`${WORKSPACE_SVC}.VerifySyncIntegrity`),
  resolveSyncConflicts: (resolutions, mergedContents) =>
    Call.ByName(`${WORKSPACE_SVC}.ResolveSyncConflictsWithMerge`, resolutions, mergedContents ?? {}),
  subscribeSyncStatus: (handler) => {
    const cancel = Events.On("sync:status", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        handler(
          ev.data as {
            state: string;
            label: string;
            pendingCount?: number;
            errorMessage?: string;
          },
        );
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
  subscribeAppActivity: (handler) => {
    const cancel = Events.On("app:activity", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        handler(ev.data as { active: boolean; message: string });
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
  getStartupWarnings: () => Call.ByName(`${WORKSPACE_SVC}.GetStartupWarnings`),
  subscribeStartupWarnings: (handler) => {
    const cancel = Events.On("startup:warnings", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        handler(
          ev.data as {
            issues: Array<{ code: string; title: string; message: string; path?: string }>;
          },
        );
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
  subscribeIndexDelta: (handler) => {
    const cancel = Events.On("index.delta", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        handler(ev.data as { path?: string; action?: string });
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
  startRecording: (eventRelPath) =>
    Call.ByName(`${WORKSPACE_SVC}.StartRecording`, eventRelPath),
  stopRecording: () => Call.ByName(`${WORKSPACE_SVC}.StopRecording`),
  pauseRecording: () => Call.ByName(`${WORKSPACE_SVC}.PauseRecording`),
  resumeRecording: () => Call.ByName(`${WORKSPACE_SVC}.ResumeRecording`),
  keepRecording: () => Call.ByName(`${WORKSPACE_SVC}.KeepRecording`),
  subscribeRecorderSilencePrompt: (handler) => {
    const cancel = Events.On("recorder:silence_prompt", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        handler(
          ev.data as { active: boolean; remainingSeconds?: number; silenceMinutes?: number },
        );
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
  subscribeRecorderAutoStopped: (handler) => {
    const cancel = Events.On("recorder:auto_stopped", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        handler(
          ev.data as {
            reason: string;
            message: string;
            result?: { assetPath: string; eventPath?: string; duration?: number };
          },
        );
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
  getSemanticSearchStatus: () =>
    Call.ByName(`${WORKSPACE_SVC}.GetSemanticSearchStatus`),
  installSemanticModel: (modelID) =>
    Call.ByName(`${WORKSPACE_SVC}.InstallSemanticModel`, modelID),
  selectSemanticModel: (modelID) =>
    Call.ByName(`${WORKSPACE_SVC}.SelectSemanticModel`, modelID),
  removeSemanticModel: (modelID) =>
    Call.ByName(`${WORKSPACE_SVC}.RemoveSemanticModel`, modelID),
  rebuildSemanticIndex: () =>
    Call.ByName(`${WORKSPACE_SVC}.RebuildSemanticIndex`),
  subscribeSemanticIndexStatus: (handler) => {
    const cancel = Events.On("semantic:index", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        handler(
          ev.data as {
            state: "disabled" | "indexing" | "indexed" | "error";
            modelId?: string;
            completed?: number;
            total?: number;
          },
        );
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
  getRecordingStatus: () => Call.ByName(`${WORKSPACE_SVC}.GetRecordingStatus`),
  transcribeRecording: (audioRelPath, eventRelPath) =>
    Call.ByName(`${WORKSPACE_SVC}.TranscribeRecording`, audioRelPath, eventRelPath),
  deleteEventRecording: (audioRelPath, eventRelPath) =>
    Call.ByName(`${WORKSPACE_SVC}.DeleteEventRecording`, audioRelPath, eventRelPath),
  getAudioExportFormats: () => Call.ByName(`${WORKSPACE_SVC}.GetAudioExportFormats`),
  exportAudio: (audioRelPath, destPath, format) =>
    Call.ByName(`${WORKSPACE_SVC}.ExportAudio`, audioRelPath, destPath, format),
  getAppSettings: () => Call.ByName(`${WORKSPACE_SVC}.GetAppSettings`),
  saveUIPreferences: (prefs) => Call.ByName(`${WORKSPACE_SVC}.SaveUIPreferences`, prefs),
  saveThemeMode: (themeMode) => Call.ByName(`${WORKSPACE_SVC}.SaveThemeMode`, themeMode),
  getMindPreferences: () => Call.ByName(`${WORKSPACE_SVC}.GetMindPreferences`),
  saveMindPreferences: (prefs) => Call.ByName(`${WORKSPACE_SVC}.SaveMindPreferences`, prefs),
  saveLastPDFExportDir: (dir) => Call.ByName(`${WORKSPACE_SVC}.SaveLastPDFExportDir`, dir),
  getAISettings: () => Call.ByName(`${WORKSPACE_SVC}.GetAISettings`),
  saveAISettings: (cfg, apiKey) => Call.ByName(`${WORKSPACE_SVC}.SaveAISettings`, cfg, apiKey),
  listAIProfiles: () => Call.ByName(`${WORKSPACE_SVC}.ListAIProfiles`),
  saveAIProfile: (profile, apiKey) => Call.ByName(`${WORKSPACE_SVC}.SaveAIProfile`, profile, apiKey),
  deleteAIProfile: (profileId) => Call.ByName(`${WORKSPACE_SVC}.DeleteAIProfile`, profileId),
  selectMindAIProfile: (profileId) => Call.ByName(`${WORKSPACE_SVC}.SelectMindAIProfile`, profileId),
  getSTTStatus: () => Call.ByName(`${WORKSPACE_SVC}.GetSTTStatus`),
  saveSTTSettings: (sttProvider, apiKey, sttModel = "") =>
    Call.ByName(`${WORKSPACE_SVC}.SaveSTTSettings`, sttProvider, apiKey, sttModel),
  getAudioSettings: () => Call.ByName(`${WORKSPACE_SVC}.GetAudioSettings`),
  saveAudioSettings: (opts) => Call.ByName(`${WORKSPACE_SVC}.SaveAudioSettings`, opts),
  installWhisperModel: (modelId) => Call.ByName(`${WORKSPACE_SVC}.InstallWhisperModel`, modelId),
  selectWhisperModel: (modelId) => Call.ByName(`${WORKSPACE_SVC}.SelectWhisperModel`, modelId),
  removeWhisperModel: (modelId) => Call.ByName(`${WORKSPACE_SVC}.RemoveWhisperModel`, modelId),
  aiRewrite: (text, instruction) =>
    Call.ByName(`${WORKSPACE_SVC}.AIRewrite`, text, instruction),
  aiSummarize: (text, extractTodos) =>
    Call.ByName(`${WORKSPACE_SVC}.AISummarize`, text, extractTodos),
  aiResearch: (prompt, targetNotePath, webURLs) =>
    Call.ByName(`${WORKSPACE_SVC}.AIResearch`, prompt, targetNotePath, webURLs),
  listPlugins: () => Call.ByName(`${WORKSPACE_SVC}.ListPlugins`),
  setPluginEnabled: (pluginID, enabled) =>
    Call.ByName(`${WORKSPACE_SVC}.SetPluginEnabled`, pluginID, enabled),
  grantPluginCapabilities: (pluginID, capabilities) =>
    Call.ByName(`${WORKSPACE_SVC}.GrantPluginCapabilities`, pluginID, capabilities),
  invokePlugin: (pluginID, fnName, payload) =>
    Call.ByName(`${WORKSPACE_SVC}.InvokePlugin`, pluginID, fnName, payload),
  undockPaneToNewWindow: (req) =>
    Call.ByName(`${SESSION_SVC}.UndockPaneToNewWindow`, req),
  redockWindowToMain: (undockedWindowId) =>
    Call.ByName(`${SESSION_SVC}.RedockWindowToMain`, undockedWindowId),
  mergeWindows: (sourceWindowId, targetWindowId) =>
    Call.ByName(`${SESSION_SVC}.MergeWindows`, sourceWindowId, targetWindowId),
  moveTabToWindow: (sourceWindowId, sourcePaneId, tabId, targetWindowId) =>
    Call.ByName(`${SESSION_SVC}.MoveTabToWindow`, sourceWindowId, sourcePaneId, tabId, targetWindowId),
  listOpenWindows: () => Call.ByName(`${SESSION_SVC}.ListOpenWindows`),
  loadWorkspaceSession: (mindPath, winId) =>
    Call.ByName(`${SESSION_SVC}.LoadWorkspaceSession`, mindPath, winId),
  saveWorkspaceSession: (payload) =>
    Call.ByName(`${SESSION_SVC}.SaveWorkspaceSession`, payload),
  subscribeRefactorMoved: (handler) => {
    const cancel = Events.On("refactor.moved", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        const data = ev.data as { oldPath?: string; newPath?: string };
        if (data.oldPath && data.newPath) {
          handler({ oldPath: data.oldPath, newPath: data.newPath });
        }
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
  subscribeWindowRedocked: (handler) => {
    const cancel = Events.On("workspace.window.redocked", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        const data = ev.data as {
          closedWindowId?: string;
          targetWindowId?: string;
          mainLayout?: { windowId?: string; panes?: unknown };
        };
        if (data.mainLayout && Array.isArray(data.mainLayout.panes)) {
          handler({
            closedWindowId: data.closedWindowId ?? "",
            targetWindowId: data.targetWindowId ?? data.mainLayout.windowId ?? "main",
            mainLayout: {
              windowId: data.mainLayout.windowId ?? "main",
              panes: data.mainLayout.panes as Parameters<typeof handler>[0]["mainLayout"]["panes"],
            },
          });
        }
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
  subscribeWindowsChanged: (handler) => {
    const cancel = Events.On("workspace.windows.changed", (ev: { data?: unknown }) => {
      if (Array.isArray(ev?.data)) {
        handler(ev.data as Parameters<typeof handler>[0]);
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
  subscribeNoteSaved: (handler) => {
    const cancel = Events.On("workspace.note.saved", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        const data = ev.data as { mindId?: string; relPath?: string; content?: string };
        if (data.relPath && typeof data.content === "string") {
          handler({ mindId: data.mindId, relPath: data.relPath, content: data.content });
        }
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
  subscribeFilesChanged: (handler) => {
    const cancel = Events.On("workspace.files.changed", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        handler(ev.data as { mindId?: string });
      } else {
        handler({});
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
  subscribeFilesDropped: (handler) => {
    const cancel = Events.On("editor.filesDropped", (ev: { data?: unknown }) => {
      if (ev?.data && typeof ev.data === "object") {
        const data = ev.data as {
          windowId?: string;
          x?: number;
          y?: number;
          links?: string[];
          error?: string;
        };
        if (data.windowId && Array.isArray(data.links)) {
          handler({
            windowId: data.windowId,
            x: typeof data.x === "number" ? data.x : 0,
            y: typeof data.y === "number" ? data.y : 0,
            links: data.links,
            error: data.error,
          });
        }
      }
    });
    return () => {
      if (typeof cancel === "function") {
        cancel();
      }
    };
  },
};

const rootEl = document.getElementById("root");
if (!rootEl) {
  throw new Error("Fatal UI bootstrap error: #root element missing");
}

const codeBlockRegistry = createDefaultCodeBlockRegistry();
const pluginRegistry = new PluginRegistry(codeBlockRegistry);
registerGlobalErrorHandlers(window);

createRoot(rootEl).render(
  <StrictMode>
    <ErrorBoundary>
      <App
        gateway={wailsSystemGateway}
        workspaceGateway={wailsWorkspaceGateway}
        pluginRegistry={pluginRegistry}
        codeBlockRegistry={codeBlockRegistry}
      />
    </ErrorBoundary>
  </StrictMode>,
);
