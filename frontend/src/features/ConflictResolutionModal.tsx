import { useEffect, useState, type FormEvent, type KeyboardEvent } from "react";
import { ThemeIcon } from "../theme";

export type ConflictResolutionChoice = "keep_local" | "keep_remote" | "keep_both";

export interface SyncConflictItem {
  path: string;
  localUpdatedAt: string;
  remoteUpdatedAt: string;
  localPreview: string;
  remotePreview: string;
}

export interface ConflictResolutionModalProps {
  isOpen: boolean;
  conflicts: SyncConflictItem[];
  onResolve: (resolutions: Record<string, ConflictResolutionChoice>) => Promise<void>;
  onClose: () => void;
}

function buildInitialResolutions(
  conflicts: SyncConflictItem[],
): Record<string, ConflictResolutionChoice> {
  const initial: Record<string, ConflictResolutionChoice> = {};
  for (const conflict of conflicts) {
    initial[conflict.path] = "keep_local";
  }
  return initial;
}

/** Modal for resolving per-file sync conflicts with side-by-side Local vs Remote previews. */
export function ConflictResolutionModal({
  isOpen,
  conflicts,
  onResolve,
  onClose,
}: ConflictResolutionModalProps) {
  const [resolutions, setResolutions] = useState<Record<string, ConflictResolutionChoice>>(() =>
    buildInitialResolutions(conflicts),
  );
  const [isBusy, setIsBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (isOpen) {
      setResolutions(buildInitialResolutions(conflicts));
      setError(null);
      setIsBusy(false);
    }
  }, [isOpen, conflicts]);

  if (!isOpen) {
    return null;
  }

  const handleClose = () => {
    if (isBusy) {
      return;
    }
    onClose();
  };

  const handleDialogKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Escape") {
      e.preventDefault();
      handleClose();
    }
  };

  const handleChoiceChange = (path: string, choice: ConflictResolutionChoice) => {
    setResolutions((prev) => ({
      ...prev,
      [path]: choice,
    }));
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (isBusy || conflicts.length === 0) {
      return;
    }

    setIsBusy(true);
    setError(null);
    try {
      const merged = { ...buildInitialResolutions(conflicts), ...resolutions };
      await onResolve(merged);
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to apply conflict resolutions");
    } finally {
      setIsBusy(false);
    }
  };

  return (
    <div className="bd-modal-backdrop" onKeyDown={handleDialogKeyDown}>
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Resolve Sync Conflicts"
        className="bd-modal-dialog"
        style={{ width: "min(820px, 94vw)", maxHeight: "82vh", overflowY: "auto" }}
      >
        <div className="bd-daily-card-header">
          <span
            style={{
              display: "inline-flex",
              alignItems: "center",
              gap: "8px",
              fontWeight: 600,
              fontSize: "14px",
              color: "var(--bd-warning-text, #e5c07b)",
            }}
          >
            <ThemeIcon name="warning" size={15} />
            Resolve Sync Conflicts ({conflicts.length})
          </span>
          <button
            type="button"
            className="bd-btn"
            aria-label="Close Resolve Sync Conflicts"
            onClick={handleClose}
            disabled={isBusy}
          >
            <ThemeIcon name="close" size={14} />
          </button>
        </div>

        <form onSubmit={handleSubmit} className="bd-todo-group" style={{ gap: "12px" }}>
          {conflicts.length === 0 ? (
            <div style={{ fontSize: "12px", color: "var(--bd-text-muted, #abb2bf)" }}>
              No sync conflicts to resolve.
            </div>
          ) : (
            conflicts.map((conflict) => {
              const choice = resolutions[conflict.path] ?? "keep_local";
              return (
                <div
                  key={conflict.path}
                  style={{
                    background: "var(--bd-bg-elevated, #181a1f)",
                    border: "1px solid var(--bd-border, #2c313a)",
                    borderRadius: "6px",
                    padding: "10px",
                    display: "flex",
                    flexDirection: "column",
                    gap: "8px",
                  }}
                >
                  <div className="bd-daily-card-header">
                    <span
                      style={{
                        display: "inline-flex",
                        alignItems: "center",
                        gap: "6px",
                        fontWeight: 600,
                        fontSize: "12px",
                        color: "var(--bd-link-color, #61afef)",
                        wordBreak: "break-all",
                      }}
                    >
                      <ThemeIcon name="fileNote" size={13} />
                      {conflict.path}
                    </span>
                    <select
                      className="bd-select"
                      aria-label={`Resolution for ${conflict.path}`}
                      value={choice}
                      disabled={isBusy}
                      onChange={(e) =>
                        handleChoiceChange(
                          conflict.path,
                          e.target.value as ConflictResolutionChoice,
                        )
                      }
                    >
                      <option value="keep_local">Keep Local</option>
                      <option value="keep_remote">Keep Remote</option>
                      <option value="keep_both">Keep Both (Conflict Copy)</option>
                    </select>
                  </div>

                  <div
                    style={{
                      display: "grid",
                      gridTemplateColumns: "1fr 1fr",
                      gap: "10px",
                    }}
                  >
                    <div
                      style={{
                        background: "var(--bd-bg-app, #21252b)",
                        border: "1px solid var(--bd-border-strong, #3e4451)",
                        borderRadius: "4px",
                        padding: "8px",
                        display: "flex",
                        flexDirection: "column",
                        gap: "6px",
                        minWidth: 0,
                      }}
                    >
                      <div className="bd-daily-card-header" style={{ fontSize: "11px" }}>
                        <strong style={{ color: "var(--bd-success-text, #98c379)" }}>Local</strong>
                        <span style={{ color: "var(--bd-text-faint, #7f848e)" }}>{conflict.localUpdatedAt}</span>
                      </div>
                      <pre
                        style={{
                          margin: 0,
                          fontSize: "11px",
                          lineHeight: 1.4,
                          whiteSpace: "pre-wrap",
                          wordBreak: "break-word",
                          color: "var(--bd-text, #dcdfe4)",
                          maxHeight: "160px",
                          overflowY: "auto",
                        }}
                      >
                        {conflict.localPreview}
                      </pre>
                    </div>

                    <div
                      style={{
                        background: "var(--bd-bg-app, #21252b)",
                        border: "1px solid var(--bd-border-strong, #3e4451)",
                        borderRadius: "4px",
                        padding: "8px",
                        display: "flex",
                        flexDirection: "column",
                        gap: "6px",
                        minWidth: 0,
                      }}
                    >
                      <div className="bd-daily-card-header" style={{ fontSize: "11px" }}>
                        <strong style={{ color: "var(--bd-token-keyword, #c678dd)" }}>Remote</strong>
                        <span style={{ color: "var(--bd-text-faint, #7f848e)" }}>{conflict.remoteUpdatedAt}</span>
                      </div>
                      <pre
                        style={{
                          margin: 0,
                          fontSize: "11px",
                          lineHeight: 1.4,
                          whiteSpace: "pre-wrap",
                          wordBreak: "break-word",
                          color: "var(--bd-text, #dcdfe4)",
                          maxHeight: "160px",
                          overflowY: "auto",
                        }}
                      >
                        {conflict.remotePreview}
                      </pre>
                    </div>
                  </div>
                </div>
              );
            })
          )}

          {error ? (
            <div role="alert" className="bd-alert-error">
              {error}
            </div>
          ) : null}

          <div className="bd-daily-card-header">
            <span style={{ fontSize: "11px", color: "var(--bd-text-faint, #7f848e)" }}>
              Choose how each conflicting file should be resolved
            </span>
            <button
              type="submit"
              className="bd-btn bd-btn-primary"
              disabled={isBusy || conflicts.length === 0}
            >
              {isBusy ? "Applying..." : "Apply Resolutions"}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
