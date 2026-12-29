import { useEffect, useState, type ReactNode } from "react";
import { ThemeIcon } from "../theme";
import { ColorPickerPopover } from "./ColorPickerPopover";
import type { TimeFormat } from "./dateHelpers";
import type { EventSortOrder } from "./types";

export type { EventSortOrder, TimeFormat };
export type EventTimeRoundingMinutes = 0 | 5 | 10 | 15 | 30 | 60;
export type ThemeMode = "system" | "dark" | "light";

export function resolveThemeMode(mode: ThemeMode): "dark" | "light" {
  if (mode === "light") return "light";
  if (mode === "dark") return "dark";
  if (typeof window !== "undefined" && typeof window.matchMedia === "function") {
    return window.matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
  }
  return "dark";
}

export interface FontSizePreferences {
  tabs: number;
  document: number;
  codeBlock: number;
  system: number;
  statusBar: number;
}

export interface UserPreferences {
  eventTimeRounding: EventTimeRoundingMinutes;
  timeFormat: TimeFormat;
  noteEventsSortOrder: EventSortOrder;
  dailyNoteSortOrder: EventSortOrder;
  eventCardMaxLines: number;
  showLineNumbers: boolean;
  themeMode: ThemeMode;
  linkColor: string;
  fontSizes: FontSizePreferences;
  externalAppOverrides?: Record<string, string>;
}

export const DEFAULT_PREFERENCES: UserPreferences = {
  eventTimeRounding: 0,
  timeFormat: "24h",
  noteEventsSortOrder: "newest",
  dailyNoteSortOrder: "oldest",
  eventCardMaxLines: 20,
  showLineNumbers: false,
  themeMode: "system",
  linkColor: "#61afef",
  fontSizes: {
    tabs: 12,
    document: 15,
    codeBlock: 13,
    system: 13,
    statusBar: 11,
  },
};

const EXTERNAL_APP_CATEGORIES: Array<{ key: string; label: string }> = [
  { key: "powerpoint", label: "PowerPoint (.pptx, .ppt)" },
  { key: "word", label: "Word (.docx, .doc)" },
  { key: "excel", label: "Excel (.xlsx, .xls, .csv)" },
  { key: "pdf", label: "PDF (.pdf)" },
  { key: "images", label: "Images (.png, .jpg, .gif, .webp)" },
  { key: "audio", label: "Audio (.flac, .wav, .mp3, .m4a, .opus)" },
  { key: "html", label: "HTML (.html, .htm)" },
];

export const LINK_COLOR_PRESETS: Array<{ label: string; value: string }> = [
  { label: "Blue", value: "#61afef" },
  { label: "Purple", value: "#a882ff" },
  { label: "Cyan", value: "#56b6c2" },
  { label: "Green", value: "#98c379" },
  { label: "Orange", value: "#d19a66" },
  { label: "Pink", value: "#e06c75" },
  { label: "Gold", value: "#e5c07b" },
];

const PREFS_STORAGE_KEY = "braindump.preferences";

function clampFontSize(val: unknown, fallback: number): number {
  const n = Number(val);
  if (!Number.isFinite(n)) return fallback;
  return Math.min(24, Math.max(10, Math.round(n)));
}

function clampEventCardMaxLines(val: unknown, fallback: number): number {
  const n = Number(val);
  if (!Number.isFinite(n)) return fallback;
  return Math.min(200, Math.max(3, Math.round(n)));
}

export function loadPreferences(): UserPreferences {
  try {
    const raw = globalThis.localStorage?.getItem(PREFS_STORAGE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw) as Partial<UserPreferences>;
      const rounding = Number(parsed.eventTimeRounding);
      return {
        eventTimeRounding: ([0, 5, 10, 15, 30, 60].includes(rounding)
          ? rounding
          : DEFAULT_PREFERENCES.eventTimeRounding) as EventTimeRoundingMinutes,
        timeFormat: parsed.timeFormat === "12h" ? "12h" : "24h",
        noteEventsSortOrder: parsed.noteEventsSortOrder === "oldest" ? "oldest" : "newest",
        dailyNoteSortOrder: parsed.dailyNoteSortOrder === "newest" ? "newest" : "oldest",
        eventCardMaxLines: clampEventCardMaxLines(
          parsed.eventCardMaxLines,
          DEFAULT_PREFERENCES.eventCardMaxLines,
        ),
        showLineNumbers: Boolean(parsed.showLineNumbers),
        themeMode:
          parsed.themeMode === "light" || parsed.themeMode === "dark" || parsed.themeMode === "system"
            ? parsed.themeMode
            : DEFAULT_PREFERENCES.themeMode,
        linkColor:
          typeof parsed.linkColor === "string" && /^#[0-9a-fA-F]{6}$/.test(parsed.linkColor)
            ? parsed.linkColor
            : DEFAULT_PREFERENCES.linkColor,
        fontSizes: {
          tabs: clampFontSize(parsed.fontSizes?.tabs, DEFAULT_PREFERENCES.fontSizes.tabs),
          document: clampFontSize(
            parsed.fontSizes?.document,
            DEFAULT_PREFERENCES.fontSizes.document,
          ),
          codeBlock: clampFontSize(
            parsed.fontSizes?.codeBlock,
            DEFAULT_PREFERENCES.fontSizes.codeBlock,
          ),
          system: clampFontSize(
            parsed.fontSizes?.system ??
              (parsed.fontSizes as { popups?: unknown } | undefined)?.popups,
            DEFAULT_PREFERENCES.fontSizes.system,
          ),
          statusBar: clampFontSize(
            parsed.fontSizes?.statusBar,
            DEFAULT_PREFERENCES.fontSizes.statusBar,
          ),
        },
        externalAppOverrides:
          parsed.externalAppOverrides && typeof parsed.externalAppOverrides === "object"
            ? Object.fromEntries(
                Object.entries(parsed.externalAppOverrides).filter(
                  (entry): entry is [string, string] =>
                    typeof entry[0] === "string" && typeof entry[1] === "string" && entry[1].trim() !== "",
                ),
              )
            : undefined,
      };
    }
    // Migrate legacy individual keys if present
    const legacyLineNums = globalThis.localStorage?.getItem("braindump.showLineNumbers") === "true";
    const legacyRoundingRaw = Number(
      globalThis.localStorage?.getItem("braindump.eventTimeRounding") ?? "0",
    );
    const legacyRounding = ([0, 5, 10, 15, 30, 60].includes(legacyRoundingRaw)
      ? legacyRoundingRaw
      : 0) as EventTimeRoundingMinutes;
    return {
      ...DEFAULT_PREFERENCES,
      showLineNumbers: legacyLineNums,
      eventTimeRounding: legacyRounding,
    };
  } catch {
    return DEFAULT_PREFERENCES;
  }
}

export function savePreferences(prefs: UserPreferences): void {
  try {
    globalThis.localStorage?.setItem(PREFS_STORAGE_KEY, JSON.stringify(prefs));
  } catch {
    // ignore storage failures in restricted contexts
  }
}

export function applyPreferencesToDocument(prefs: UserPreferences): void {
  if (typeof document === "undefined") return;
  const root = document.documentElement;
  const effectiveTheme = resolveThemeMode(prefs.themeMode);
  root.dataset.theme = effectiveTheme;
  root.dataset.timeFormat = prefs.timeFormat;
  root.style.colorScheme = effectiveTheme;
  root.style.setProperty("--bd-font-size-tabs", `${prefs.fontSizes.tabs}px`);
  root.style.setProperty("--bd-font-size-document", `${prefs.fontSizes.document}px`);
  root.style.setProperty("--bd-font-size-code", `${prefs.fontSizes.codeBlock}px`);
  root.style.setProperty("--bd-font-size-system", `${prefs.fontSizes.system}px`);
  root.style.setProperty("--bd-font-size-status", `${prefs.fontSizes.statusBar}px`);
  root.style.setProperty("--bd-link-color", prefs.linkColor);
  root.style.setProperty("--bd-event-card-max-lines", String(prefs.eventCardMaxLines));

  const isLight = effectiveTheme === "light";
  root.style.setProperty("--bd-bg-app", isLight ? "#ffffff" : "#181a1f");
  root.style.setProperty("--bd-bg-rail", isLight ? "#e2e8f0" : "#111317");
  root.style.setProperty("--bd-bg-surface", isLight ? "#f1f5f9" : "#14161a");
  root.style.setProperty("--bd-bg-elevated", isLight ? "#f8fafc" : "#21252b");
  root.style.setProperty("--bd-bg-panel", isLight ? "#ffffff" : "#21252b");
  root.style.setProperty("--bd-bg-control", isLight ? "#e2e8f0" : "#2c313c");
  root.style.setProperty("--bd-bg-hover", isLight ? "#eef2f6" : "#252932");
  root.style.setProperty("--bd-bg-active", isLight ? "#dbeafe" : "#2c313c");
  root.style.setProperty("--bd-bg-code", isLight ? "#f1f5f9" : "#111317");
  root.style.setProperty("--bd-border", isLight ? "#cbd5e1" : "#282c34");
  root.style.setProperty("--bd-border-strong", isLight ? "#94a3b8" : "#3e4451");
  root.style.setProperty("--bd-text-strong", isLight ? "#0f172a" : "#ffffff");
  root.style.setProperty("--bd-text", isLight ? "#1e293b" : "#dcdfe4");
  root.style.setProperty("--bd-text-muted", isLight ? "#475569" : "#9da5b4");
  root.style.setProperty("--bd-text-faint", isLight ? "#64748b" : "#5c6370");
  root.style.setProperty("--bd-pill-bg", isLight ? "#e2e8f0" : "#2c313c");
  root.style.setProperty("--bd-pill-text", isLight ? "#92400e" : "#e5c07b");
  root.style.setProperty("--bd-pill-cat-bg", isLight ? "#f3e8ff" : "#3b2842");
  root.style.setProperty("--bd-pill-cat-text", isLight ? "#6b21a8" : "#c678dd");
  root.style.setProperty("--bd-pill-prio-bg", isLight ? "#fee2e2" : "#3e2723");
  root.style.setProperty("--bd-pill-prio-text", isLight ? "#991b1b" : "#e06c75");
  root.style.setProperty("--bd-danger-bg", isLight ? "#fef2f2" : "#3b1f24");
  root.style.setProperty("--bd-danger-border", isLight ? "#dc2626" : "#e06c75");
  root.style.setProperty("--bd-danger-text", isLight ? "#991b1b" : "#f4b6bc");
  root.style.setProperty("--bd-todo-group-text", isLight ? "#7e22ce" : "#c678dd");
  root.style.setProperty("--bd-btn-primary-bg", isLight ? "#2563eb" : prefs.linkColor);
  root.style.setProperty("--bd-btn-primary-text", isLight ? "#ffffff" : "#111317");
  root.style.setProperty("--bd-success-bg", isLight ? "#dcfce7" : "#1f3a2d");
  root.style.setProperty("--bd-success-border", isLight ? "#16a34a" : "#98c379");
  root.style.setProperty("--bd-success-text", isLight ? "#15803d" : "#98c379");
  root.style.setProperty("--bd-warning-bg", isLight ? "#fef3c7" : "#2c251d");
  root.style.setProperty("--bd-warning-border", isLight ? "#d97706" : "#5c4729");
  root.style.setProperty("--bd-info-bg", isLight ? "#dbeafe" : "#1b2b3d");
  root.style.setProperty("--bd-info-border", isLight ? "#2563eb" : "#61afef");
  root.style.setProperty("--bd-info-text", isLight ? "#1d4ed8" : "#61afef");
  root.style.setProperty("--bd-warning-text", isLight ? "#b45309" : "#e5c07b");
  root.style.setProperty("--bd-token-keyword", isLight ? "#7c3aed" : "#c678dd");
  root.style.setProperty("--bd-token-string", isLight ? "#15803d" : "#98c379");
  root.style.setProperty("--bd-token-comment", isLight ? "#64748b" : "#5c6370");
  root.style.setProperty("--bd-token-number", isLight ? "#c2410c" : "#d19a66");
}

