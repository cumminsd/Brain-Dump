import { useEffect, useState, type ReactNode } from "react";
import { ThemeIcon } from "../theme";
import type { TimeFormat } from "./dateHelpers";

export type { TimeFormat };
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
  eventCardMaxLines: number;
  showLineNumbers: boolean;
  themeMode: ThemeMode;
  linkColor: string;
  fontSizes: FontSizePreferences;
}

export const DEFAULT_PREFERENCES: UserPreferences = {
  eventTimeRounding: 0,
  timeFormat: "24h",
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
  root.style.setProperty("--bd-bg-rail", isLight ? "#f1f5f9" : "#111317");
  root.style.setProperty("--bd-bg-surface", isLight ? "#f8fafc" : "#14161a");
  root.style.setProperty("--bd-bg-elevated", isLight ? "#ffffff" : "#21252b");
  root.style.setProperty("--bd-bg-panel", isLight ? "#ffffff" : "#21252b");
  root.style.setProperty("--bd-bg-control", isLight ? "#e2e8f0" : "#2c313c");
  root.style.setProperty("--bd-bg-active", isLight ? "#dbeafe" : "#2c313c");
  root.style.setProperty("--bd-bg-code", isLight ? "#f6f8fa" : "#111317");
  root.style.setProperty("--bd-border", isLight ? "#cbd5e1" : "#282c34");
  root.style.setProperty("--bd-border-strong", isLight ? "#94a3b8" : "#3e4451");
  root.style.setProperty("--bd-text", isLight ? "#0f172a" : "#dcdfe4");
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
  root.style.setProperty("--bd-btn-primary-text", isLight ? "#ffffff" : "#111317");
  root.style.setProperty("--bd-success-text", isLight ? "#15803d" : "#98c379");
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

export interface PreferencesModalProps {
  isOpen: boolean;
  preferences: UserPreferences;
  onChangePreferences: (next: UserPreferences) => void;
  onOpenMigrationWizard?: () => void;
  onCreateMind?: () => void;
  onOpenSyncSettings?: () => void;
  semanticStatus?: SemanticSearchStatus | null;
  onInstallSemanticModel?: (modelId: string) => Promise<void>;
  onSelectSemanticModel?: (modelId: string) => Promise<void>;
  renderPluginsPanel?: () => ReactNode;
  onClose: () => void;
}

export function PreferencesModal({
  isOpen,
  preferences,
  onChangePreferences,
  onOpenMigrationWizard,
  onCreateMind,
  onOpenSyncSettings,
  semanticStatus,
  onInstallSemanticModel,
  onSelectSemanticModel,
  renderPluginsPanel,
  onClose,
}: PreferencesModalProps) {
  const [busyModelId, setBusyModelId] = useState<string | null>(null);
  const [semanticError, setSemanticError] = useState<string | null>(null);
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
          width: "min(520px, 94vw)",
          maxHeight: "88vh",
          overflowY: "auto",
          background: "var(--bd-bg-elevated, #21252b)",
          border: "1px solid var(--bd-border-strong, #3e4451)",
          borderRadius: "8px",
          padding: "16px",
          color: "var(--bd-text, #dcdfe4)",
          fontSize: "var(--bd-font-size-system, 13px)",
          display: "flex",
          flexDirection: "column",
          gap: "14px",
        }}
      >
        <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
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
            style={{
              background: "var(--bd-bg-app, #181a1f)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "4px",
              padding: "6px 8px",
              fontSize: "inherit",
            }}
          >
            <option value="system">System (Auto)</option>
            <option value="dark">Dark</option>
            <option value="light">Light</option>
          </select>
        </label>

        <div style={{ display: "flex", flexDirection: "column", gap: "6px" }}>
          <span style={{ fontWeight: 600 }}>Link color</span>
          <div style={{ display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" }}>
            {LINK_COLOR_PRESETS.map((preset) => {
              const selected = preferences.linkColor.toLowerCase() === preset.value.toLowerCase();
              return (
                <button
                  key={preset.label}
                  type="button"
                  aria-label={`Link color ${preset.label}`}
                  aria-pressed={selected}
                  title={`${preset.label} (${preset.value})`}
                  onClick={() => onChangePreferences({ ...preferences, linkColor: preset.value })}
                  style={{
                    width: "22px",
                    height: "22px",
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
            <input
              type="color"
              aria-label="Custom link color"
              value={preferences.linkColor}
              onChange={(e) => onChangePreferences({ ...preferences, linkColor: e.target.value })}
              style={{
                width: "28px",
                height: "24px",
                padding: 0,
                border: "1px solid var(--bd-border-strong, #3e4451)",
                borderRadius: "4px",
                background: "transparent",
                cursor: "pointer",
              }}
            />
          </div>
        </div>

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
              <span style={{ color: "var(--bd-text-muted, #9da5b4)" }}>Tabs</span>
              <input
                aria-label="Tabs font size"
                type="number"
                min={10}
                max={24}
                value={preferences.fontSizes.tabs}
                onChange={(e) => updateFontSize("tabs", e.target.value)}
                style={{
                  background: "var(--bd-bg-app, #181a1f)",
                  color: "var(--bd-text, #dcdfe4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "4px 6px",
                  fontSize: "inherit",
                }}
              />
            </label>
            <label style={{ display: "flex", flexDirection: "column", gap: "3px" }}>
              <span style={{ color: "var(--bd-text-muted, #9da5b4)" }}>Document view</span>
              <input
                aria-label="Document font size"
                type="number"
                min={10}
                max={24}
                value={preferences.fontSizes.document}
                onChange={(e) => updateFontSize("document", e.target.value)}
                style={{
                  background: "var(--bd-bg-app, #181a1f)",
                  color: "var(--bd-text, #dcdfe4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "4px 6px",
                  fontSize: "inherit",
                }}
              />
            </label>
            <label style={{ display: "flex", flexDirection: "column", gap: "3px" }}>
              <span style={{ color: "var(--bd-text-muted, #9da5b4)" }}>Code block view</span>
              <input
                aria-label="Code block font size"
                type="number"
                min={10}
                max={24}
                value={preferences.fontSizes.codeBlock}
                onChange={(e) => updateFontSize("codeBlock", e.target.value)}
                style={{
                  background: "var(--bd-bg-app, #181a1f)",
                  color: "var(--bd-text, #dcdfe4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "4px 6px",
                  fontSize: "inherit",
                }}
              />
            </label>
            <label style={{ display: "flex", flexDirection: "column", gap: "3px" }}>
              <span style={{ color: "var(--bd-text-muted, #9da5b4)" }}>System (popups, buttons, lists)</span>
              <input
                aria-label="System font size"
                type="number"
                min={10}
                max={24}
                value={preferences.fontSizes.system}
                onChange={(e) => updateFontSize("system", e.target.value)}
                style={{
                  background: "var(--bd-bg-app, #181a1f)",
                  color: "var(--bd-text, #dcdfe4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "4px 6px",
                  fontSize: "inherit",
                }}
              />
            </label>
            <label style={{ display: "flex", flexDirection: "column", gap: "3px" }}>
              <span style={{ color: "var(--bd-text-muted, #9da5b4)" }}>Status bar (bottom)</span>
              <input
                aria-label="Status bar font size"
                type="number"
                min={10}
                max={24}
                value={preferences.fontSizes.statusBar}
                onChange={(e) => updateFontSize("statusBar", e.target.value)}
                style={{
                  background: "var(--bd-bg-app, #181a1f)",
                  color: "var(--bd-text, #dcdfe4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "4px 6px",
                  fontSize: "inherit",
                }}
              />
            </label>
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
            style={{
              background: "var(--bd-bg-app, #181a1f)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "4px",
              padding: "6px 8px",
              fontSize: "inherit",
            }}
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
            style={{
              background: "var(--bd-bg-app, #181a1f)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "4px",
              padding: "6px 8px",
              fontSize: "inherit",
            }}
          >
            <option value="12h">12-hour (2:30 PM)</option>
            <option value="24h">24-hour (14:30)</option>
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
            style={{
              background: "var(--bd-bg-app, #181a1f)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "4px",
              padding: "6px 8px",
              fontSize: "inherit",
            }}
          />
        </label>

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

        {(onOpenMigrationWizard || onCreateMind || onOpenSyncSettings || renderPluginsPanel) && (
          <div
            style={{
              borderTop: "1px solid var(--bd-border, #282c34)",
              paddingTop: "12px",
              display: "flex",
              flexDirection: "column",
              gap: "8px",
            }}
          >
            <span style={{ fontWeight: 600 }}>Integrations &amp; Tools</span>
            <div style={{ display: "flex", gap: "8px", flexWrap: "wrap" }}>
              {onCreateMind && (
                <button
                  type="button"
                  onClick={() => {
                    onClose();
                    onCreateMind();
                  }}
                  style={{
                    background: "var(--bd-bg-control, #2c313c)",
                    color: "var(--bd-link-color, #61afef)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    padding: "6px 10px",
                    borderRadius: "4px",
                    cursor: "pointer",
                    fontSize: "inherit",
                  }}
                >
                  Create New Mind...
                </button>
              )}
              {onOpenMigrationWizard && (
                <button
                  type="button"
                  onClick={() => {
                    onClose();
                    onOpenMigrationWizard();
                  }}
                  style={{
                    background: "var(--bd-bg-control, #2c313c)",
                    color: "var(--bd-link-color, #61afef)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    padding: "6px 10px",
                    borderRadius: "4px",
                    cursor: "pointer",
                    fontSize: "inherit",
                  }}
                >
                  Import Obsidian Vault...
                </button>
              )}
              {onOpenSyncSettings && (
                <button
                  type="button"
                  onClick={() => {
                    onClose();
                    onOpenSyncSettings();
                  }}
                  style={{
                    background: "var(--bd-bg-control, #2c313c)",
                    color: "#98c379",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    padding: "6px 10px",
                    borderRadius: "4px",
                    cursor: "pointer",
                    fontSize: "inherit",
                  }}
                >
                  Cloud Sync &amp; E2EE...
                </button>
              )}
            </div>
            {renderPluginsPanel ? renderPluginsPanel() : null}
          </div>
        )}

        {semanticStatus && (
          <div style={{ display: "grid", gap: "8px", borderTop: "1px solid var(--bd-border-subtle, #2c313c)", paddingTop: "10px" }}>
            <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: "8px" }}>
              <strong style={{ fontSize: "12px", textTransform: "uppercase", color: "var(--bd-text-muted, #9da5b4)" }}>
                Semantic Search (Local Pure-Go)
              </strong>
              <span style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
                {semanticStatus.activeModelId
                  ? `Active Model: ${semanticStatus.activeModelId}`
                  : "Active Model: FTS5 Only (No local model active)"}
              </span>
            </div>
            <div style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>
              Data-only model files stored in <code>{semanticStatus.modelsDir}</code> (no extra executables).
            </div>
            {semanticError && (
              <div role="alert" style={{ fontSize: "11px", color: "#e06c75" }}>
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
                      border: "1px solid var(--bd-border-subtle, #2c313c)",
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
                          onClick={async () => {
                            setSemanticError(null);
                            setBusyModelId(model.id);
                            try {
                              await onInstallSemanticModel(model.id);
                            } catch (err) {
                              setSemanticError(err instanceof Error ? err.message : String(err));
                            } finally {
                              setBusyModelId(null);
                            }
                          }}
                          style={{
                            background: "var(--bd-bg-control, #2c313c)",
                            color: "var(--bd-link-color, #61afef)",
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
                          onClick={async () => {
                            setSemanticError(null);
                            setBusyModelId(model.id);
                            try {
                              await onSelectSemanticModel(model.id);
                            } catch (err) {
                              setSemanticError(err instanceof Error ? err.message : String(err));
                            } finally {
                              setBusyModelId(null);
                            }
                          }}
                          style={{
                            background: "var(--bd-bg-control, #2c313c)",
                            color: "#98c379",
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
                          onClick={async () => {
                            setSemanticError(null);
                            setBusyModelId(model.id);
                            try {
                              await onSelectSemanticModel("");
                            } catch (err) {
                              setSemanticError(err instanceof Error ? err.message : String(err));
                            } finally {
                              setBusyModelId(null);
                            }
                          }}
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
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        )}

        <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", marginTop: "4px" }}>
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
