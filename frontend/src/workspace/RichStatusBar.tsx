import { ThemeIcon } from "../theme";
import type { StatusBarItemExtension } from "../plugins";

export interface SyncStatusSummary {
  state: "disabled" | "synced" | "syncing" | "offline" | "conflict" | "error";
  label: string;
  conflictCount?: number;
  errorMessage?: string;
}

export interface SignedUpdateBadge {
  version: string;
  verified: boolean;
}

export interface RichStatusBarProps {
  mindName: string;
  isDetachedWindow?: boolean;
  onOpenMindManager?: () => void;
  saveState: "saved" | "saving" | "unsaved";
  walActive?: boolean;
  syncStatus: SyncStatusSummary;
  recordingTimer?: string | null;
  openTodoCount: number;
  assetTrashSummary: string;
  formatStatus?: { ok: boolean; message: string };
  undockedWindowCount?: number;
  appVersion?: string;
  signedUpdateReady?: SignedUpdateBadge | null;
  signedUpdateStatus?: { state: "downloading" | "reloading"; version: string } | null;
  onOpenConflictModal?: () => void;
  onTriggerSync?: () => void;
  onApplySignedUpdate?: (version: string) => void;
  onOpenTodos?: () => void;
  semanticIndexState?: "disabled" | "indexing" | "indexed" | "error";
  semanticIndexProgress?: { completed: number; total: number } | null;
  pluginItems?: StatusBarItemExtension[];
  onPluginError?: (itemId: string, err: unknown) => void;
}