export function roundDateToMinutes(date: Date, minutes: EventTimeRoundingMinutes): Date {
  if (minutes <= 0) {
    return new Date(date.getTime());
  }
  const intervalMs = minutes * 60_000;
  return new Date(Math.round(date.getTime() / intervalMs) * intervalMs);
}

export interface SemanticModelInfo {
  id: string;
  name: string;
  description: string;
  dimensions: number;
  sizeMb: number;
  installed: boolean;
  active: boolean;
}

export interface SemanticSearchStatus {
  activeModelId: string;
  modelsDir: string;
  indexing?: boolean;
  models: SemanticModelInfo[];
}

export interface WhisperModelStatus {
  id: string;
  name: string;
  description: string;
  filename: string;
  installed: boolean;
  active: boolean;
}

export interface AIProfile {
  id: string;
  name: string;
  provider: string;
  endpoint: string;
  model: string;
  hasSavedApiKey: boolean;
}

export interface AISettings {
  aiProfileId?: string;
  provider: string;
  endpoint: string;
  model: string;
  hasSavedApiKey: boolean;
}

const AI_ASSISTANT_DEFAULT_MODELS: Record<string, string> = {
  ollama: "llama3.2",
  gemini: "gemini-3.5-flash-lite",
  openai: "gpt-4o-mini",
  anthropic: "claude-sonnet-4-5",
};

const AI_ASSISTANT_MODEL_SUGGESTIONS: Record<string, string[]> = {
  ollama: ["llama3.2", "qwen2.5", "mistral"],
  gemini: ["gemini-3.5-flash-lite", "gemini-2.5-pro", "gemini-2.5-flash"],
  openai: ["gpt-4o-mini", "gpt-4o"],
  anthropic: ["claude-sonnet-4-5", "claude-3-5-haiku-latest"],
};

const AI_ASSISTANT_DEFAULT_ENDPOINTS: Record<string, string> = {
  ollama: "http://127.0.0.1:11434/v1",
  gemini: "https://generativelanguage.googleapis.com",
  openai: "https://api.openai.com/v1",
  anthropic: "https://api.anthropic.com",
};

export interface STTStatus {
  sttProvider: string;
  sttModel?: string;
  defaultSttModel?: string;
  embeddedWhisper?: boolean;
  whisperBin: string;
  whisperBinDetected: string;
  whisperModel: string;
  modelsDir: string;
  hasSavedApiKey: boolean;
  models: WhisperModelStatus[];
}

const CLOUD_STT_MODEL_SUGGESTIONS: Record<string, string[]> = {
  gemini: ["gemini-3.5-flash-lite", "gemini-2.5-pro", "gemini-2.5-flash"],
  deepgram: ["nova-2", "nova-3"],
  openai: ["whisper-1", "gpt-4o-transcribe"],
};

export interface AudioProcessingSettings {
  echoCancellation: boolean;
  residualEchoSuppression: boolean;
  silenceTimeoutMinutes?: number;
  maxDurationMinutes?: number;
}

export type CanonicalSettingsGroupId =
  | "global-general"
  | "global-ai"
  | "mind-general"
  | "mind-accent-color"
  | "mind-ai"
  | "mind-audio"
  | "mind-external-apps"
  | "mind-sync";

export type SettingsGroupId =
  | CanonicalSettingsGroupId
  | "global-minds-folder"
  | "global-theme"
  | "general"
  | "appearance"
  | "sync"
  | "ai";

function normalizeSettingsGroup(group?: SettingsGroupId): CanonicalSettingsGroupId {
  switch (group) {
    case "global-minds-folder":
    case "global-theme":
      return "global-general";
    case "general":
    case "appearance":
    case "mind-accent-color":
      return "mind-general";
    case "sync":
      return "mind-sync";
    case "ai":
      return "mind-ai";
    case "global-general":
    case "global-ai":
    case "mind-general":
    case "mind-ai":
    case "mind-audio":
    case "mind-external-apps":
    case "mind-sync":
      return group;
    default:
      return "global-general";
  }
}

export interface InstalledApp {
  name: string;
  path: string;
}

export interface PreferencesModalProps {
  isOpen: boolean;
  initialGroup?: SettingsGroupId;
  activeMindName?: string;
  preferences: UserPreferences;
  onChangePreferences: (next: UserPreferences) => void;
  onOpenSyncSettings?: () => void;
  renderSyncPanel?: () => ReactNode;
  semanticStatus?: SemanticSearchStatus | null;
  onInstallSemanticModel?: (modelId: string) => Promise<void>;
  onSelectSemanticModel?: (modelId: string) => Promise<void>;
  onRemoveSemanticModel?: (modelId: string) => Promise<void>;
  onRebuildSemanticIndex?: () => Promise<void>;
  sttStatus?: STTStatus | null;
  onSaveSTTSettings?: (sttProvider: string, apiKey: string, sttModel: string) => Promise<void>;
  aiSettings?: AISettings | null;
  onSaveAISettings?: (next: AISettings, apiKey: string) => Promise<void>;
  aiProfiles?: AIProfile[];
  onSaveAIProfile?: (profile: AIProfile, apiKey: string) => Promise<AIProfile>;
  onDeleteAIProfile?: (profileId: string) => Promise<void>;
  onSelectMindAIProfile?: (profileId: string) => Promise<void>;
  onInstallWhisperModel?: (modelId: string) => Promise<void>;
  onSelectWhisperModel?: (modelId: string) => Promise<void>;
  onRemoveWhisperModel?: (modelId: string) => Promise<void>;
  audioSettings?: AudioProcessingSettings | null;
  onSaveAudioSettings?: (next: AudioProcessingSettings) => Promise<void>;
  mindsDir?: string;
  hasExistingMinds?: boolean;
  onBrowseMindsDir?: () => Promise<string | null>;
  onChangeMindsDir?: (newDir: string, moveExisting: boolean) => Promise<void>;
  onBrowseExternalApp?: (categoryLabel: string) => Promise<string | null>;
  onListInstalledApps?: () => Promise<InstalledApp[]>;
  onClose: () => void;
}

const FIELD_STYLE = {
  background: "var(--bd-bg-app, #181a1f)",
  color: "var(--bd-text, #dcdfe4)",
  border: "1px solid var(--bd-border-strong, #3e4451)",
  borderRadius: "4px",
  padding: "6px 8px",
  fontSize: "inherit",
} as const;

const NUMBER_FIELD_STYLE = {
  ...FIELD_STYLE,
  padding: "4px 6px",
} as const;

