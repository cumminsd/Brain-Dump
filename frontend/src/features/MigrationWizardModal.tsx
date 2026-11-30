import { useEffect, useState, type FormEvent, type KeyboardEvent } from "react";
import { ThemeIcon } from "../theme";

export type MigrationScratchAction = "keep_as_note" | "convert_to_event";

export interface MigrationScratchItem {
  id: string;
  sourcePath: string;
  date: string;
  heading: string;
  preview: string;
  defaultAction: MigrationScratchAction;
}

export interface MigrationPreviewReport {
  sourceRoot: string;
  targetMindName: string;
  dailyNotesScanned: number;
  notesScanned: number;
  plannedEventsCount: number;
  plannedNotesCount: number;
  plannedAssetsCount: number;
  unreferencedAssets: string[];
  scratchItems: MigrationScratchItem[];
  warnings: string[];
}

export interface MigrationVerificationSummary {
  passed: boolean;
  checkedFiles: number;
  verifiedAssets: number;
  preservedTodos: number;
  expectedTodos?: number;
  brokenLinks: string[];
  checksumMismatches: string[];
  failureReasons?: string[];
}

export interface MigrationExecutionResult {
  mindName: string;
  mindRoot: string;
  eventsWritten: number;
  notesWritten: number;
  assetsCopied: number;
  verification: MigrationVerificationSummary;
}

export interface MigrationWizardModalProps {
  isOpen: boolean;
  onClose: () => void;
  onPreview: (sourceDir: string, mindName: string) => Promise<MigrationPreviewReport>;
  onExecute: (
    sourceDir: string,
    mindName: string,
    scratchDecisions: Record<string, MigrationScratchAction>,
  ) => Promise<MigrationExecutionResult>;
  onOpenMind?: (mindName: string) => void | Promise<void>;
}

type WizardStep = 1 | 2 | 3;

function StatCard({ label, value }: { label: string; value: number }) {
  return (
    <div
      style={{
        background: "#21252b",
        border: "1px solid #2c313a",
        borderRadius: "4px",
        padding: "8px 10px",
        display: "flex",
        flexDirection: "column",
        gap: "2px",
      }}
    >
      <span style={{ fontSize: "11px", color: "#7f848e" }}>{label}</span>
      <span style={{ fontSize: "15px", fontWeight: 600, color: "#dcdfe4" }}>{value}</span>
    </div>
  );
}

