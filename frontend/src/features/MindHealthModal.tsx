import { useEffect, useState } from "react";

export type MindHealthFixKind = "merge_note" | "rewrite_link_target";

export interface MindHealthFix {
  kind: MindHealthFixKind;
  label: string;
  sourcePath: string;
  targetPath: string;
}

export interface MindHealthIssue {
  id: string;
  checkId: string;
  checkTitle: string;
  severity: "warning" | "info" | string;
  summary: string;
  details: string;
  paths: string[];
  fixes: MindHealthFix[];
}

export interface MindHealthCheckSummary {
  id: string;
  title: string;
  description: string;
  issueCount: number;
}

export interface MindHealthReport {
  checks: MindHealthCheckSummary[];
  issues: MindHealthIssue[];
}

export interface MindHealthModalProps {
  open: boolean;
  report: MindHealthReport | null;
  loading: boolean;
  error?: string | null;
  onRefresh: () => void | Promise<void>;
  onApplyFix: (fix: MindHealthFix) => void | Promise<void>;
  onOpenNote?: (relPath: string) => void;
  onClose: () => void;
}

export function MindHealthModal({
  open,
  report,
  loading,
  error,
  onRefresh,
  onApplyFix,
  onOpenNote,
  onClose,
}: MindHealthModalProps) {
  const [selectedCheckId, setSelectedCheckId] = useState<string>("all");
  const [busyFixKey, setBusyFixKey] = useState<string | null>(null);
  const [fixError, setFixError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) {
      setSelectedCheckId("all");
      setBusyFixKey(null);
      setFixError(null);
    }
  }, [open]);

  if (!open) return null;

  const checks = report?.checks ?? [];
  const allIssues = report?.issues ?? [];
  const visibleIssues =
    selectedCheckId === "all"
      ? allIssues
      : allIssues.filter((issue) => issue.checkId === selectedCheckId);

  return (
    <div
      className="bd-modal-backdrop"
      onClick={() => {
        if (!busyFixKey) onClose();
      }}
      onKeyDown={(ev) => {
        if (ev.key === "Escape" && !busyFixKey) onClose();
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Mind Health"
        className="bd-modal-dialog"
        style={{ width: "680px", maxWidth: "94vw", maxHeight: "82vh" }}
        onClick={(ev) => ev.stopPropagation()}
      >
        <div className="bd-daily-card-header">
          <span style={{ fontWeight: 600, fontSize: "14px", color: "var(--bd-pill-text, #e5c07b)" }}>
            Mind Health Checks
          </span>
          <div style={{ display: "flex", alignItems: "center", gap: "8px" }}>
            <button
              type="button"
              className="bd-btn"
              disabled={loading || Boolean(busyFixKey)}
              onClick={() => void onRefresh()}
            >
              {loading ? "Scanning..." : "Refresh"}
            </button>
            <button
              type="button"
              className="bd-btn"
              aria-label="Close Mind Health"
              disabled={Boolean(busyFixKey)}
              onClick={onClose}
            >
              ×
            </button>
          </div>
        </div>

        <div
          style={{
            display: "flex",
            flexDirection: "column",
            gap: "10px",
            padding: "12px",
            overflowY: "auto",
            minHeight: 0,
          }}
        >
          {checks.length > 0 && (
            <div style={{ display: "flex", flexWrap: "wrap", gap: "6px" }}>
              <button
                type="button"
                onClick={() => setSelectedCheckId("all")}
                style={{
                  background:
                    selectedCheckId === "all"
                      ? "var(--bd-link-color, #61afef)"
                      : "var(--bd-bg-control, #2c313c)",
                  color:
                    selectedCheckId === "all"
                      ? "var(--bd-btn-primary-text, #111317)"
                      : "var(--bd-text, #dcdfe4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "999px",
                  padding: "4px 10px",
                  fontSize: "12px",
                  fontWeight: 600,
                  cursor: "pointer",
                }}
              >
                All Checks ({allIssues.length})
              </button>
              {checks.map((chk) => {
                const active = selectedCheckId === chk.id;
                return (
                  <button
                    key={chk.id}
                    type="button"
                    title={chk.description}
                    onClick={() => setSelectedCheckId(chk.id)}
                    style={{
                      background: active
                        ? "var(--bd-link-color, #61afef)"
                        : "var(--bd-bg-control, #2c313c)",
                      color: active
                        ? "var(--bd-btn-primary-text, #111317)"
                        : "var(--bd-text, #dcdfe4)",
                      border: "1px solid var(--bd-border-strong, #3e4451)",
                      borderRadius: "999px",
                      padding: "4px 10px",
                      fontSize: "12px",
                      fontWeight: active ? 600 : 500,
                      cursor: "pointer",
                    }}
                  >
                    {chk.title} ({chk.issueCount})
                  </button>
                );
              })}
            </div>
          )}

          {(error || fixError) && (
            <div role="alert" style={{ color: "var(--bd-danger, #e06c75)", fontSize: "12px" }}>
              {fixError ?? error}
            </div>
          )}

          {loading && !report ? (
            <div style={{ padding: "18px 8px", fontSize: "13px", color: "var(--bd-text-muted, #9da5b4)" }}>
              Running Mind health checks...
            </div>
          ) : visibleIssues.length === 0 ? (
            <div
              style={{
                padding: "20px 12px",
                textAlign: "center",
                fontSize: "13px",
                color: "var(--bd-text-muted, #9da5b4)",
                border: "1px solid var(--bd-border-subtle, #2b303a)",
                borderRadius: "6px",
              }}
            >
              All checks passed. No issues found.
            </div>
          ) : (
            <div style={{ display: "flex", flexDirection: "column", gap: "8px" }}>
              {visibleIssues.map((issue) => (
                <div
                  key={issue.id}
                  style={{
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    borderRadius: "6px",
                    padding: "10px 12px",
                    background: "var(--bd-bg-panel, #21252b)",
                    display: "flex",
                    flexDirection: "column",
                    gap: "6px",
                  }}
                >
                  <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "8px" }}>
                    <span style={{ fontWeight: 600, fontSize: "13px", color: "var(--bd-text, #dcdfe4)" }}>
                      {issue.summary}
                    </span>
                    <span
                      style={{
                        fontSize: "11px",
                        padding: "2px 6px",
                        borderRadius: "4px",
                        background: "var(--bd-bg-control, #2c313c)",
                        color: "var(--bd-pill-text, #e5c07b)",
                      }}
                    >
                      {issue.checkTitle}
                    </span>
                  </div>
                  <div style={{ fontSize: "12px", color: "var(--bd-text-muted, #abb2bf)" }}>
                    {issue.details}
                  </div>
                  <div style={{ display: "flex", flexWrap: "wrap", gap: "6px", marginTop: "2px" }}>
                    {issue.fixes.map((fix) => {
                      const key = `${issue.id}:${fix.kind}:${fix.sourcePath}:${fix.targetPath}`;
                      const busy = busyFixKey === key;
                      return (
                        <button
                          key={key}
                          type="button"
                          disabled={Boolean(busyFixKey)}
                          onClick={() => {
                            setBusyFixKey(key);
                            setFixError(null);
                            void Promise.resolve(onApplyFix(fix))
                              .catch((err) => {
                                setFixError(err instanceof Error ? err.message : String(err));
                              })
                              .finally(() => {
                                setBusyFixKey(null);
                              });
                          }}
                          style={{
                            background: "var(--bd-link-color, #61afef)",
                            color: "var(--bd-btn-primary-text, #111317)",
                            border: "none",
                            borderRadius: "4px",
                            padding: "4px 10px",
                            fontSize: "12px",
                            fontWeight: 600,
                            cursor: busyFixKey ? "not-allowed" : "pointer",
                            opacity: busyFixKey && !busy ? 0.6 : 1,
                          }}
                        >
                          {busy ? "Applying..." : fix.label}
                        </button>
                      );
                    })}
                    {onOpenNote &&
                      issue.paths
                        .filter((p) => p.toLowerCase().endsWith(".md"))
                        .map((p) => (
                          <button
                            key={p}
                            type="button"
                            disabled={Boolean(busyFixKey)}
                            onClick={() => onOpenNote(p)}
                            style={{
                              background: "var(--bd-bg-control, #2c313c)",
                              color: "var(--bd-text, #dcdfe4)",
                              border: "1px solid var(--bd-border-strong, #3e4451)",
                              borderRadius: "4px",
                              padding: "4px 8px",
                              fontSize: "11px",
                              cursor: "pointer",
                            }}
                          >
                            Open {p}
                          </button>
                        ))}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