export function PreferencesModal({
  isOpen,
  initialGroup,
  activeMindName,
  preferences,
  onChangePreferences,
  onOpenSyncSettings,
  renderSyncPanel,
  semanticStatus,
  onInstallSemanticModel,
  onSelectSemanticModel,
  onRemoveSemanticModel,
  onRebuildSemanticIndex,
  sttStatus,
  onSaveSTTSettings,
  aiSettings,
  onSaveAISettings,
  aiProfiles,
  onSaveAIProfile,
  onDeleteAIProfile,
  onSelectMindAIProfile,
  onInstallWhisperModel,
  onSelectWhisperModel,
  onRemoveWhisperModel,
  audioSettings,
  onSaveAudioSettings,
  mindsDir,
  hasExistingMinds = false,
  onBrowseMindsDir,
  onChangeMindsDir,
  onBrowseExternalApp,
  onListInstalledApps,
  onClose,
}: PreferencesModalProps) {
  const [activeGroup, setActiveGroup] = useState<CanonicalSettingsGroupId>(() =>
    normalizeSettingsGroup(initialGroup),
  );
  const [busyModelId, setBusyModelId] = useState<string | null>(null);
  const [semanticError, setSemanticError] = useState<string | null>(null);
  const [busyWhisperId, setBusyWhisperId] = useState<string | null>(null);
  const [sttError, setSttError] = useState<string | null>(null);
  const [sttApiKey, setSttApiKey] = useState("");
  const [sttModelDraft, setSttModelDraft] = useState(sttStatus?.sttModel ?? "");

  const [aiProviderDraft, setAiProviderDraft] = useState(aiSettings?.provider || "ollama");
  const [aiModelDraft, setAiModelDraft] = useState(aiSettings?.model ?? "");
  const [aiEndpointDraft, setAiEndpointDraft] = useState(aiSettings?.endpoint ?? "");
  const [aiApiKey, setAiApiKey] = useState("");
  const [aiBusy, setAiBusy] = useState(false);
  const [aiError, setAiError] = useState<string | null>(null);

  const [editingProfileId, setEditingProfileId] = useState<string | null>(null);
  const [profileFormOpen, setProfileFormOpen] = useState(false);
  const [profileNameDraft, setProfileNameDraft] = useState("");
  const [profileProviderDraft, setProfileProviderDraft] = useState("gemini");
  const [profileModelDraft, setProfileModelDraft] = useState(AI_ASSISTANT_DEFAULT_MODELS.gemini ?? "");
  const [profileEndpointDraft, setProfileEndpointDraft] = useState("");
  const [profileApiKeyDraft, setProfileApiKeyDraft] = useState("");
  const [profileHasSavedKey, setProfileHasSavedKey] = useState(false);
  const [profileBusy, setProfileBusy] = useState(false);
  const [profileError, setProfileError] = useState<string | null>(null);

  const [installedApps, setInstalledApps] = useState<InstalledApp[]>([]);

  useEffect(() => {
    if (!isOpen || !onListInstalledApps) return;
    let cancelled = false;
    onListInstalledApps()
      .then((apps) => {
        if (!cancelled && Array.isArray(apps)) {
          setInstalledApps(apps);
        }
      })
      .catch(() => {
        // Keep manual/browse fallback if discovery fails
      });
    return () => {
      cancelled = true;
    };
  }, [isOpen, onListInstalledApps]);

  useEffect(() => {
    setSttModelDraft(sttStatus?.sttModel ?? "");
  }, [sttStatus?.sttProvider, sttStatus?.sttModel]);

  useEffect(() => {
    if (!aiSettings) return;
    setAiProviderDraft(aiSettings.provider || "ollama");
    setAiModelDraft(aiSettings.model ?? "");
    setAiEndpointDraft(aiSettings.endpoint ?? "");
  }, [aiSettings?.provider, aiSettings?.model, aiSettings?.endpoint, aiSettings]);
  const [draftMindsDir, setDraftMindsDir] = useState(mindsDir ?? "");
  const [pendingMindsDir, setPendingMindsDir] = useState<string | null>(null);
  const [mindsDirBusy, setMindsDirBusy] = useState(false);
  const [mindsDirError, setMindsDirError] = useState<string | null>(null);

  const runModelAction = async (modelId: string, action: () => Promise<void>) => {
    setSemanticError(null);
    setBusyModelId(modelId);
    try {
      await action();
    } catch (err) {
      setSemanticError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyModelId(null);
    }
  };

  const runWhisperAction = async (modelId: string, action: () => Promise<void>) => {
    setSttError(null);
    setBusyWhisperId(modelId);
    try {
      await action();
    } catch (err) {
      setSttError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyWhisperId(null);
    }
  };

  useEffect(() => {
    if (isOpen) {
      setActiveGroup(normalizeSettingsGroup(initialGroup));
      setDraftMindsDir(mindsDir ?? "");
      setPendingMindsDir(null);
      setMindsDirError(null);
      setProfileFormOpen(false);
      setEditingProfileId(null);
      setProfileError(null);
    }
  }, [isOpen, initialGroup, mindsDir]);

  useEffect(() => {
    if (!isOpen) return undefined;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        onClose();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [isOpen, onClose]);

  const globalGroups: Array<{ id: CanonicalSettingsGroupId; label: string }> = [
    { id: "global-general", label: "General" },
  ];
  if (onSaveAIProfile || aiProfiles !== undefined) {
    globalGroups.push({ id: "global-ai", label: "AI Configuration" });
  }

  const mindGroups: Array<{ id: CanonicalSettingsGroupId; label: string }> = [
    { id: "mind-general", label: "Appearance" },
  ];
  if (semanticStatus || sttStatus || aiSettings || onSelectMindAIProfile) {
    mindGroups.push({ id: "mind-ai", label: "AI" });
  }
  if (audioSettings) {
    mindGroups.push({ id: "mind-audio", label: "Audio" });
  }
  mindGroups.push({ id: "mind-external-apps", label: "External Apps" });
  if (renderSyncPanel || onOpenSyncSettings) {
    mindGroups.push({ id: "mind-sync", label: "Sync" });
  }

  const allGroups = [...globalGroups, ...mindGroups];
  const resolvedGroup: CanonicalSettingsGroupId = allGroups.some((g) => g.id === activeGroup)
    ? activeGroup
    : "global-general";

  if (!isOpen) {
    return null;
  }

  const updateFontSize = (key: keyof FontSizePreferences, raw: string) => {
    const nextSize = clampFontSize(raw, preferences.fontSizes[key]);
    onChangePreferences({
      ...preferences,
      fontSizes: {
        ...preferences.fontSizes,
        [key]: nextSize,
      },
    });
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="Preferences"
      style={{
        position: "fixed",
        inset: 0,
        background: "rgba(0, 0, 0, 0.55)",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        zIndex: 1000,
      }}
      onClick={onClose}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        style={{
          width: "min(820px, 94vw)",
          height: "min(740px, 92vh)",
          background: "var(--bd-bg-elevated, #21252b)",
          border: "1px solid var(--bd-border-strong, #3e4451)",
          borderRadius: "8px",
          color: "var(--bd-text, #dcdfe4)",
          fontSize: "var(--bd-font-size-system, 13px)",
          display: "flex",
          flexDirection: "column",
          overflow: "hidden",
        }}
      >
        <div
          style={{
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
            padding: "14px 16px",
            borderBottom: "1px solid var(--bd-border, #282c34)",
            flexShrink: 0,
          }}
        >
          <h2
            style={{
              margin: 0,
              fontSize: "1.1em",
              fontWeight: 600,
              display: "flex",
              alignItems: "center",
              gap: "8px",
            }}
          >
            <ThemeIcon name="settings" size={16} />
            Preferences
          </h2>
          <button
            type="button"
            aria-label="Close Preferences"
            onClick={onClose}
            style={{
              background: "transparent",
              border: "none",
              color: "var(--bd-text-muted, #9da5b4)",
              cursor: "pointer",
              display: "inline-flex",
              alignItems: "center",
            }}
          >
            <ThemeIcon name="close" size={16} />
          </button>
        </div>

        <div style={{ flex: 1, minHeight: 0, display: "flex" }}>
          <div
            role="tablist"
            aria-orientation="vertical"
            aria-label="Settings sections"
            style={{
              width: "188px",
              flexShrink: 0,
              background: "var(--bd-bg-surface, #1e222a)",
              borderRight: "1px solid var(--bd-border, #282c34)",
              padding: "10px 8px",
              display: "flex",
              flexDirection: "column",
              gap: "4px",
              overflowY: "auto",
            }}
          >
            <div
              style={{
                padding: "4px 10px 2px",
                fontSize: "10px",
                fontWeight: 700,
                letterSpacing: "0.06em",
                textTransform: "uppercase",
                color: "var(--bd-text-faint, #5c6370)",
              }}
            >
              Global
            </div>
            {globalGroups.map((group) => {
              const selected = resolvedGroup === group.id;
              return (
                <button
                  key={group.id}
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  onClick={() => setActiveGroup(group.id)}
                  style={{
                    textAlign: "left",
                    padding: "7px 10px",
                    borderRadius: "5px",
                    border: "none",
                    borderLeft: selected
                      ? "3px solid var(--bd-link-color, #61afef)"
                      : "3px solid transparent",
                    background: selected ? "var(--bd-bg-active, #2c313c)" : "transparent",
                    color: selected
                      ? "var(--bd-text-strong, #ffffff)"
                      : "var(--bd-text-muted, #9da5b4)",
                    fontWeight: selected ? 600 : 500,
                    cursor: "pointer",
                    fontSize: "inherit",
                  }}
                >
                  {group.label}
                </button>
              );
            })}

            <div
              style={{
                marginTop: "10px",
                padding: "8px 10px 2px",
                borderTop: "1px solid var(--bd-border, #282c34)",
                fontSize: "10px",
                fontWeight: 700,
                letterSpacing: "0.06em",
                textTransform: "uppercase",
                color: "var(--bd-text-faint, #5c6370)",
                overflow: "hidden",
                textOverflow: "ellipsis",
                whiteSpace: "nowrap",
              }}
              title={activeMindName ? `Mind: ${activeMindName}` : "Mind"}
            >
              {activeMindName ? `Mind — ${activeMindName}` : "Mind"}
            </div>
            {mindGroups.map((group) => {
              const selected = resolvedGroup === group.id;
              return (
                <button
                  key={group.id}
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  onClick={() => setActiveGroup(group.id)}
                  style={{
                    textAlign: "left",
                    padding: "7px 10px",
                    borderRadius: "5px",
                    border: "none",
                    borderLeft: selected
                      ? "3px solid var(--bd-link-color, #61afef)"
                      : "3px solid transparent",
                    background: selected ? "var(--bd-bg-active, #2c313c)" : "transparent",
                    color: selected
                      ? "var(--bd-text-strong, #ffffff)"
                      : "var(--bd-text-muted, #9da5b4)",
                    fontWeight: selected ? 600 : 500,
                    cursor: "pointer",
                    fontSize: "inherit",
                  }}
                >
                  {group.label}
                </button>
              );
            })}
          </div>

          <div
            role="tabpanel"
            aria-label={allGroups.find((g) => g.id === resolvedGroup)?.label ?? "Minds Folder"}
            style={{
              flex: 1,
              minWidth: 0,
              overflowY: "auto",
              padding: "16px",
              display: "flex",
              flexDirection: "column",
              gap: "14px",
            }}
          >
            {resolvedGroup === "global-general" && (
              <>
                {onChangeMindsDir ? (
                  <div style={{ display: "flex", flexDirection: "column", gap: "6px" }}>
                    <label htmlFor="pref-minds-folder" style={{ fontWeight: 600 }}>
                      Minds folder
                    </label>
                    <div style={{ display: "flex", gap: "6px", alignItems: "center" }}>
                      <input
                        id="pref-minds-folder"
                        aria-label="Minds folder"
                        type="text"
                        value={draftMindsDir}
                        onChange={(e) => setDraftMindsDir(e.target.value)}
                        style={{ ...FIELD_STYLE, flex: 1, minWidth: 0 }}
                      />
                      {onBrowseMindsDir && (
                        <button
                          type="button"
                          aria-label="Browse Minds Folder"
                          disabled={mindsDirBusy}
                          onClick={() => {
                            void (async () => {
                              const picked = await onBrowseMindsDir();
                              if (!picked || picked.trim() === "" || picked.trim() === (mindsDir ?? "")) {
                                return;
                              }
                              const nextDir = picked.trim();
                              setDraftMindsDir(nextDir);
                              setMindsDirError(null);
                              if (hasExistingMinds) {
                                setPendingMindsDir(nextDir);
                              } else {
                                setMindsDirBusy(true);
                                try {
                                  await onChangeMindsDir(nextDir, false);
                                } catch (err) {
                                  setMindsDirError(err instanceof Error ? err.message : String(err));
                                } finally {
                                  setMindsDirBusy(false);
                                }
                              }
                            })();
                          }}
                          style={{
                            background: "var(--bd-bg-control, #2c313c)",
                            color: "var(--bd-text, #dcdfe4)",
                            border: "1px solid var(--bd-border-strong, #3e4451)",
                            borderRadius: "4px",
                            padding: "6px 10px",
                            cursor: "pointer",
                            fontSize: "inherit",
                            flexShrink: 0,
                          }}
                        >
                          Browse...
                        </button>
                      )}
                      {draftMindsDir.trim() !== "" && draftMindsDir.trim() !== (mindsDir ?? "") && !pendingMindsDir && (
                        <button
                          type="button"
                          disabled={mindsDirBusy}
                          onClick={() => {
                            const nextDir = draftMindsDir.trim();
                            setMindsDirError(null);
                            if (hasExistingMinds) {
                              setPendingMindsDir(nextDir);
                            } else {
                              setMindsDirBusy(true);
                              void onChangeMindsDir(nextDir, false)
                                .catch((err) => setMindsDirError(err instanceof Error ? err.message : String(err)))
                                .finally(() => setMindsDirBusy(false));
                            }
                          }}
                          style={{
                            background: "var(--bd-btn-primary-bg, #61afef)",
                            color: "var(--bd-btn-primary-text, #181a1f)",
                            border: "none",
                            borderRadius: "4px",
                            padding: "6px 10px",
                            fontWeight: 600,
                            cursor: "pointer",
                            fontSize: "inherit",
                            flexShrink: 0,
                          }}
                        >
                          Apply
                        </button>
                      )}
                    </div>
                    {pendingMindsDir && (
                      <div
                        role="alertdialog"
                        aria-label="Move existing Minds"
                        style={{
                          padding: "10px 12px",
                          borderRadius: "6px",
                          background: "var(--bd-bg-app, #181a1f)",
                          border: "1px solid var(--bd-border-strong, #3e4451)",
                          display: "flex",
                          flexDirection: "column",
                          gap: "8px",
                        }}
                      >
                        <div style={{ fontSize: "12px" }}>
                          Move existing Minds into <strong>{pendingMindsDir}</strong>?
                        </div>
                        <div style={{ display: "flex", gap: "8px", flexWrap: "wrap" }}>
                          <button
                            type="button"
                            disabled={mindsDirBusy}
                            onClick={() => {
                              setMindsDirBusy(true);
                              setMindsDirError(null);
                              void onChangeMindsDir(pendingMindsDir, true)
                                .then(() => setPendingMindsDir(null))
                                .catch((err) => setMindsDirError(err instanceof Error ? err.message : String(err)))
                                .finally(() => setMindsDirBusy(false));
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
                            Move Existing Minds
                          </button>
                          <button
                            type="button"
                            disabled={mindsDirBusy}
                            onClick={() => {
                              setMindsDirBusy(true);
                              setMindsDirError(null);
                              void onChangeMindsDir(pendingMindsDir, false)
                                .then(() => setPendingMindsDir(null))
                                .catch((err) => setMindsDirError(err instanceof Error ? err.message : String(err)))
                                .finally(() => setMindsDirBusy(false));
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
                            Keep Where They Are
                          </button>
                          <button
                            type="button"
                            disabled={mindsDirBusy}
                            onClick={() => {
                              setPendingMindsDir(null);
                              setDraftMindsDir(mindsDir ?? "");
                            }}
                            style={{
                              background: "transparent",
                              color: "var(--bd-text-muted, #9da5b4)",
                              border: "1px solid var(--bd-border-strong, #3e4451)",
                              borderRadius: "4px",
                              padding: "5px 10px",
                              cursor: "pointer",
                              fontSize: "12px",
                            }}
                          >
                            Cancel
                          </button>
                        </div>
                      </div>
                    )}
                    {mindsDirError && (
                      <div style={{ color: "var(--bd-danger-text, #e06c75)", fontSize: "12px" }}>
                        {mindsDirError}
                      </div>
                    )}
                  </div>
                ) : (
                  <div style={{ color: "var(--bd-text-muted, #9da5b4)", fontSize: "12px" }}>
                    Minds folder{mindsDir ? `: ${mindsDir}` : " is managed by the host workspace."}
                  </div>
                )}

                <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                  <span style={{ fontWeight: 600 }}>Theme mode</span>
                  <select
                    aria-label="Theme mode"
                    value={preferences.themeMode}
                    onChange={(e) => {
                      const v = e.target.value;
                      onChangePreferences({
                        ...preferences,
                        themeMode: v === "light" || v === "dark" ? v : "system",
                      });
                    }}
                    style={FIELD_STYLE}
                  >
                    <option value="system">System (Auto)</option>
                    <option value="dark">Dark</option>
                    <option value="light">Light</option>
                  </select>
                </label>
              </>
            )}

            {resolvedGroup === "global-ai" && (
              <div style={{ display: "flex", flexDirection: "column", gap: "12px" }}>
                <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: "8px" }}>
                  <div>
                    <div style={{ fontWeight: 600 }}>AI Configurations</div>
                    <div style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
                      Configure multiple AI accounts (e.g. Work Gemini, Personal Gemini, Claude) and assign them per Mind.
                    </div>
                  </div>
                  {onSaveAIProfile && !profileFormOpen && (
                    <button
                      type="button"
                      onClick={() => {
                        setEditingProfileId(null);
                        setProfileNameDraft("");
                        setProfileProviderDraft("gemini");
                        setProfileModelDraft(AI_ASSISTANT_DEFAULT_MODELS.gemini ?? "");
                        setProfileEndpointDraft("");
                        setProfileApiKeyDraft("");
                        setProfileHasSavedKey(false);
                        setProfileError(null);
                        setProfileFormOpen(true);
                      }}
                      style={{
                        background: "var(--bd-btn-primary-bg, #61afef)",
                        color: "var(--bd-btn-primary-text, #181a1f)",
                        border: "none",
                        borderRadius: "4px",
                        padding: "6px 10px",
                        fontWeight: 600,
                        cursor: "pointer",
                        fontSize: "12px",
                        flexShrink: 0,
                      }}
                    >
                      Add AI Configuration
                    </button>
                  )}
                </div>

                {profileError && (
                  <div role="alert" style={{ fontSize: "12px", color: "var(--bd-danger-text, #e06c75)" }}>
                    {profileError}
                  </div>
                )}

                {profileFormOpen && onSaveAIProfile && (
                  <div
                    style={{
                      display: "grid",
                      gap: "10px",
                      padding: "12px",
                      borderRadius: "6px",
                      border: "1px solid var(--bd-border-strong, #3e4451)",
                      background: "var(--bd-bg-app, #181a1f)",
                    }}
                  >
                    <div style={{ fontWeight: 600 }}>
                      {editingProfileId ? "Edit AI Configuration" : "New AI Configuration"}
                    </div>
                    <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                      <span style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
                        Name
                      </span>
                      <input
                        type="text"
                        aria-label="AI Configuration Name"
                        placeholder="e.g. Work Gemini, Personal Claude"
                        value={profileNameDraft}
                        onChange={(e) => setProfileNameDraft(e.target.value)}
                        style={FIELD_STYLE}
                      />
                    </label>
                    <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                      <span style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
                        Provider
                      </span>
                      <select
                        aria-label="AI Configuration Provider"
                        value={profileProviderDraft}
                        disabled={profileBusy}
                        onChange={(e) => {
                          const nextProvider = e.target.value;
                          setProfileProviderDraft(nextProvider);
                          setProfileEndpointDraft(
                            nextProvider === "ollama" ? AI_ASSISTANT_DEFAULT_ENDPOINTS.ollama : "",
                          );
                          setProfileModelDraft(AI_ASSISTANT_DEFAULT_MODELS[nextProvider] ?? "");
                        }}
                        style={FIELD_STYLE}
                      >
                        <option value="ollama">Ollama (Local)</option>
                        <option value="gemini">Google Gemini</option>
                        <option value="openai">OpenAI</option>
                        <option value="anthropic">Anthropic Claude</option>
                      </select>
                    </label>
                    <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                      <span style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
                        Model
                      </span>
                      <input
                        type="text"
                        aria-label="AI Configuration Model"
                        list={`ai-profile-model-suggestions-${profileProviderDraft}`}
                        placeholder={AI_ASSISTANT_DEFAULT_MODELS[profileProviderDraft] ?? "model id"}
                        value={profileModelDraft}
                        onChange={(e) => setProfileModelDraft(e.target.value)}
                        style={FIELD_STYLE}
                      />
                      <datalist id={`ai-profile-model-suggestions-${profileProviderDraft}`}>
                        {(AI_ASSISTANT_MODEL_SUGGESTIONS[profileProviderDraft] ?? []).map((m) => (
                          <option key={m} value={m} />
                        ))}
                      </datalist>
                    </label>
                    <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                      <span style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
                        Endpoint (optional)
                      </span>
                      <input
                        type="text"
                        aria-label="AI Configuration Endpoint"
                        placeholder={AI_ASSISTANT_DEFAULT_ENDPOINTS[profileProviderDraft] ?? ""}
                        value={profileEndpointDraft}
                        onChange={(e) => setProfileEndpointDraft(e.target.value)}
                        style={FIELD_STYLE}
                      />
                    </label>
                    {profileProviderDraft !== "ollama" && (
                      <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                        <span style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
                          API Key
                        </span>
                        <input
                          type="password"
                          aria-label="AI Configuration API Key"
                          placeholder={
                            profileHasSavedKey
                              ? "API key saved (enter to replace)"
                              : `Enter ${profileProviderDraft} API key`
                          }
                          value={profileApiKeyDraft}
                          onChange={(e) => setProfileApiKeyDraft(e.target.value)}
                          style={FIELD_STYLE}
                        />
                      </label>
                    )}
                    <div style={{ display: "flex", gap: "8px", justifyContent: "flex-end" }}>
                      <button
                        type="button"
                        disabled={profileBusy}
                        onClick={() => {
                          setProfileFormOpen(false);
                          setEditingProfileId(null);
                          setProfileError(null);
                        }}
                        style={{
                          background: "transparent",
                          color: "var(--bd-text-muted, #9da5b4)",
                          border: "1px solid var(--bd-border-strong, #3e4451)",
                          borderRadius: "4px",
                          padding: "6px 10px",
                          cursor: "pointer",
                          fontSize: "12px",
                        }}
                      >
                        Cancel
                      </button>
                      <button
                        type="button"
                        disabled={profileBusy}
                        onClick={() => {
                          setProfileError(null);
                          setProfileBusy(true);
                          const payload: AIProfile = {
                            id: editingProfileId ?? "",
                            name: profileNameDraft.trim(),
                            provider: profileProviderDraft,
                            endpoint: profileEndpointDraft.trim(),
                            model:
                              profileModelDraft.trim() ||
                              (AI_ASSISTANT_DEFAULT_MODELS[profileProviderDraft] ?? ""),
                            hasSavedApiKey: profileHasSavedKey,
                          };
                          Promise.resolve(onSaveAIProfile(payload, profileApiKeyDraft))
                            .then(() => {
                              setProfileFormOpen(false);
                              setEditingProfileId(null);
                              setProfileApiKeyDraft("");
                            })
                            .catch((err: unknown) => {
                              setProfileError(err instanceof Error ? err.message : String(err));
                            })
                            .finally(() => {
                              setProfileBusy(false);
                            });
                        }}
                        style={{
                          background: "var(--bd-btn-primary-bg, #61afef)",
                          color: "var(--bd-btn-primary-text, #181a1f)",
                          border: "none",
                          borderRadius: "4px",
                          padding: "6px 12px",
                          fontWeight: 600,
                          cursor: profileBusy ? "wait" : "pointer",
                          fontSize: "12px",
                        }}
                      >
                        {profileBusy ? "Saving..." : "Save Configuration"}
                      </button>
                    </div>
                  </div>
                )}

                <div style={{ display: "grid", gap: "8px" }}>
                  {(aiProfiles ?? []).length === 0 ? (
                    <div
                      style={{
                        padding: "12px",
                        borderRadius: "6px",
                        border: "1px dashed var(--bd-border-strong, #3e4451)",
                        color: "var(--bd-text-muted, #9da5b4)",
                        fontSize: "12px",
                      }}
                    >
                      No AI configurations yet. Click &quot;Add AI Configuration&quot; to set up Gemini, Claude, OpenAI, or Ollama.
                    </div>
                  ) : (
                    (aiProfiles ?? []).map((prof) => (
                      <div
                        key={prof.id}
                        style={{
                          display: "flex",
                          justifyContent: "space-between",
                          alignItems: "center",
                          gap: "10px",
                          padding: "10px 12px",
                          borderRadius: "6px",
                          border: "1px solid var(--bd-border, #282c34)",
                          background: "var(--bd-bg-app, #181a1f)",
                        }}
                      >
                        <div style={{ display: "grid", gap: "2px", minWidth: 0 }}>
                          <div style={{ fontWeight: 600, fontSize: "13px" }}>{prof.name}</div>
                          <div style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
                            {prof.provider} · {prof.model || "default model"}
                            {prof.provider !== "ollama" && (
                              <> · {prof.hasSavedApiKey ? "API key saved" : "No API key"}</>
                            )}
                          </div>
                        </div>
                        <div style={{ display: "flex", gap: "6px", flexShrink: 0 }}>
                          {onSaveAIProfile && (
                            <button
                              type="button"
                              aria-label={`Edit ${prof.name}`}
                              onClick={() => {
                                setEditingProfileId(prof.id);
                                setProfileNameDraft(prof.name);
                                setProfileProviderDraft(prof.provider);
                                setProfileModelDraft(prof.model);
                                setProfileEndpointDraft(prof.endpoint);
                                setProfileApiKeyDraft("");
                                setProfileHasSavedKey(prof.hasSavedApiKey);
                                setProfileError(null);
                                setProfileFormOpen(true);
                              }}
                              style={{
                                background: "var(--bd-bg-control, #2c313c)",
                                color: "var(--bd-text, #dcdfe4)",
                                border: "1px solid var(--bd-border-strong, #3e4451)",
                                borderRadius: "4px",
                                padding: "4px 8px",
                                cursor: "pointer",
                                fontSize: "11px",
                              }}
                            >
                              Edit
                            </button>
                          )}
                          {onDeleteAIProfile && (
                            <button
                              type="button"
                              aria-label={`Delete ${prof.name}`}
                              disabled={profileBusy}
                              onClick={() => {
                                setProfileError(null);
                                setProfileBusy(true);
                                void Promise.resolve(onDeleteAIProfile(prof.id))
                                  .catch((err: unknown) => {
                                    setProfileError(err instanceof Error ? err.message : String(err));
                                  })
                                  .finally(() => {
                                    setProfileBusy(false);
                                  });
                              }}
                              style={{
                                background: "var(--bd-bg-control, #2c313c)",
                                color: "var(--bd-danger-text, #e06c75)",
                                border: "1px solid var(--bd-border-strong, #3e4451)",
                                borderRadius: "4px",
                                padding: "4px 8px",
                                cursor: "pointer",
                                fontSize: "11px",
                              }}
                            >
                              Delete
                            </button>
                          )}
                        </div>
                      </div>
                    ))
                  )}
                </div>
              </div>
            )}

            {resolvedGroup === "mind-general" && (
              <>
                <div style={{ display: "flex", flexDirection: "column", gap: "8px" }}>
                  <span style={{ fontWeight: 600 }}>Accent color</span>
                  <span style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
                    Used for links, active indicators, and primary highlights in this Mind.
                  </span>
                  <div style={{ display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" }}>
                    {LINK_COLOR_PRESETS.map((preset) => {
                      const selected =
                        preferences.linkColor.toLowerCase() === preset.value.toLowerCase();
                      return (
                        <button
                          key={preset.label}
                          type="button"
                          aria-label={`Accent color ${preset.label}`}
                          aria-pressed={selected}
                          title={`${preset.label} (${preset.value})`}
                          onClick={() =>
                            onChangePreferences({ ...preferences, linkColor: preset.value })
                          }
                          style={{
                            width: "24px",
                            height: "24px",
                            borderRadius: "50%",
                            background: preset.value,
                            border: selected
                              ? "2px solid var(--bd-text, #ffffff)"
                              : "1px solid var(--bd-border-strong, #3e4451)",
                            cursor: "pointer",
                          }}
                        />
                      );
                    })}
                    <ColorPickerPopover
                      ariaLabel="Custom accent color"
                      value={preferences.linkColor}
                      onChange={(nextHex) =>
                        onChangePreferences({ ...preferences, linkColor: nextHex })
                      }
                    />
                  </div>
                </div>

                <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                  <span style={{ fontWeight: 600 }}>Event start time rounding</span>
                  <select
                    aria-label="Event start time rounding"
                    value={preferences.eventTimeRounding}
                    onChange={(e) =>
                      onChangePreferences({
                        ...preferences,
                        eventTimeRounding: Number(e.target.value) as EventTimeRoundingMinutes,
                      })
                    }
                    style={FIELD_STYLE}
                  >
                    <option value={0}>Exact current time (no rounding)</option>
                    <option value={5}>Nearest 5 minutes</option>
                    <option value={10}>Nearest 10 minutes</option>
                    <option value={15}>Quarter-hour (15 minutes)</option>
                    <option value={30}>Half-hour (30 minutes)</option>
                    <option value={60}>Hour (60 minutes)</option>
                  </select>
                </label>

                <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                  <span style={{ fontWeight: 600 }}>Time format</span>
                  <select
                    aria-label="Time format"
                    value={preferences.timeFormat}
                    onChange={(e) =>
                      onChangePreferences({
                        ...preferences,
                        timeFormat: e.target.value === "12h" ? "12h" : "24h",
                      })
                    }
                    style={FIELD_STYLE}
                  >
                    <option value="12h">12-hour (2:30 PM)</option>
                    <option value="24h">24-hour (14:30)</option>
                  </select>
                </label>

                <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                  <span style={{ fontWeight: 600 }}>Note events sort order</span>
                  <select
                    aria-label="Note events sort order"
                    value={preferences.noteEventsSortOrder}
                    onChange={(e) =>
                      onChangePreferences({
                        ...preferences,
                        noteEventsSortOrder: e.target.value === "oldest" ? "oldest" : "newest",
                      })
                    }
                    style={FIELD_STYLE}
                  >
                    <option value="newest">Newest first</option>
                    <option value="oldest">Oldest first</option>
                  </select>
                </label>

                <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                  <span style={{ fontWeight: 600 }}>Daily note events sort order</span>
                  <select
                    aria-label="Daily note events sort order"
                    value={preferences.dailyNoteSortOrder}
                    onChange={(e) =>
                      onChangePreferences({
                        ...preferences,
                        dailyNoteSortOrder: e.target.value === "newest" ? "newest" : "oldest",
                      })
                    }
                    style={FIELD_STYLE}
                  >
                    <option value="oldest">Oldest first</option>
                    <option value="newest">Newest first</option>
                  </select>
                </label>

                <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                  <span style={{ fontWeight: 600 }}>Max event card lines</span>
                  <input
                    type="number"
                    aria-label="Max event card lines"
                    min={3}
                    max={200}
                    value={preferences.eventCardMaxLines}
                    onChange={(e) =>
                      onChangePreferences({
                        ...preferences,
                        eventCardMaxLines: clampEventCardMaxLines(
                          e.target.value,
                          DEFAULT_PREFERENCES.eventCardMaxLines,
                        ),
                      })
                    }
                    style={FIELD_STYLE}
                  />
                </label>

                <div style={{ display: "flex", flexDirection: "column", gap: "8px" }}>
                  <span style={{ fontWeight: 600 }}>Font sizes (px)</span>
                  <div
                    style={{
                      display: "grid",
                      gridTemplateColumns: "1fr 1fr",
                      gap: "8px 12px",
                    }}
                  >
                    <label style={{ display: "flex", flexDirection: "column", gap: "3px" }}>
                      <span style={{ color: "var(--bd-text, #dcdfe4)" }}>Tabs</span>
                      <input
                        aria-label="Tabs font size"
                        type="number"
                        min={10}
                        max={24}
                        value={preferences.fontSizes.tabs}
                        onChange={(e) => updateFontSize("tabs", e.target.value)}
                        style={NUMBER_FIELD_STYLE}
                      />
                    </label>
                    <label style={{ display: "flex", flexDirection: "column", gap: "3px" }}>
                      <span style={{ color: "var(--bd-text, #dcdfe4)" }}>Document view</span>
                      <input
                        aria-label="Document font size"
                        type="number"
                        min={10}
                        max={24}
                        value={preferences.fontSizes.document}
                        onChange={(e) => updateFontSize("document", e.target.value)}
                        style={NUMBER_FIELD_STYLE}
                      />
                    </label>
                    <label style={{ display: "flex", flexDirection: "column", gap: "3px" }}>
                      <span style={{ color: "var(--bd-text, #dcdfe4)" }}>Code block view</span>
                      <input
                        aria-label="Code block font size"
                        type="number"
                        min={10}
                        max={24}
                        value={preferences.fontSizes.codeBlock}
                        onChange={(e) => updateFontSize("codeBlock", e.target.value)}
                        style={NUMBER_FIELD_STYLE}
                      />
                    </label>
                    <label style={{ display: "flex", flexDirection: "column", gap: "3px" }}>
                      <span style={{ color: "var(--bd-text, #dcdfe4)" }}>
                        System (popups, buttons, lists)
                      </span>
                      <input
                        aria-label="System font size"
                        type="number"
                        min={10}
                        max={24}
                        value={preferences.fontSizes.system}
                        onChange={(e) => updateFontSize("system", e.target.value)}
                        style={NUMBER_FIELD_STYLE}
                      />
                    </label>
                    <label style={{ display: "flex", flexDirection: "column", gap: "3px" }}>
                      <span style={{ color: "var(--bd-text, #dcdfe4)" }}>Status bar (bottom)</span>
                      <input
                        aria-label="Status bar font size"
                        type="number"
                        min={10}
                        max={24}
                        value={preferences.fontSizes.statusBar}
                        onChange={(e) => updateFontSize("statusBar", e.target.value)}
                        style={NUMBER_FIELD_STYLE}
                      />
                    </label>
                  </div>
                </div>

                <label
                  style={{
                    display: "flex",
                    alignItems: "center",
                    gap: "8px",
                    cursor: "pointer",
                  }}
                >
                  <input
                    type="checkbox"
                    checked={preferences.showLineNumbers}
                    onChange={(e) =>
                      onChangePreferences({ ...preferences, showLineNumbers: e.target.checked })
                    }
                  />
                  <span>Show editor line numbers</span>
                </label>
              </>
            )}

            {resolvedGroup === "mind-audio" && audioSettings && (
              <div style={{ display: "grid", gap: "10px" }}>
                <span style={{ fontWeight: 600 }}>Audio Recording</span>
                <label style={{ display: "flex", alignItems: "flex-start", gap: "8px", cursor: "pointer" }}>
                  <input
                    type="checkbox"
                    aria-label="Acoustic echo cancellation (NLMS)"
                    checked={audioSettings.echoCancellation}
                    disabled={!onSaveAudioSettings}
                    onChange={(e) => {
                      if (!onSaveAudioSettings) return;
                      void onSaveAudioSettings({
                        ...audioSettings,
                        echoCancellation: e.target.checked,
                      });
                    }}
                    style={{ marginTop: "2px" }}
                  />
                  <span style={{ display: "flex", flexDirection: "column", gap: "2px" }}>
                    <span>Acoustic echo cancellation (NLMS)</span>
                    <span style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
                      Removes speaker audio bleeding into the microphone when recording without headphones.
                    </span>
                  </span>
                </label>
                <label
                  style={{
                    display: "flex",
                    alignItems: "flex-start",
                    gap: "8px",
                    paddingLeft: "20px",
                    cursor: audioSettings.echoCancellation ? "pointer" : "not-allowed",
                    opacity: audioSettings.echoCancellation ? 1 : 0.55,
                  }}
                >
                  <input
                    type="checkbox"
                    aria-label="Residual echo suppression"
                    checked={audioSettings.residualEchoSuppression}
                    disabled={!onSaveAudioSettings || !audioSettings.echoCancellation}
                    onChange={(e) => {
                      if (!onSaveAudioSettings) return;
                      void onSaveAudioSettings({
                        ...audioSettings,
                        residualEchoSuppression: e.target.checked,
                      });
                    }}
                    style={{ marginTop: "2px" }}
                  />
                  <span style={{ display: "flex", flexDirection: "column", gap: "2px" }}>
                    <span>Residual echo suppression</span>
                    <span style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
                      Suppresses remaining room reverb and speaker distortion after linear echo cancellation.
                    </span>
                  </span>
                </label>

                <label style={{ display: "flex", flexDirection: "column", gap: "4px", marginTop: "6px" }}>
                  <span style={{ fontWeight: 600 }}>Silence auto-stop</span>
                  <select
                    aria-label="Silence auto-stop"
                    value={audioSettings.silenceTimeoutMinutes ?? 5}
                    disabled={!onSaveAudioSettings}
                    onChange={(e) => {
                      if (!onSaveAudioSettings) return;
                      void onSaveAudioSettings({
                        ...audioSettings,
                        silenceTimeoutMinutes: Number(e.target.value),
                      });
                    }}
                    style={FIELD_STYLE}
                  >
                    <option value={0}>Off</option>
                    <option value={3}>3 minutes</option>
                    <option value={5}>5 minutes (default)</option>
                    <option value={10}>10 minutes</option>
                    <option value={15}>15 minutes</option>
                  </select>
                  <span style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
                    Prompts for confirmation after sustained silence on both mic and speaker, then stops if there is no response.
                  </span>
                </label>

                <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                  <span style={{ fontWeight: 600 }}>Maximum recording duration</span>
                  <select
                    aria-label="Maximum recording duration"
                    value={audioSettings.maxDurationMinutes ?? 240}
                    disabled={!onSaveAudioSettings}
                    onChange={(e) => {
                      if (!onSaveAudioSettings) return;
                      void onSaveAudioSettings({
                        ...audioSettings,
                        maxDurationMinutes: Number(e.target.value),
                      });
                    }}
                    style={FIELD_STYLE}
                  >
                    <option value={0}>Unlimited</option>
                    <option value={60}>1 hour</option>
                    <option value={120}>2 hours</option>
                    <option value={240}>4 hours (default)</option>
                    <option value={480}>8 hours</option>
                  </select>
                  <span style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
                    OS sleep/suspend and low disk space (&lt; 250 MB free) safeguards are always active.
                  </span>
                </label>
              </div>
            )}

            {resolvedGroup === "mind-external-apps" && (
              <div style={{ display: "grid", gap: "10px" }}>
                <div style={{ display: "flex", flexDirection: "column", gap: "2px" }}>
                  <span style={{ fontWeight: 600 }}>External Applications (This Machine)</span>
                  <span style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
                    Optional per-device overrides for &quot;Open in External App&quot;. Leave blank to use the OS default.
                  </span>
                </div>
                {EXTERNAL_APP_CATEGORIES.map((cat) => {
                  const currentVal = preferences.externalAppOverrides?.[cat.key] ?? "";
                  const setOverride = (val: string) => {
                    const nextOverrides = { ...(preferences.externalAppOverrides ?? {}) };
                    const trimmed = val.trim();
                    if (trimmed) {
                      nextOverrides[cat.key] = trimmed;
                    } else {
                      delete nextOverrides[cat.key];
                    }
                    onChangePreferences({
                      ...preferences,
                      externalAppOverrides: Object.keys(nextOverrides).length > 0 ? nextOverrides : undefined,
                    });
                  };
                  return (
                    <div key={cat.key} style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                      <label htmlFor={`pref-ext-app-${cat.key}`} style={{ fontSize: "12px" }}>
                        {cat.label}
                      </label>
                      <div style={{ display: "flex", gap: "6px", alignItems: "center" }}>
                        {installedApps.length > 0 ? (
                          <select
                            id={`pref-ext-app-${cat.key}`}
                            aria-label={`External app for ${cat.label}`}
                            value={currentVal}
                            onChange={(e) => setOverride(e.target.value)}
                            style={{ ...FIELD_STYLE, flex: 1, minWidth: 0, fontSize: "12px" }}
                          >
                            <option value="">System Default</option>
                            {currentVal !== "" &&
                              !installedApps.some((app) => app.path === currentVal) && (
                                <option value={currentVal}>
                                  Custom: {currentVal.split(/[/\\]/).pop() || currentVal}
                                </option>
                              )}
                            {installedApps.map((app) => (
                              <option key={app.path} value={app.path}>
                                {app.name}
                              </option>
                            ))}
                          </select>
                        ) : (
                          <input
                            id={`pref-ext-app-${cat.key}`}
                            aria-label={`External app for ${cat.label}`}
                            type="text"
                            placeholder="System Default"
                            value={currentVal}
                            onChange={(e) => setOverride(e.target.value)}
                            style={{ ...FIELD_STYLE, flex: 1, minWidth: 0, fontSize: "12px" }}
                          />
                        )}
                        {onBrowseExternalApp && (
                          <button
                            type="button"
                            aria-label={`Browse external app for ${cat.label}`}
                            onClick={() => {
                              void onBrowseExternalApp(cat.label).then((picked) => {
                                if (picked && picked.trim() !== "") {
                                  setOverride(picked);
                                }
                              });
                            }}
                            style={{
                              background: "var(--bd-bg-control, #2c313c)",
                              color: "var(--bd-text, #dcdfe4)",
                              border: "1px solid var(--bd-border-strong, #3e4451)",
                              borderRadius: "4px",
                              padding: "5px 10px",
                              cursor: "pointer",
                              fontSize: "12px",
                              flexShrink: 0,
                            }}
                          >
                            Browse…
                          </button>
                        )}
                        {currentVal !== "" && (
                          <button
                            type="button"
                            aria-label={`Reset external app for ${cat.label}`}
                            onClick={() => setOverride("")}
                            style={{
                              background: "transparent",
                              color: "var(--bd-text-muted, #9da5b4)",
                              border: "1px solid var(--bd-border-strong, #3e4451)",
                              borderRadius: "4px",
                              padding: "5px 8px",
                              cursor: "pointer",
                              fontSize: "12px",
                              flexShrink: 0,
                            }}
                          >
                            Reset
                          </button>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}

            {resolvedGroup === "mind-sync" && (renderSyncPanel ? renderSyncPanel() : onOpenSyncSettings ? (
              <div style={{ display: "flex", flexDirection: "column", gap: "10px" }}>
                <span style={{ fontWeight: 600 }}>Cloud Sync &amp; End-to-End Encryption</span>
                <p style={{ margin: 0, color: "var(--bd-text-muted, #9da5b4)", fontSize: "12px" }}>
                  Configure remote storage (S3, GCS, Azure, or Git) and optional passphrase-based
                  encryption for the active Mind.
                </p>
                <div>
                  <button
                    type="button"
                    onClick={() => {
                      onClose();
                      onOpenSyncSettings();
                    }}
                    style={{
                      background: "var(--bd-bg-control, #2c313c)",
                      color: "var(--bd-success-text, #98c379)",
                      border: "1px solid var(--bd-border-strong, #3e4451)",
                      padding: "6px 10px",
                      borderRadius: "4px",
                      cursor: "pointer",
                      fontSize: "inherit",
                    }}
                  >
                    Cloud Sync &amp; E2EE...
                  </button>
                </div>
              </div>
            ) : null)}

            {resolvedGroup === "mind-ai" && semanticStatus && (
              <div style={{ display: "grid", gap: "8px" }}>
                <div
                  style={{
                    display: "flex",
                    justifyContent: "space-between",
                    alignItems: "center",
                    gap: "8px",
                  }}
                >
                  <strong
                    style={{
                      fontSize: "12px",
                      textTransform: "uppercase",
                      color: "var(--bd-text-muted, #9da5b4)",
                    }}
                  >
                    Semantic Search (Local Pure-Go)
                  </strong>
                  <span style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
                    {semanticStatus.activeModelId
                      ? `Active Model: ${semanticStatus.activeModelId}`
                      : "Active Model: FTS5 Only (No local model active)"}
                  </span>
                  {onRebuildSemanticIndex && (
                    <button
                      type="button"
                      disabled={busyModelId !== null}
                      onClick={() => void runModelAction("__rebuild__", onRebuildSemanticIndex)}
                      style={{
                        background: "var(--bd-bg-control, #2c313c)",
                        color: "var(--bd-text, #dcdfe4)",
                        border: "1px solid var(--bd-border-strong, #3e4451)",
                        padding: "4px 8px",
                        borderRadius: "4px",
                        cursor: busyModelId !== null ? "wait" : "pointer",
                        fontSize: "11px",
                      }}
                    >
                      {busyModelId === "__rebuild__" ? "Rebuilding..." : "Rebuild Index"}
                    </button>
                  )}
                </div>
                <div style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
                  Data-only model files stored in <code>{semanticStatus.modelsDir}</code> (no extra
                  executables).
                </div>
                {semanticError && (
                  <div
                    role="alert"
                    style={{ fontSize: "11px", color: "var(--bd-danger-text, #e06c75)" }}
                  >
                    {semanticError}
                  </div>
                )}
                <div style={{ display: "grid", gap: "6px" }}>
                  {semanticStatus.models.map((model) => {
                    const isBusy = busyModelId === model.id;
                    return (
                      <div
                        key={model.id}
                        style={{
                          display: "flex",
                          justifyContent: "space-between",
                          alignItems: "center",
                          gap: "8px",
                          padding: "6px 8px",
                          borderRadius: "4px",
                          border: "1px solid var(--bd-border, #282c34)",
                          background: "var(--bd-bg-surface, #1e222a)",
                        }}
                      >
                        <div style={{ display: "grid", gap: "2px" }}>
                          <div style={{ fontWeight: 600, fontSize: "12px" }}>{model.name}</div>
                          <div style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
                            {model.description}
                          </div>
                        </div>
                        <div style={{ display: "flex", gap: "6px", flexShrink: 0 }}>
                          {!model.installed && onInstallSemanticModel && (
                            <button
                              type="button"
                              disabled={busyModelId !== null}
                              onClick={() => void runModelAction(model.id, () => onInstallSemanticModel(model.id))}
                              style={{
                                background: "var(--bd-bg-control, #2c313c)",
                                color: "var(--bd-info-text, #61afef)",
                                border: "1px solid var(--bd-border-strong, #3e4451)",
                                padding: "4px 8px",
                                borderRadius: "4px",
                                cursor: busyModelId !== null ? "wait" : "pointer",
                                fontSize: "11px",
                              }}
                            >
                              {isBusy ? "Installing..." : "Install & Activate"}
                            </button>
                          )}
                          {model.installed && !model.active && onSelectSemanticModel && (
                            <button
                              type="button"
                              disabled={busyModelId !== null}
                              onClick={() => void runModelAction(model.id, () => onSelectSemanticModel(model.id))}
                              style={{
                                background: "var(--bd-bg-control, #2c313c)",
                                color: "var(--bd-success-text, #98c379)",
                                border: "1px solid var(--bd-border-strong, #3e4451)",
                                padding: "4px 8px",
                                borderRadius: "4px",
                                cursor: busyModelId !== null ? "wait" : "pointer",
                                fontSize: "11px",
                              }}
                            >
                              {isBusy ? "Activating..." : "Activate"}
                            </button>
                          )}
                          {model.active && onSelectSemanticModel && (
                            <button
                              type="button"
                              disabled={busyModelId !== null}
                              onClick={() => void runModelAction(model.id, () => onSelectSemanticModel(""))}
                              style={{
                                background: "var(--bd-bg-control, #2c313c)",
                                color: "var(--bd-text-muted, #9da5b4)",
                                border: "1px solid var(--bd-border-strong, #3e4451)",
                                padding: "4px 8px",
                                borderRadius: "4px",
                                cursor: busyModelId !== null ? "wait" : "pointer",
                                fontSize: "11px",
                              }}
                            >
                              {isBusy ? "Disabling..." : "Disable"}
                            </button>
                          )}
                          {model.installed && onRemoveSemanticModel && (
                            <button
                              type="button"
                              disabled={busyModelId !== null}
                              onClick={() => void runModelAction(model.id, () => onRemoveSemanticModel(model.id))}
                              style={{
                                background: "var(--bd-bg-control, #2c313c)",
                                color: "var(--bd-danger-text, #e06c75)",
                                border: "1px solid var(--bd-border-strong, #3e4451)",
                                padding: "4px 8px",
                                borderRadius: "4px",
                                cursor: busyModelId !== null ? "wait" : "pointer",
                                fontSize: "11px",
                              }}
                            >
                              {isBusy ? "Removing..." : "Remove"}
                            </button>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              </div>
            )}

            {resolvedGroup === "mind-ai" && onSelectMindAIProfile ? (
              <div
                style={{
                  display: "grid",
                  gap: "10px",
                  padding: "10px 12px",
                  borderRadius: "6px",
                  border: "1px solid var(--bd-border, #282c34)",
                  background: "var(--bd-bg-app, #181a1f)",
                }}
              >
                <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: "8px" }}>
                  <span style={{ fontWeight: 600 }}>AI Assistant (Summarize, Rewrite &amp; Research)</span>
                  {(onSaveAIProfile || aiProfiles !== undefined) && (
                    <button
                      type="button"
                      onClick={() => setActiveGroup("global-ai")}
                      style={{
                        background: "transparent",
                        color: "var(--bd-info-text, #61afef)",
                        border: "1px solid var(--bd-border-strong, #3e4451)",
                        borderRadius: "4px",
                        padding: "4px 8px",
                        cursor: "pointer",
                        fontSize: "11px",
                      }}
                    >
                      Manage AI Configurations...
                    </button>
                  )}
                </div>
                {aiError && (
                  <div role="alert" style={{ fontSize: "11px", color: "var(--bd-danger-text, #e06c75)" }}>
                    {aiError}
                  </div>
                )}
                <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                  <span style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
                    Selected AI configuration for this Mind
                  </span>
                  <select
                    aria-label="Active Mind AI Configuration"
                    value={aiSettings?.aiProfileId ?? ""}
                    disabled={aiBusy}
                    onChange={(e) => {
                      const nextId = e.target.value;
                      setAiError(null);
                      setAiBusy(true);
                      void Promise.resolve(onSelectMindAIProfile(nextId))
                        .catch((err: unknown) => {
                          setAiError(err instanceof Error ? err.message : String(err));
                        })
                        .finally(() => {
                          setAiBusy(false);
                        });
                    }}
                    style={FIELD_STYLE}
                  >
                    <option value="">-- Select AI Configuration --</option>
                    {(aiProfiles ?? []).map((prof) => (
                      <option key={prof.id} value={prof.id}>
                        {prof.name} ({prof.provider} · {prof.model || "default"})
                      </option>
                    ))}
                  </select>
                </label>
                {(aiProfiles ?? []).length === 0 && (
                  <div style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
                    No global AI configurations found. Add one in Global &rarr; AI Configuration.
                  </div>
                )}
              </div>
            ) : resolvedGroup === "mind-ai" && aiSettings ? (
              <div
                style={{
                  display: "grid",
                  gap: "10px",
                  padding: "10px 12px",
                  borderRadius: "6px",
                  border: "1px solid var(--bd-border, #282c34)",
                  background: "var(--bd-bg-app, #181a1f)",
                }}
              >
                <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: "8px" }}>
                  <span style={{ fontWeight: 600 }}>AI Assistant (Summarize, Rewrite &amp; Research)</span>
                  <select
                    aria-label="AI Assistant Provider"
                    value={aiProviderDraft}
                    disabled={aiBusy}
                    onChange={(e) => {
                      const nextProvider = e.target.value;
                      setAiProviderDraft(nextProvider);
                      setAiEndpointDraft(nextProvider === "ollama" ? AI_ASSISTANT_DEFAULT_ENDPOINTS.ollama : "");
                      setAiModelDraft(AI_ASSISTANT_DEFAULT_MODELS[nextProvider] ?? "");
                    }}
                    style={FIELD_STYLE}
                  >
                    <option value="ollama">Ollama (Local)</option>
                    <option value="gemini">Google Gemini</option>
                    <option value="openai">OpenAI</option>
                    <option value="anthropic">Anthropic Claude</option>
                  </select>
                </div>

                {aiError && (
                  <div role="alert" style={{ fontSize: "11px", color: "var(--bd-danger-text, #e06c75)" }}>
                    {aiError}
                  </div>
                )}

                <div style={{ display: "grid", gap: "8px" }}>
                  <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                    <span style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
                      Model
                    </span>
                    <input
                      type="text"
                      aria-label="AI Assistant Model"
                      list={`ai-model-suggestions-${aiProviderDraft}`}
                      placeholder={AI_ASSISTANT_DEFAULT_MODELS[aiProviderDraft] ?? "model id"}
                      value={aiModelDraft}
                      onChange={(e) => setAiModelDraft(e.target.value)}
                      style={FIELD_STYLE}
                    />
                    <datalist id={`ai-model-suggestions-${aiProviderDraft}`}>
                      {(AI_ASSISTANT_MODEL_SUGGESTIONS[aiProviderDraft] ?? []).map((m) => (
                        <option key={m} value={m} />
                      ))}
                    </datalist>
                  </label>

                  <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                    <span style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
                      Endpoint (optional)
                    </span>
                    <input
                      type="text"
                      aria-label="AI Assistant Endpoint"
                      placeholder={AI_ASSISTANT_DEFAULT_ENDPOINTS[aiProviderDraft] ?? ""}
                      value={aiEndpointDraft}
                      onChange={(e) => setAiEndpointDraft(e.target.value)}
                      style={FIELD_STYLE}
                    />
                  </label>

                  <div style={{ display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" }}>
                    {aiProviderDraft !== "ollama" && (
                      <input
                        type="password"
                        aria-label="AI Assistant API Key"
                        placeholder={
                          aiSettings.hasSavedApiKey && aiProviderDraft === aiSettings.provider
                            ? "API key saved (enter to replace)"
                            : `Enter ${aiProviderDraft} API key`
                        }
                        value={aiApiKey}
                        onChange={(e) => setAiApiKey(e.target.value)}
                        style={{ ...FIELD_STYLE, flex: "1 1 220px" }}
                      />
                    )}
                    {onSaveAISettings && (
                      <button
                        type="button"
                        disabled={aiBusy}
                        onClick={() => {
                          setAiError(null);
                          setAiBusy(true);
                          const payload: AISettings = {
                            provider: aiProviderDraft,
                            endpoint: aiEndpointDraft.trim(),
                            model: aiModelDraft.trim() || (AI_ASSISTANT_DEFAULT_MODELS[aiProviderDraft] ?? ""),
                            hasSavedApiKey: aiSettings.hasSavedApiKey,
                          };
                          const keyToSave = aiApiKey;
                          Promise.resolve(onSaveAISettings(payload, keyToSave))
                            .then(() => {
                              setAiApiKey("");
                            })
                            .catch((err: unknown) => {
                              setAiError(err instanceof Error ? err.message : String(err));
                            })
                            .finally(() => {
                              setAiBusy(false);
                            });
                        }}
                        style={{
                          background: "var(--bd-bg-control, #2c313c)",
                          color: "var(--bd-info-text, #61afef)",
                          border: "1px solid var(--bd-border-strong, #3e4451)",
                          padding: "6px 10px",
                          borderRadius: "4px",
                          cursor: aiBusy ? "wait" : "pointer",
                          fontSize: "12px",
                        }}
                      >
                        {aiBusy ? "Saving..." : "Save AI Assistant"}
                      </button>
                    )}
                  </div>
                </div>
              </div>
            ) : null}

            {resolvedGroup === "mind-ai" && sttStatus && (
              <div
                style={{
                  display: "grid",
                  gap: "10px",
                  padding: "10px 12px",
                  borderRadius: "6px",
                  border: "1px solid var(--bd-border, #282c34)",
                  background: "var(--bd-bg-app, #181a1f)",
                }}
              >
                <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: "8px" }}>
                  <span style={{ fontWeight: 600 }}>Speech-to-Text (Transcription &amp; Diarization)</span>
                  <select
                    aria-label="Speech-to-Text Provider"
                    value={sttStatus.sttProvider || "local-whisper"}
                    disabled={busyWhisperId !== null}
                    onChange={(e) => {
                      const nextProvider = e.target.value;
                      if (onSaveSTTSettings) {
                        void runWhisperAction("__provider__", () => onSaveSTTSettings(nextProvider, "", ""));
                      }
                    }}
                    style={FIELD_STYLE}
                  >
                    <option value="local-whisper">Local (whisper.cpp + local diarization)</option>
                    <option value="deepgram">Deepgram (Cloud + native diarization)</option>
                    <option value="gemini">Google Gemini (Cloud + native diarization)</option>
                    <option value="openai">OpenAI Whisper (Cloud + local diarization)</option>
                  </select>
                </div>

                {sttError && (
                  <div role="alert" style={{ fontSize: "11px", color: "var(--bd-danger-text, #e06c75)" }}>
                    {sttError}
                  </div>
                )}

                {(sttStatus.sttProvider || "local-whisper") === "local-whisper" ? (
                  <>
                    <div style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
                      Whisper models stored in <code>{sttStatus.modelsDir || "models/whisper"}</code>.{" "}
                      {sttStatus.embeddedWhisper ? (
                        <span style={{ color: "var(--bd-success-text, #98c379)" }}>
                          Embedded <code>whisper.cpp</code> ready (no external binary needed).
                        </span>
                      ) : sttStatus.whisperBinDetected ? (
                        <span style={{ color: "var(--bd-success-text, #98c379)" }}>
                          Detected <code>{sttStatus.whisperBinDetected}</code> on PATH.
                        </span>
                      ) : (
                        <span style={{ color: "var(--bd-warning-text, #e5c07b)" }}>
                          <code>whisper-cli</code> / <code>whisper-cpp</code> not found on PATH — install{" "}
                          <code>whisper.cpp</code> or pick a Cloud STT provider above.
                        </span>
                      )}
                    </div>
                    <div style={{ display: "grid", gap: "6px" }}>
                      {sttStatus.models.map((model) => {
                        const isBusy = busyWhisperId === model.id;
                        return (
                          <div
                            key={model.id}
                            style={{
                              display: "flex",
                              justifyContent: "space-between",
                              alignItems: "center",
                              gap: "8px",
                              padding: "6px 8px",
                              borderRadius: "4px",
                              border: "1px solid var(--bd-border, #282c34)",
                              background: "var(--bd-bg-surface, #1e222a)",
                            }}
                          >
                            <div style={{ display: "grid", gap: "2px" }}>
                              <div style={{ fontWeight: 600, fontSize: "12px" }}>{model.name}</div>
                              <div style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
                                {model.description}
                              </div>
                            </div>
                            <div style={{ display: "flex", gap: "6px", flexShrink: 0 }}>
                              {!model.installed && onInstallWhisperModel && (
                                <button
                                  type="button"
                                  disabled={busyWhisperId !== null}
                                  onClick={() => void runWhisperAction(model.id, () => onInstallWhisperModel(model.id))}
                                  style={{
                                    background: "var(--bd-bg-control, #2c313c)",
                                    color: "var(--bd-info-text, #61afef)",
                                    border: "1px solid var(--bd-border-strong, #3e4451)",
                                    padding: "4px 8px",
                                    borderRadius: "4px",
                                    cursor: busyWhisperId !== null ? "wait" : "pointer",
                                    fontSize: "11px",
                                  }}
                                >
                                  {isBusy ? "Downloading..." : "Install & Use"}
                                </button>
                              )}
                              {model.installed && !model.active && onSelectWhisperModel && (
                                <button
                                  type="button"
                                  disabled={busyWhisperId !== null}
                                  onClick={() => void runWhisperAction(model.id, () => onSelectWhisperModel(model.id))}
                                  style={{
                                    background: "var(--bd-bg-control, #2c313c)",
                                    color: "var(--bd-success-text, #98c379)",
                                    border: "1px solid var(--bd-border-strong, #3e4451)",
                                    padding: "4px 8px",
                                    borderRadius: "4px",
                                    cursor: busyWhisperId !== null ? "wait" : "pointer",
                                    fontSize: "11px",
                                  }}
                                >
                                  {isBusy ? "Activating..." : "Use"}
                                </button>
                              )}
                              {model.active && (
                                <span
                                  style={{
                                    color: "var(--bd-success-text, #98c379)",
                                    fontSize: "11px",
                                    fontWeight: 600,
                                    alignSelf: "center",
                                    padding: "0 4px",
                                  }}
                                >
                                  Active
                                </span>
                              )}
                              {model.installed && onRemoveWhisperModel && (
                                <button
                                  type="button"
                                  disabled={busyWhisperId !== null}
                                  onClick={() => void runWhisperAction(model.id, () => onRemoveWhisperModel(model.id))}
                                  style={{
                                    background: "var(--bd-bg-control, #2c313c)",
                                    color: "var(--bd-danger-text, #e06c75)",
                                    border: "1px solid var(--bd-border-strong, #3e4451)",
                                    padding: "4px 8px",
                                    borderRadius: "4px",
                                    cursor: busyWhisperId !== null ? "wait" : "pointer",
                                    fontSize: "11px",
                                  }}
                                >
                                  {isBusy ? "Removing..." : "Remove"}
                                </button>
                              )}
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  </>
                ) : (
                  <div style={{ display: "grid", gap: "8px" }}>
                    <label style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                      <span style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
                        Model (leave blank to use default:{" "}
                        <code>{sttStatus.defaultSttModel || CLOUD_STT_MODEL_SUGGESTIONS[sttStatus.sttProvider]?.[0] || "default"}</code>)
                      </span>
                      <input
                        type="text"
                        aria-label="Cloud STT Model"
                        list={`stt-model-suggestions-${sttStatus.sttProvider}`}
                        placeholder={`Default: ${sttStatus.defaultSttModel || CLOUD_STT_MODEL_SUGGESTIONS[sttStatus.sttProvider]?.[0] || "provider default"}`}
                        value={sttModelDraft}
                        onChange={(e) => setSttModelDraft(e.target.value)}
                        style={FIELD_STYLE}
                      />
                      <datalist id={`stt-model-suggestions-${sttStatus.sttProvider}`}>
                        {(CLOUD_STT_MODEL_SUGGESTIONS[sttStatus.sttProvider] ?? []).map((m) => (
                          <option key={m} value={m} />
                        ))}
                      </datalist>
                    </label>
                    <div style={{ display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" }}>
                      <input
                        type="password"
                        aria-label="STT API Key"
                        placeholder={sttStatus.hasSavedApiKey ? "API key saved (enter to replace)" : `Enter ${sttStatus.sttProvider} API key`}
                        value={sttApiKey}
                        onChange={(e) => setSttApiKey(e.target.value)}
                        style={{ ...FIELD_STYLE, flex: "1 1 220px" }}
                      />
                      {onSaveSTTSettings && (
                        <button
                          type="button"
                          disabled={busyWhisperId !== null}
                          onClick={() => {
                            const keyToSave = sttApiKey;
                            const modelToSave = sttModelDraft;
                            void runWhisperAction("__key__", async () => {
                              await onSaveSTTSettings(sttStatus.sttProvider, keyToSave, modelToSave);
                              setSttApiKey("");
                            });
                          }}
                          style={{
                            background: "var(--bd-bg-control, #2c313c)",
                            color: "var(--bd-info-text, #61afef)",
                            border: "1px solid var(--bd-border-strong, #3e4451)",
                            padding: "6px 10px",
                            borderRadius: "4px",
                            cursor: "pointer",
                            fontSize: "12px",
                          }}
                        >
                          {busyWhisperId === "__key__" ? "Saving..." : "Save Cloud Settings"}
                        </button>
                      )}
                    </div>
                  </div>
                )}
              </div>
            )}
          </div>
        </div>

        <div
          style={{
            display: "flex",
            justifyContent: "space-between",
            alignItems: "center",
            padding: "12px 16px",
            borderTop: "1px solid var(--bd-border, #282c34)",
            flexShrink: 0,
          }}
        >
          <button
            type="button"
            onClick={() =>
              onChangePreferences({
                ...DEFAULT_PREFERENCES,
                fontSizes: { ...DEFAULT_PREFERENCES.fontSizes },
              })
            }
            style={{
              background: "transparent",
              color: "var(--bd-text-muted, #9da5b4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "4px",
              padding: "6px 12px",
              cursor: "pointer",
              fontSize: "inherit",
            }}
          >
            Reset to Defaults
          </button>
          <button
            type="button"
            onClick={onClose}
            style={{
              background: "var(--bd-bg-control, #2c313c)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "4px",
              padding: "6px 14px",
              cursor: "pointer",
              fontSize: "inherit",
            }}
          >
            Done
          </button>
        </div>
      </div>
    </div>
  );
}
