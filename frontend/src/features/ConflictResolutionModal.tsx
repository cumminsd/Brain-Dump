import { useEffect, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { ThemeIcon } from "../theme";

export type ConflictResolutionChoice = "keep_local" | "keep_remote" | "keep_both" | "use_merged";

export interface SyncConflictItem {
  path: string;
  localUpdatedAt: string;
  remoteUpdatedAt: string;
  localPreview: string;
  remotePreview: string;
  localContent?: string;
  remoteContent?: string;
  baseContent?: string;
  mergedPreview?: string;
  isBinary?: boolean;
}

export interface ConflictResolutionModalProps {
  isOpen: boolean;
  conflicts: SyncConflictItem[];
  onResolve: (
    resolutions: Record<string, ConflictResolutionChoice>,
    mergedContents?: Record<string, string>,
  ) => Promise<void>;
  onClose: () => void;
}

function hasConflictMarkers(text: string): boolean {
  return /^(<<<<<<< |=======$|>>>>>>> )/m.test(text);
}

function stripConflictMarkersKeepBoth(text: string): string {
  return text
    .split("\n")
    .filter((line) => !line.startsWith("<<<<<<< ") && line !== "=======" && !line.startsWith(">>>>>>> "))
    .join("\n");
}

function buildInitialMergedContents(conflicts: SyncConflictItem[]): Record<string, string> {
  const initial: Record<string, string> = {};
  for (const conflict of conflicts) {
    if (!conflict.isBinary) {
      initial[conflict.path] =
        conflict.mergedPreview ?? conflict.localContent ?? conflict.localPreview ?? "";
    }
  }
  return initial;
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
  const [mergedContents, setMergedContents] = useState<Record<string, string>>(() =>
    buildInitialMergedContents(conflicts),
  );
  const [isBusy, setIsBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const prevConflictKeyRef = useRef<string>("");

  const conflictKey = conflicts.map((c) => c.path).join("\n");
  useEffect(() => {
    if (!isOpen) {
      prevConflictKeyRef.current = "";
      return;
    }
    if (prevConflictKeyRef.current !== conflictKey) {
      prevConflictKeyRef.current = conflictKey;
      setResolutions(buildInitialResolutions(conflicts));
      setMergedContents(buildInitialMergedContents(conflicts));
      setError(null);
      setIsBusy(false);
    }
  }, [isOpen, conflictKey, conflicts]);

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

  const hasUnresolvedMarkers = conflicts.some((conflict) => {
    const choice = resolutions[conflict.path] ?? "keep_local";
    if (choice !== "use_merged") return false;
    return hasConflictMarkers(mergedContents[conflict.path] ?? "");
  });

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (isBusy || conflicts.length === 0 || hasUnresolvedMarkers) {
      return;
    }

    setIsBusy(true);
    setError(null);
    try {
      const finalResolutions = { ...buildInitialResolutions(conflicts), ...resolutions };
      const selectedMerged: Record<string, string> = {};
      let hasManualMerge = false;
      for (const conflict of conflicts) {
        if (finalResolutions[conflict.path] === "use_merged") {
          hasManualMerge = true;
          selectedMerged[conflict.path] = mergedContents[conflict.path] ?? "";
        }
      }
      if (hasManualMerge) {
        await onResolve(finalResolutions, selectedMerged);
      } else {
        await onResolve(finalResolutions);
      }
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
          {conflicts.length > 0 ? (
            <div style={{ display: "flex", alignItems: "center", gap: "6px", flexWrap: "wrap" }}>
              <span style={{ fontSize: "11px", color: "var(--bd-text-faint, #7f848e)", marginRight: "4px" }}>
                Apply to all:
              </span>
              {(
                [
                  { choice: "keep_local", label: "Keep All Local" },
                  { choice: "keep_remote", label: "Keep All Remote" },
                  { choice: "keep_both", label: "Keep All Both" },
                ] as const
              ).map(({ choice, label }) => (
                <button
                  key={choice}
                  type="button"
                  className="bd-btn"
                  disabled={isBusy}
                  onClick={() => {
                    const next: Record<string, ConflictResolutionChoice> = {};
                    for (const c of conflicts) {
                      next[c.path] = choice;
                    }
                    setResolutions(next);
                  }}
                >
                  {label}
                </button>
              ))}
            </div>
          ) : null}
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
                      {!conflict.isBinary && (conflict.mergedPreview !== undefined || conflict.localContent !== undefined) ? (
                        <option value="use_merged">Merge Manually</option>
                      ) : null}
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
                        {conflict.localContent ?? conflict.localPreview}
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
                        {conflict.remoteContent ?? conflict.remotePreview}
                      </pre>
                    </div>
                  </div>

                  {choice === "use_merged" ? (
                    <div
                      style={{
                        background: "var(--bd-bg-app, #21252b)",
                        border: "1px solid var(--bd-border-strong, #3e4451)",
                        borderRadius: "4px",
                        padding: "8px",
                        display: "flex",
                        flexDirection: "column",
                        gap: "6px",
                      }}
                    >
                      <div className="bd-daily-card-header" style={{ fontSize: "11px" }}>
                        <strong style={{ color: "var(--bd-link-color, #61afef)" }}>
                          Merged Result
                        </strong>
                        <div style={{ display: "flex", gap: "6px", flexWrap: "wrap" }}>
                          <button
                            type="button"
                            className="bd-btn"
                            disabled={isBusy}
                            onClick={() =>
                              setMergedContents((prev) => ({
                                ...prev,
                                [conflict.path]: conflict.localContent ?? conflict.localPreview,
                              }))
                            }
                          >
                            Use Local
                          </button>
                          <button
                            type="button"
                            className="bd-btn"
                            disabled={isBusy}
                            onClick={() =>
                              setMergedContents((prev) => ({
                                ...prev,
                                [conflict.path]: conflict.remoteContent ?? conflict.remotePreview,
                              }))
                            }
                          >
                            Use Remote
                          </button>
                          <button
                            type="button"
                            className="bd-btn"
                            disabled={isBusy}
                            onClick={() =>
                              setMergedContents((prev) => ({
                                ...prev,
                                [conflict.path]: stripConflictMarkersKeepBoth(
                                  prev[conflict.path] ?? "",
                                ),
                              }))
                            }
                          >
                            Keep Both Sections
                          </button>
                        </div>
                      </div>
                      <textarea
                        aria-label={`Merged result for ${conflict.path}`}
                        className="bd-input"
                        rows={8}
                        disabled={isBusy}
                        value={mergedContents[conflict.path] ?? ""}
                        onChange={(e) =>
                          setMergedContents((prev) => ({
                            ...prev,
                            [conflict.path]: e.target.value,
                          }))
                        }
                        style={{
                          width: "100%",
                          fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
                          fontSize: "11px",
                          lineHeight: 1.45,
                          resize: "vertical",
                        }}
                      />
                      {hasConflictMarkers(mergedContents[conflict.path] ?? "") ? (
                        <div style={{ fontSize: "11px", color: "var(--bd-danger-text, #e06c75)" }}>
                          Remove conflict markers (&lt;&lt;&lt;&lt;&lt;&lt;&lt;, =======, &gt;&gt;&gt;&gt;&gt;&gt;&gt;) before applying.
                        </div>
                      ) : null}
                    </div>
                  ) : null}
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
              disabled={isBusy || conflicts.length === 0 || hasUnresolvedMarkers}
            >
              {isBusy ? "Applying..." : "Apply Resolutions"}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
