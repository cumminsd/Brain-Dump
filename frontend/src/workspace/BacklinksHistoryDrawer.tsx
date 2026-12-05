export interface NoteBacklinkItem {
  sourcePath: string;
  sourceTitle: string;
  lineNumber: number;
  snippet: string;
}

export interface FileHistorySnapshot {
  snapshotId: string;
  createdAt: string;
  sha256: string;
  summary?: string;
  diffPreview?: string;
}

export interface BacklinksHistoryDrawerProps {
  activeUri: string | null;
  backlinksOpen: boolean;
  historyOpen: boolean;
  backlinks: NoteBacklinkItem[];
  snapshots: FileHistorySnapshot[];
  onOpenBacklink: (sourcePath: string, lineNumber: number) => void;
  onRestoreSnapshot: (snapshotId: string) => void;
  onClose?: () => void;
}

export function BacklinksHistoryDrawer({
  activeUri,
  backlinksOpen,
  historyOpen,
  backlinks,
  snapshots,
  onOpenBacklink,
  onRestoreSnapshot,
  onClose,
}: BacklinksHistoryDrawerProps) {
  if (!backlinksOpen && !historyOpen) {
    return null;
  }

  return (
    <aside
      aria-label="Contextual Inspector"
      data-testid="backlinks-history-drawer"
      style={{
        width: "280px",
        background: "var(--bd-bg-panel, #1e2127)",
        borderLeft: "1px solid var(--bd-border, #282c34)",
        padding: "10px 12px",
        fontSize: "12px",
        color: "var(--bd-text, #dcdfe4)",
        display: "flex",
        flexDirection: "column",
        gap: "14px",
        overflowY: "auto",
        flexShrink: 0,
      }}
    >
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
        <strong style={{ fontSize: "11px", textTransform: "uppercase", color: "var(--bd-text-muted, #9da5b4)" }}>
          {activeUri ?? "No Active File"}
        </strong>
        {onClose && (
          <button
            type="button"
            aria-label="Close Inspector"
            onClick={onClose}
            style={{
              background: "transparent",
              border: "none",
              color: "var(--bd-text-muted, #9da5b4)",
              cursor: "pointer",
            }}
          >
            ×
          </button>
        )}
      </div>

      {backlinksOpen && (
        <section aria-label="Note Backlinks">
          <div style={{ fontWeight: 600, color: "var(--bd-link-color, #61afef)", marginBottom: "6px" }}>
            Note-to-Note Backlinks ({backlinks.length})
          </div>
          {backlinks.length === 0 ? (
            <div style={{ color: "var(--bd-text-faint, #7f848e)" }}>No incoming Note backlinks.</div>
          ) : (
            <ul style={{ listStyle: "none", padding: 0, margin: 0, display: "grid", gap: "6px" }}>
              {backlinks.map((item) => (
                <li
                  key={`${item.sourcePath}:${item.lineNumber}`}
                  style={{
                    background: "var(--bd-bg-elevated, #21252b)",
                    borderRadius: "4px",
                    padding: "6px 8px",
                    border: "1px solid var(--bd-border, #2c313a)",
                  }}
                >
                  <button
                    type="button"
                    onClick={() => onOpenBacklink(item.sourcePath, item.lineNumber)}
                    style={{
                      background: "transparent",
                      border: "none",
                      color: "var(--bd-link-color, #61afef)",
                      fontWeight: 600,
                      cursor: "pointer",
                      padding: 0,
                      textAlign: "left",
                    }}
                  >
                    <span>{item.sourceTitle}</span>{" "}
                    <span style={{ color: "var(--bd-text-faint, #7f848e)", fontWeight: 400 }}>:{item.lineNumber}</span>
                  </button>
                  <div style={{ color: "var(--bd-text-muted, #abb2bf)", marginTop: "4px", fontSize: "11px" }}>
                    {item.snippet}
                  </div>
                </li>
              ))}
            </ul>
          )}
        </section>
      )}

      {historyOpen && (
        <section aria-label="30-Day File History">
          <div style={{ fontWeight: 600, color: "var(--bd-warning-text, #e5c07b)", marginBottom: "6px" }}>
            30-Day Version History ({snapshots.length})
          </div>
          {snapshots.length === 0 ? (
            <div style={{ color: "var(--bd-text-faint, #7f848e)" }}>No snapshots recorded yet.</div>
          ) : (
            <ul style={{ listStyle: "none", padding: 0, margin: 0, display: "grid", gap: "6px" }}>
              {snapshots.map((snap) => (
                <li
                  key={snap.snapshotId}
                  style={{
                    background: "var(--bd-bg-elevated, #21252b)",
                    borderRadius: "4px",
                    padding: "6px 8px",
                    border: "1px solid var(--bd-border, #2c313a)",
                  }}
                >
                  <div style={{ display: "flex", justifyContent: "space-between" }}>
                    <strong style={{ fontSize: "11px" }}>{snap.createdAt}</strong>
                    <code style={{ fontSize: "10px", color: "var(--bd-text-faint, #7f848e)" }}>{snap.sha256}</code>
                  </div>
                  {snap.summary && (
                    <div style={{ color: "var(--bd-text, #dcdfe4)", marginTop: "3px" }}>{snap.summary}</div>
                  )}
                  {snap.diffPreview && (
                    <pre
                      style={{
                        marginTop: "4px",
                        padding: "4px",
                        background: "var(--bd-bg-app, #181a1f)",
                        color: "var(--bd-success-text, #98c379)",
                        fontSize: "10px",
                        overflowX: "auto",
                      }}
                    >
                      {snap.diffPreview}
                    </pre>
                  )}
                  <button
                    type="button"
                    onClick={() => onRestoreSnapshot(snap.snapshotId)}
                    style={{
                      marginTop: "6px",
                      background: "var(--bd-bg-control, #2c313c)",
                      color: "var(--bd-link-color, #61afef)",
                      border: "none",
                      borderRadius: "3px",
                      padding: "3px 8px",
                      fontSize: "11px",
                      cursor: "pointer",
                    }}
                  >
                    Restore Snapshot
                  </button>
                </li>
              ))}
            </ul>
          )}
        </section>
      )}
    </aside>
  );
}