/** 3-step wizard modal for dry-run scanning, scratch review, and executing Obsidian vault migration. */
export function MigrationWizardModal({
  isOpen,
  onClose,
  onPreview,
  onExecute,
  onOpenMind,
}: MigrationWizardModalProps) {
  const [step, setStep] = useState<WizardStep>(1);
  const [sourceDir, setSourceDir] = useState("");
  const [mindName, setMindName] = useState("");
  const [previewReport, setPreviewReport] = useState<MigrationPreviewReport | null>(null);
  const [scratchDecisions, setScratchDecisions] = useState<
    Record<string, MigrationScratchAction>
  >({});
  const [executionResult, setExecutionResult] = useState<MigrationExecutionResult | null>(null);
  const [isBusy, setIsBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (isOpen) {
      setStep(1);
      setSourceDir("");
      setMindName("");
      setPreviewReport(null);
      setScratchDecisions({});
      setExecutionResult(null);
      setIsBusy(false);
      setError(null);
    }
  }, [isOpen]);

  if (!isOpen) {
    return null;
  }

  const handleDialogKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Escape" && !isBusy) {
      e.preventDefault();
      onClose();
    }
  };

  const handleScanSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const trimmedSource = sourceDir.trim();
    const trimmedMind = mindName.trim();

    if (!trimmedSource) {
      setError("Obsidian Vault Path is required.");
      return;
    }
    if (!trimmedMind) {
      setError("New Mind Name is required.");
      return;
    }

    setIsBusy(true);
    setError(null);
    try {
      const report = await onPreview(trimmedSource, trimmedMind);
      const initialDecisions: Record<string, MigrationScratchAction> = {};
      for (const item of report.scratchItems) {
        initialDecisions[item.id] = item.defaultAction;
      }
      setPreviewReport(report);
      setScratchDecisions(initialDecisions);
      setStep(2);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to scan Obsidian vault.");
    } finally {
      setIsBusy(false);
    }
  };

  const handleExecute = async () => {
    const trimmedSource = sourceDir.trim();
    const trimmedMind = mindName.trim();
    setIsBusy(true);
    setError(null);
    try {
      const result = await onExecute(trimmedSource, trimmedMind, scratchDecisions);
      setExecutionResult(result);
      setStep(3);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to import Obsidian vault.");
    } finally {
      setIsBusy(false);
    }
  };

  const stepLabels: Array<{ num: WizardStep; title: string }> = [
    { num: 1, title: "1. Configure" },
    { num: 2, title: "2. Dry-Run Preview" },
    { num: 3, title: "3. Verification Summary" },
  ];

  return (
    <div className="bd-modal-backdrop" onKeyDown={handleDialogKeyDown}>
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Import Obsidian Vault"
        className="bd-modal-dialog"
        style={{ width: "min(640px, 94vw)", maxHeight: "84vh", overflowY: "auto" }}
      >
        <div className="bd-daily-card-header">
          <span
            style={{
              display: "inline-flex",
              alignItems: "center",
              gap: "8px",
              fontWeight: 600,
              fontSize: "14px",
              color: "#e5c07b",
            }}
          >
            <ThemeIcon name="explorer" size={15} />
            Import Obsidian Vault
          </span>
          <button
            type="button"
            className="bd-btn"
            aria-label="Close Import Obsidian Vault"
            disabled={isBusy}
            onClick={onClose}
          >
            <ThemeIcon name="close" size={14} />
          </button>
        </div>

        <div className="bd-feature-controls" style={{ fontSize: "11px" }}>
          {stepLabels.map((item) => {
            const isActive = step === item.num;
            return (
              <span
                key={item.num}
                className="bd-pill"
                style={{
                  background: isActive ? "#263747" : "#21252b",
                  color: isActive ? "#61afef" : "#7f848e",
                  border: isActive ? "1px solid #61afef" : "1px solid #2c313a",
                }}
              >
                {item.title}
              </span>
            );
          })}
        </div>

        {step === 1 && (
          <form onSubmit={handleScanSubmit} className="bd-todo-group" style={{ gap: "10px" }}>
            <div className="bd-todo-group">
              <label
                htmlFor="bd-migration-source-dir"
                style={{ fontSize: "12px", color: "#abb2bf" }}
              >
                Obsidian Vault Path
              </label>
              <input
                id="bd-migration-source-dir"
                type="text"
                className="bd-input"
                placeholder="/path/to/obsidian-vault"
                value={sourceDir}
                onChange={(e) => setSourceDir(e.target.value)}
                disabled={isBusy}
                autoFocus
              />
            </div>

            <div className="bd-todo-group">
              <label htmlFor="bd-migration-mind-name" style={{ fontSize: "12px", color: "#abb2bf" }}>
                New Mind Name
              </label>
              <input
                id="bd-migration-mind-name"
                type="text"
                className="bd-input"
                placeholder="WorkMind"
                value={mindName}
                onChange={(e) => setMindName(e.target.value)}
                disabled={isBusy}
              />
            </div>

            {error ? (
              <div role="alert" className="bd-alert-error">
                {error}
              </div>
            ) : null}

            <div className="bd-daily-card-header" style={{ marginTop: "4px" }}>
              <button type="button" className="bd-btn" onClick={onClose} disabled={isBusy}>
                Cancel
              </button>
              <button type="submit" className="bd-btn bd-btn-primary" disabled={isBusy}>
                {isBusy ? "Scanning..." : "Scan Vault (Dry Run)"}
              </button>
            </div>
          </form>
        )}

        {step === 2 && previewReport && (
          <div className="bd-todo-group" style={{ gap: "12px" }}>
            <div
              style={{
                display: "grid",
                gridTemplateColumns: "repeat(auto-fit, minmax(110px, 1fr))",
                gap: "8px",
              }}
            >
              <StatCard label="Daily Notes Scanned" value={previewReport.dailyNotesScanned} />
              <StatCard label="Notes Scanned" value={previewReport.notesScanned} />
              <StatCard label="Planned Events" value={previewReport.plannedEventsCount} />
              <StatCard label="Planned Notes" value={previewReport.plannedNotesCount} />
              <StatCard label="Planned Assets" value={previewReport.plannedAssetsCount} />
            </div>

            {previewReport.warnings.length > 0 && (
              <div className="bd-todo-group">
                <span className="bd-todo-group-header" style={{ color: "#e5c07b" }}>
                  Warnings ({previewReport.warnings.length})
                </span>
                {previewReport.warnings.map((warning, idx) => (
                  <div
                    key={`${warning}-${idx}`}
                    style={{
                      display: "flex",
                      alignItems: "center",
                      gap: "6px",
                      background: "#2c251d",
                      border: "1px solid #5c4729",
                      color: "#e5c07b",
                      borderRadius: "4px",
                      padding: "6px 8px",
                      fontSize: "12px",
                    }}
                  >
                    <ThemeIcon name="warning" size={13} />
                    <span>{warning}</span>
                  </div>
                ))}
              </div>
            )}

            {previewReport.unreferencedAssets.length > 0 && (
              <div className="bd-todo-group">
                <span className="bd-todo-group-header">
                  Unreferenced Assets ({previewReport.unreferencedAssets.length})
                </span>
                <div
                  style={{
                    background: "#21252b",
                    border: "1px solid #2c313a",
                    borderRadius: "4px",
                    padding: "6px 10px",
                    fontSize: "12px",
                    maxHeight: "100px",
                    overflowY: "auto",
                  }}
                >
                  {previewReport.unreferencedAssets.map((asset) => (
                    <div key={asset} style={{ color: "#abb2bf" }}>
                      {asset}
                    </div>
                  ))}
                </div>
              </div>
            )}

            {previewReport.scratchItems.length > 0 && (
              <div className="bd-todo-group">
                <span className="bd-todo-group-header">
                  Scratch Items ({previewReport.scratchItems.length})
                </span>
                <div
                  className="bd-todo-group"
                  style={{ maxHeight: "200px", overflowY: "auto", gap: "8px" }}
                >
                  {previewReport.scratchItems.map((item) => {
                    const labelTarget = item.heading || item.sourcePath;
                    const value = scratchDecisions[item.id] ?? item.defaultAction;
                    return (
                      <div key={item.id} className="bd-daily-card" style={{ gap: "6px" }}>
                        <div className="bd-daily-card-header">
                          <span style={{ fontWeight: 600, fontSize: "12px", color: "#dcdfe4" }}>
                            {labelTarget}
                          </span>
                          <span className="bd-pill">{item.date}</span>
                        </div>
                        <span style={{ fontSize: "11px", color: "#7f848e" }}>
                          {item.sourcePath}
                        </span>
                        <span style={{ fontSize: "12px", color: "#abb2bf" }}>{item.preview}</span>
                        <div className="bd-daily-card-header">
                          <label
                            htmlFor={`scratch-decision-${item.id}`}
                            style={{ fontSize: "11px", color: "#7f848e" }}
                          >
                            Action for {labelTarget}
                          </label>
                          <select
                            id={`scratch-decision-${item.id}`}
                            className="bd-select"
                            value={value}
                            disabled={isBusy}
                            onChange={(e) =>
                              setScratchDecisions((prev) => ({
                                ...prev,
                                [item.id]: e.target.value as MigrationScratchAction,
                              }))
                            }
                          >
                            <option value="keep_as_note">Keep as Note</option>
                            <option value="convert_to_event">Convert to Event</option>
                          </select>
                        </div>
                      </div>
                    );
                  })}
                </div>
              </div>
            )}

            {error ? (
              <div role="alert" className="bd-alert-error">
                {error}
              </div>
            ) : null}

            <div className="bd-daily-card-header">
              <button
                type="button"
                className="bd-btn"
                onClick={() => {
                  setError(null);
                  setStep(1);
                }}
                disabled={isBusy}
              >
                Back
              </button>
              <button
                type="button"
                className="bd-btn bd-btn-primary"
                onClick={() => void handleExecute()}
                disabled={isBusy}
              >
                {isBusy ? "Importing..." : "Import to New Mind"}
              </button>
            </div>
          </div>
        )}

        {step === 3 && executionResult && (
          <div className="bd-todo-group" style={{ gap: "12px" }}>
            <div className="bd-daily-card-header">
              <span style={{ fontSize: "13px", fontWeight: 600, color: "#dcdfe4" }}>
                Verification Summary
              </span>
              <span
                className="bd-pill"
                style={{
                  display: "inline-flex",
                  alignItems: "center",
                  gap: "4px",
                  background: executionResult.verification.passed ? "#1f3a2d" : "#3b1f24",
                  color: executionResult.verification.passed ? "#98c379" : "#f4b6bc",
                }}
              >
                <ThemeIcon
                  name={executionResult.verification.passed ? "check" : "warning"}
                  size={12}
                />
                {executionResult.verification.passed ? "Passed" : "Failed"}
              </span>
            </div>

            <div
              style={{
                display: "grid",
                gridTemplateColumns: "repeat(auto-fit, minmax(110px, 1fr))",
                gap: "8px",
              }}
            >
              <StatCard label="Events Written" value={executionResult.eventsWritten} />
              <StatCard label="Notes Written" value={executionResult.notesWritten} />
              <StatCard label="Assets Copied" value={executionResult.assetsCopied} />
              <StatCard
                label="Verified Assets"
                value={executionResult.verification.verifiedAssets}
              />
              <StatCard
                label="Preserved Todos"
                value={executionResult.verification.preservedTodos}
              />
              <StatCard
                label="Broken Links"
                value={executionResult.verification.brokenLinks.length}
              />
              <StatCard
                label="Checksum Mismatches"
                value={executionResult.verification.checksumMismatches.length}
              />
            </div>

            {!executionResult.verification.passed &&
              ((executionResult.verification.failureReasons?.length ?? 0) > 0 ||
                (executionResult.verification.expectedTodos !== undefined &&
                  executionResult.verification.preservedTodos <
                    executionResult.verification.expectedTodos)) && (
                <div role="alert" className="bd-alert-error">
                  {executionResult.verification.expectedTodos !== undefined &&
                  executionResult.verification.preservedTodos <
                    executionResult.verification.expectedTodos ? (
                    <div>
                      Todo preservation mismatch: preserved{" "}
                      {executionResult.verification.preservedTodos} of{" "}
                      {executionResult.verification.expectedTodos} expected.
                    </div>
                  ) : null}
                  {executionResult.verification.failureReasons?.map((reason, idx) => (
                    <div key={`${idx}-${reason}`}>{reason}</div>
                  ))}
                </div>
              )}

            {executionResult.verification.brokenLinks.length > 0 && (
              <div role="alert" className="bd-alert-error">
                Broken links: {executionResult.verification.brokenLinks.join(", ")}
              </div>
            )}

            {executionResult.verification.checksumMismatches.length > 0 && (
              <div role="alert" className="bd-alert-error">
                Checksum mismatches: {executionResult.verification.checksumMismatches.join(", ")}
              </div>
            )}

            {error && (
              <div role="alert" className="bd-alert-error">
                {error}
              </div>
            )}

            <div className="bd-daily-card-header">
              <button type="button" className="bd-btn" disabled={isBusy} onClick={onClose}>
                Close
              </button>
              <button
                type="button"
                className="bd-btn bd-btn-primary"
                disabled={!onOpenMind || isBusy}
                onClick={async () => {
                  if (!onOpenMind) return;
                  setIsBusy(true);
                  setError(null);
                  try {
                    await onOpenMind(executionResult.mindName);
                  } catch (err: unknown) {
                    setError(err instanceof Error ? err.message : "Failed to open migrated Mind.");
                  } finally {
                    setIsBusy(false);
                  }
                }}
              >
                {isBusy ? "Opening..." : "Open Mind"}
              </button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