export function RichStatusBar({
  mindName,
  isDetachedWindow = false,
  onOpenMindManager,
  saveState,
  walActive = true,
  syncStatus,
  recordingTimer,
  openTodoCount,
  assetTrashSummary,
  formatStatus,
  undockedWindowCount = 0,
  appVersion,
  signedUpdateReady,
  signedUpdateStatus,
  onOpenConflictModal,
  onTriggerSync,
  onApplySignedUpdate,
  onOpenTodos,
  semanticIndexState,
  semanticIndexProgress,
  pluginItems = [],
  onPluginError,
}: RichStatusBarProps) {
  const saveLabel =
    saveState === "saved"
      ? walActive
        ? "Saved (WAL Active)"
        : "Saved"
      : saveState === "saving"
        ? "Saving..."
        : "Unsaved Changes";

  if (isDetachedWindow) {
    return (
      <footer
        aria-label="Secondary Window Status Bar"
        style={{
          background: "var(--bd-bg-rail, #111317)",
          borderTop: "1px solid var(--bd-border, #282c34)",
          padding: "4px 12px",
          display: "flex",
          justifyContent: "space-between",
          alignItems: "center",
          fontSize: "var(--bd-font-size-status, 11px)",
          color: "var(--bd-text-muted, #9da5b4)",
          flexShrink: 0,
        }}
      >
        <div style={{ display: "flex", gap: "12px", alignItems: "center" }}>
          <span
            data-testid="secondary-window-status"
            style={{
              color: "var(--bd-pill-text, #e5c07b)",
              fontWeight: 600,
              display: "inline-flex",
              alignItems: "center",
              gap: "5px",
            }}
          >
            <ThemeIcon name="appWindow" size={12} /> Secondary Window • {mindName}
          </span>
          <span
            style={{
              color: saveState === "saved" ? "var(--bd-success-text, #98c379)" : "var(--bd-pill-text, #e5c07b)",
              display: "inline-flex",
              alignItems: "center",
              gap: "4px",
            }}
          >
            <ThemeIcon name="save" size={12} /> {saveLabel}
          </span>
        </div>
        {appVersion ? (
          <span data-testid="status-app-version" style={{ opacity: 0.85 }}>
            {appVersion.startsWith("v") ? appVersion : `v${appVersion}`}
          </span>
        ) : null}
      </footer>
    );
  }

  return (
    <footer
      aria-label="Workspace Status Bar"
      style={{
        background: "var(--bd-bg-rail, #111317)",
        borderTop: "1px solid var(--bd-border, #282c34)",
        padding: "4px 12px",
        display: "flex",
        justifyContent: "space-between",
        alignItems: "center",
        fontSize: "var(--bd-font-size-status, 11px)",
        color: "var(--bd-text-muted, #9da5b4)",
        flexShrink: 0,
      }}
    >
      <div style={{ display: "flex", gap: "14px", alignItems: "center" }}>
        {onOpenMindManager ? (
          <button
            type="button"
            data-testid="status-mind-name"
            aria-label={`Switch or create Mind (${mindName})`}
            title="Switch or create Mind"
            onClick={onOpenMindManager}
            style={{
              background: "transparent",
              border: "none",
              padding: "0 2px",
              color: "var(--bd-pill-text, #e5c07b)",
              fontWeight: 600,
              fontSize: "inherit",
              display: "inline-flex",
              alignItems: "center",
              gap: "4px",
              cursor: "pointer",
            }}
          >
            <ThemeIcon name="brain" size={12} /> {mindName}
          </button>
        ) : (
          <span
            data-testid="status-mind-name"
            style={{ color: "var(--bd-pill-text, #e5c07b)", fontWeight: 600, display: "inline-flex", alignItems: "center", gap: "4px" }}
          >
            <ThemeIcon name="brain" size={12} /> {mindName}
          </span>
        )}

        {recordingTimer && (
          <span style={{ color: "var(--bd-danger-text, #e06c75)", fontWeight: 600, display: "inline-flex", alignItems: "center", gap: "4px" }}>
            <ThemeIcon name="recorder" size={12} /> Recording Active ({recordingTimer})
          </span>
        )}
      </div>

      <div style={{ display: "flex", gap: "14px", alignItems: "center", justifyContent: "center" }}>
        <span
          style={{
            color: saveState === "saved" ? "var(--bd-success-text, #98c379)" : "var(--bd-pill-text, #e5c07b)",
            display: "inline-flex",
            alignItems: "center",
            gap: "4px",
          }}
        >
          <ThemeIcon name="save" size={12} /> {saveLabel}
        </span>

        {syncStatus.state === "conflict" ? (
          <button
            type="button"
            onClick={onOpenConflictModal}
            style={{
              background: "var(--bd-pill-bg, #3e2723)",
              color: "var(--bd-pill-text, #e5c07b)",
              border: "1px solid var(--bd-pill-text, #e5c07b)",
              borderRadius: "3px",
              padding: "1px 6px",
              fontSize: "inherit",
              cursor: "pointer",
              display: "inline-flex",
              alignItems: "center",
              gap: "4px",
            }}
          >
            <ThemeIcon name="warning" size={12} /> {syncStatus.label}
          </button>
        ) : syncStatus.state === "error" || syncStatus.state === "offline" ? (
          <span
            role={syncStatus.state === "error" ? "alert" : "status"}
            data-testid={`sync-status-${syncStatus.state}`}
            data-sync-alert="true"
            title={syncStatus.errorMessage || syncStatus.label}
            style={{
              background: syncStatus.state === "error" ? "var(--bd-danger-bg, #3b1d20)" : "var(--bd-pill-bg, #3a2f1a)",
              color: syncStatus.state === "error" ? "var(--bd-danger-text, #e06c75)" : "var(--bd-pill-text, #e5c07b)",
              border: `1px solid ${syncStatus.state === "error" ? "var(--bd-danger-border, #e06c75)" : "var(--bd-pill-text, #e5c07b)"}`,
              borderRadius: "3px",
              padding: "1px 6px",
              fontWeight: 600,
              display: "inline-flex",
              alignItems: "center",
              gap: "4px",
            }}
          >
            <ThemeIcon name={syncStatus.state === "error" ? "error" : "cloudOff"} size={12} /> {syncStatus.label}
          </span>
        ) : onTriggerSync && syncStatus.state !== "disabled" ? (
          <button
            type="button"
            data-testid={syncStatus.state === "syncing" ? "sync-status-syncing" : undefined}
            onClick={onTriggerSync}
            disabled={syncStatus.state === "syncing"}
            title={syncStatus.state === "syncing" ? syncStatus.label : "Sync Now"}
            style={
              syncStatus.state === "syncing"
                ? {
                    background: "var(--bd-info-bg, #1b2b3d)",
                    color: "var(--bd-info-text, #61afef)",
                    border: "1px solid var(--bd-info-border, #61afef)",
                    borderRadius: "3px",
                    padding: "1px 6px",
                    fontSize: "inherit",
                    fontWeight: 600,
                    cursor: "default",
                    display: "inline-flex",
                    alignItems: "center",
                    gap: "4px",
                  }
                : {
                    background: "transparent",
                    border: "none",
                    color: "var(--bd-text-muted, #9da5b4)",
                    fontSize: "inherit",
                    cursor: "pointer",
                    padding: 0,
                    display: "inline-flex",
                    alignItems: "center",
                    gap: "4px",
                  }
            }
          >
            <ThemeIcon name="cloud" size={12} /> {syncStatus.label}
          </button>
        ) : (
          <span style={{ display: "inline-flex", alignItems: "center", gap: "4px" }}>
            <ThemeIcon name="cloud" size={12} /> {syncStatus.label}
          </span>
        )}

        <span style={{ display: "inline-flex", alignItems: "center", gap: "4px" }}>
          <ThemeIcon name="trash" size={12} /> {assetTrashSummary}
        </span>

        {semanticIndexState && semanticIndexState !== "disabled" && (
          <span
            data-testid="status-semantic-index"
            title={
              semanticIndexState === "indexing"
                ? "Building local semantic search embeddings in the background"
                : semanticIndexState === "error"
                  ? "Semantic search indexing encountered an error"
                  : "Local semantic search index is up to date"
            }
            style={{
              color:
                semanticIndexState === "error"
                  ? "var(--bd-danger-text, #e06c75)"
                  : semanticIndexState === "indexing"
                    ? "var(--bd-pill-text, #e5c07b)"
                    : "var(--bd-success-text, #98c379)",
              display: "inline-flex",
              alignItems: "center",
              gap: "4px",
            }}
          >
            <ThemeIcon name="search" size={12} />{" "}
            {semanticIndexState === "error"
              ? "Index Error"
              : semanticIndexState === "indexing"
                ? semanticIndexProgress && semanticIndexProgress.total > 0
                  ? `Indexing (${semanticIndexProgress.completed}/${semanticIndexProgress.total})`
                  : "Indexing"
                : "Indexed"}
          </span>
        )}
      </div>

      <div style={{ display: "flex", gap: "14px", alignItems: "center" }}>
        <button
          type="button"
          onClick={onOpenTodos}
          style={{
            background: "transparent",
            border: "none",
            color: "var(--bd-text-muted, #9da5b4)",
            fontSize: "inherit",
            cursor: "pointer",
            display: "inline-flex",
            alignItems: "center",
            gap: "4px",
          }}
        >
          <ThemeIcon name="todos" size={12} /> {openTodoCount} Open Todos
        </button>

        {formatStatus && (
          <span style={{ color: formatStatus.ok ? "var(--bd-success-text, #98c379)" : "var(--bd-danger-text, #e06c75)", display: "inline-flex", alignItems: "center", gap: "4px" }}>
            <ThemeIcon name={formatStatus.ok ? "check" : "warning"} size={12} /> {formatStatus.message}
          </span>
        )}

        {undockedWindowCount > 0 && (
          <span style={{ display: "inline-flex", alignItems: "center", gap: "4px" }}>
            <ThemeIcon name="appWindow" size={12} /> {undockedWindowCount} Undocked{" "}
            {undockedWindowCount === 1 ? "Window" : "Windows"}
          </span>
        )}

        {signedUpdateStatus && (
          <span
            data-testid="status-update-progress"
            style={{
              background: "var(--bd-bg-control, #2c313c)",
              color: "var(--bd-link-color, #61afef)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "3px",
              padding: "1px 8px",
              fontSize: "inherit",
            }}
          >
            {signedUpdateStatus.state === "downloading"
              ? `⬇ Downloading${signedUpdateStatus.version ? ` v${signedUpdateStatus.version}` : ""}…`
              : `↻ Reloading${signedUpdateStatus.version ? ` v${signedUpdateStatus.version}` : ""}…`}
          </span>
        )}

        {!signedUpdateStatus && signedUpdateReady && signedUpdateReady.verified && (
          <button
            type="button"
            onClick={() => onApplySignedUpdate?.(signedUpdateReady.version)}
            style={{
              background: "var(--bd-bg-control, #2c313c)",
              color: "var(--bd-warning-text, #e5c07b)",
              border: "1px solid var(--bd-warning-border, #e5c07b)",
              borderRadius: "3px",
              padding: "1px 8px",
              fontSize: "inherit",
              cursor: "pointer",
            }}
          >
            ⬆ Update v{signedUpdateReady.version} Ready
          </button>
        )}

        {pluginItems.map((item) => (
          <button
            key={item.id}
            type="button"
            title={item.title ?? item.label}
            onClick={() => {
              try {
                void Promise.resolve(item.onClick?.()).catch((err: unknown) => {
                  console.error(`[RichStatusBar] status bar item "${item.id}" failed`, err);
                  onPluginError?.(item.id, err);
                });
              } catch (err) {
                console.error(`[RichStatusBar] status bar item "${item.id}" failed`, err);
                onPluginError?.(item.id, err);
              }
            }}
            style={{
              background: "transparent",
              color: "var(--bd-text-muted, #9da5b4)",
              border: "none",
              padding: "0 4px",
              fontSize: "inherit",
              cursor: item.onClick ? "pointer" : "default",
            }}
          >
            {item.label}
          </button>
        ))}

        {appVersion ? (
          <span data-testid="status-app-version" style={{ opacity: 0.85 }}>
            {appVersion.startsWith("v") ? appVersion : `v${appVersion}`}
          </span>
        ) : null}
      </div>
    </footer>
  );
}
